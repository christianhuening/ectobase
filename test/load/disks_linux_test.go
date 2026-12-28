// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package load_test

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sync/errgroup"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
	computeac "github.com/ectobase/ectobase/client-go/applyconfigurations/compute/v1alpha1"
	"github.com/ectobase/ectobase/client-go/clientset/versioned"
	informers "github.com/ectobase/ectobase/client-go/informers/externalversions"
	runtimelisters "github.com/ectobase/ectobase/client-go/listers/runtime/v1alpha1"
	storagelisters "github.com/ectobase/ectobase/client-go/listers/storage/v1alpha1"
	"github.com/ectobase/ectobase/internal/controllers/instance"
	"github.com/ectobase/ectobase/internal/sim/wire"
	"github.com/ectobase/ectobase/pkg/sim"
)

var (
	fixedDisks = flag.Int("load.disks", 20, "disks per Machine in TestDiskMoves and per background Machine in TestStartDuringDrain")
	moves      = flag.Int("load.moves", 1, "number of moves in TestDiskMoves")
	moveEvery  = flag.Duration("load.move-every", time.Second, "time between moves asked for in TestDiskMoves")
)

// A diskMove is due at the requested rate, even if a previous one still has
// the disk. Its detach is asked for when the disk is free to move again.
type diskMove struct{ due, asked, released, staged time.Time }

type diskReport struct {
	Disks, Pairs                int
	Rate                        float64
	Pending                     int
	Wait, Detach, Attach, Total times
}

func (r *result) diskTimes(samples []diskMove, every time.Duration, pairs int) {
	end := samples[len(samples)-1].due.Add(every)
	wait, detach, attach, total := map[int]time.Duration{}, map[int]time.Duration{}, map[int]time.Duration{}, map[int]time.Duration{}
	d := &diskReport{Rate: 1 / every.Seconds(), Pairs: pairs}
	for i, m := range samples {
		wait[i], detach[i] = m.asked.Sub(m.due), m.released.Sub(m.asked)
		attach[i], total[i] = m.staged.Sub(m.released), m.staged.Sub(m.due)
		if m.staged.After(end) {
			d.Pending++
		}
	}
	d.Wait, d.Detach, d.Attach, d.Total = timesOf(wait), timesOf(detach), timesOf(attach), timesOf(total)
	r.Moves, r.Affected = d, 2*pairs
}

// TestDiskMoves moves disks between running Machines. It measures to the host
// plugin, which can stage a disk before the guest sees it.
func TestDiskMoves(t *testing.T) {
	if *out != "" && (*fixedDisks < 1 || *moves < 1 || *moveEvery <= 0) {
		t.Fatal("-load.disks, -load.moves and -load.move-every must be positive")
	}
	inEach(t, "disk moves", func(w *world, vms []int) {
		w.disks = *fixedDisks
		for _, n := range vms {
			if n < 2 {
				w.t.Fatal("a move needs at least two Machines")
			}
			w.grow(n)
			w.diskMoves()
		}
	})
}

// diskView follows holders in central and execution grants in the cells. Reading
// these and the simulated providers adds no API requests to a measured phase.
type diskView struct {
	*world
	volumes storagelisters.VolumeNamespaceLister
	grants  map[*sim.Cell]runtimelisters.VolumeAttachmentNamespaceLister
}

func (w *world) watchDisks(ctx context.Context) diskView {
	factory := func(config *rest.Config) informers.SharedInformerFactory {
		c, err := versioned.NewForConfig(config)
		w.must(err)
		return informers.NewSharedInformerFactoryWithOptions(c, 0, informers.WithNamespace(w.ns))
	}
	f := factory(w.env.Central().Config())
	v := f.Storage().V1alpha1().Volumes()
	d := diskView{world: w, volumes: v.Lister().Volumes(w.ns), grants: map[*sim.Cell]runtimelisters.VolumeAttachmentNamespaceLister{}}
	synced := []cache.InformerSynced{v.Informer().HasSynced}
	f.StartWithContext(ctx)
	for _, c := range w.env.Cells() {
		f := factory(c.Config())
		g := f.Runtime().V1alpha1().VolumeAttachments()
		d.grants[c] = g.Lister().VolumeAttachments(w.ns)
		synced = append(synced, g.Informer().HasSynced)
		f.StartWithContext(ctx)
	}
	wait, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if !cache.WaitForCacheSync(wait.Done(), synced...) {
		w.t.Fatal("did not see the Volumes and VolumeAttachments")
	}
	return d
}

// A pair shuttles its own disk. The two Machines stay where they started.
type pair struct {
	from, to           *computev1alpha1.Machine
	disk, attachmentID string
}

// pairs chooses disjoint pairs, within the cell if there is only one and
// between cells otherwise. A Machine left over keeps all its disks.
func (w *world) pairs(ms []computev1alpha1.Machine) []pair {
	slices.SortFunc(ms, func(a, b computev1alpha1.Machine) int { return strings.Compare(a.Name, b.Name) })
	across := len(w.env.Cells()) > 1
	var pairs []pair
	var free []*computev1alpha1.Machine
	for i := range ms {
		m := &ms[i]
		if w.cellOf[m.Status.Host] == nil || m.Status.ExecutionEpoch == 0 || len(m.Spec.Volumes) != w.disks {
			w.t.Fatalf("%s is not where it started with its %d disks", m.Name, w.disks)
		}
		j := slices.IndexFunc(free, func(p *computev1alpha1.Machine) bool {
			return (w.cellOf[p.Status.Host] != w.cellOf[m.Status.Host]) == across
		})
		if j < 0 {
			free = append(free, m)
			continue
		}
		pairs = append(pairs, pair{from: free[j], to: m, disk: fmt.Sprintf("move-%d-%d", len(ms), len(pairs))})
		free = slices.Delete(free, j, j+1)
		if len(pairs) == *moves {
			break
		}
	}
	if len(pairs) == 0 {
		w.t.Fatal("no two Machines to move a disk between (with several cells, in different cells)")
	}
	return pairs
}

type diskChange string

const (
	attach diskChange = "attach"
	detach diskChange = "detach"
)

// change applies only the entry of this disk. To remove it the same manager
// leaves it out. Each other entry belongs to another manager.
func (p *pair) change(ctx context.Context, d diskView, action diskChange) error {
	m := p.from
	spec := computeac.MachineSpec()
	if action == attach {
		spec.WithVolumes(computeac.MachineVolume().WithName(p.disk).WithVolumeRef(computeac.LocalObjectReference().WithName(p.disk)))
	}
	if err := d.central.Apply(ctx, computeac.Machine(m.Name, d.ns).WithUID(m.UID).WithSpec(spec), client.FieldOwner("load-"+p.disk)); err != nil {
		return err
	}
	grant := instance.GrantName(m, m.Status.ExecutionEpoch, p.disk)
	err := wait.PollUntilContextTimeout(ctx, 20*time.Millisecond, 2*time.Minute, true, func(ctx context.Context) (bool, error) {
		v, err := d.volumes.Get(p.disk)
		if err != nil {
			return false, err
		}
		a, err := d.grants[d.cellOf[m.Status.Host]].Get(grant)
		if err != nil && !apierrors.IsNotFound(err) {
			return false, err
		}
		if action == attach {
			if v.Status.Holder == nil || v.Status.Holder.UID != m.UID || a == nil || a.Spec.VolumeRef.Name != p.disk || a.Status.Phase != runtimev1alpha1.GrantPhaseReady {
				return false, nil
			}
			p.attachmentID = a.BackendAttachmentID()
		} else if v.Status.Holder != nil || a != nil {
			return false, nil
		}
		parts, err := d.env.Holdings(ctx)
		if err != nil {
			return false, err
		}
		return p.staged(parts, action)
	})
	if err != nil {
		return fmt.Errorf("%s %s on %s, waiting for %s: %w", action, p.disk, m.Name, grant, err)
	}
	return nil
}

// staged checks both ends of a grant. For a detach neither end, on any host,
// may still have the old attachment.
func (p *pair) staged(parts []sim.Holdings, action diskChange) (bool, error) {
	host, backend := wire.VolumePluginPart(p.from.Status.Host), wire.BackendPart(wire.VolumePool)
	held := map[string]bool{}
	for _, part := range parts {
		if len(part.Contested) > 0 {
			return false, fmt.Errorf("%s has contested volumes: %v", part.Part, part.Contested)
		}
		has := slices.Contains(part.Attachments, p.attachmentID)
		if part.Part == host || part.Part == backend {
			held[part.Part] = has
		} else if has {
			return false, fmt.Errorf("unexpected holder of %s: %s", p.attachmentID, part.Part)
		}
	}
	if len(held) != 2 {
		return false, fmt.Errorf("missing the answer of %s or %s", host, backend)
	}
	want := action == attach
	return held[host] == want && held[backend] == want, nil
}

func (w *world) diskMoves() {
	ctx, cancel := context.WithCancel(w.t.Context())
	defer cancel()
	d := w.watchDisks(ctx)
	before := w.placed(nil)
	all := &computev1alpha1.MachineList{}
	w.must(w.central.List(ctx, all, client.InNamespace(w.ns)))
	pairs := w.pairs(all.Items)
	for _, p := range pairs {
		w.must(w.central.Create(ctx, w.volume(p.disk)))
	}
	w.eventually(2*time.Minute, "all the moving disks are provisioned", func() error {
		for _, p := range pairs {
			v, err := d.volumes.Get(p.disk)
			if err != nil {
				return err
			}
			if v.Status.Phase != storagev1alpha1.VolumePhaseAvailable {
				return fmt.Errorf("%s is %s", p.disk, v.Status.Phase)
			}
		}
		return nil
	})
	// Each pair has at most one move in flight, independent of all the others.
	parallel := func(r *result, f func(context.Context, int, *pair) error) {
		group, ctx := errgroup.WithContext(ctx)
		for i := range pairs {
			group.Go(func() error { return f(ctx, i, &pairs[i]) })
		}
		done := make(chan error, 1)
		go func() { done <- group.Wait() }()
		o := fell(map[types.UID]time.Time{})
		w.until(r, time.Duration(*moves)**moveEvery+time.Hour, "each disk reaches its place", func() error {
			_ = o.look(w, nil)
			select {
			case err := <-done:
				w.must(err)
				return nil
			default:
				return errors.New("disk changes are in progress")
			}
		})
		r.Stopped = len(o.others)
	}
	time.Sleep(settling)
	w.phase("attach", false, false, func(r *result) {
		r.Affected = len(pairs)
		parallel(r, func(ctx context.Context, _ int, p *pair) error { return p.change(ctx, d, attach) })
	})
	name := "within one cell"
	if len(w.env.Cells()) > 1 {
		name = "between cells"
	}
	w.phase(name, false, false, func(r *result) {
		samples := make([]diskMove, *moves)
		start := time.Now()
		parallel(r, func(ctx context.Context, i int, p *pair) error {
			for ; i < len(samples); i += len(pairs) {
				m := &samples[i]
				m.due = start.Add(time.Duration(i) * *moveEvery)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(time.Until(m.due)):
				}
				m.asked = time.Now()
				if err := p.change(ctx, d, detach); err != nil {
					return err
				}
				m.released = time.Now()
				p.from, p.to = p.to, p.from
				if err := p.change(ctx, d, attach); err != nil {
					return err
				}
				m.staged = time.Now()
			}
			return nil
		})
		r.diskTimes(samples, *moveEvery, len(pairs))
		r.Moves.Disks = w.disks
	})
	w.phase("detach", false, false, func(r *result) {
		r.Affected = len(pairs)
		parallel(r, func(ctx context.Context, _ int, p *pair) error { return p.change(ctx, d, detach) })
	})
	if len(before) != len(w.machines) || !maps.Equal(before, w.placed(nil)) {
		w.t.Fatal("not every Machine runs where it started")
	}
	w.eventually(time.Minute, "central still shows all the Machines Running", func() error { return w.view.shows(before, time.Time{}) })
}
