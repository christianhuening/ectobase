// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package load_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
	"github.com/ectobase/ectobase/client-go/clientset/versioned"
	informers "github.com/ectobase/ectobase/client-go/informers/externalversions"
	"github.com/ectobase/ectobase/internal/sim/wire"
	"github.com/ectobase/ectobase/pkg/sim"
)

// diskCounts are the disks staged on the two hosts. During a live move
// both hosts can have a disk.
type diskCounts struct{ source, target int }

func countDisks(parts []sim.Holdings, source, target string) (diskCounts, error) {
	n := diskCounts{-1, -1}
	for _, p := range parts {
		if len(p.Contested) > 0 {
			return n, fmt.Errorf("%s has contested volumes: %v", p.Part, p.Contested)
		}
		switch p.Part {
		case wire.VolumePluginPart(source):
			n.source = len(p.Attachments)
		case wire.VolumePluginPart(target):
			n.target = len(p.Attachments)
		}
	}
	if n.source < 0 || n.target < 0 {
		return n, fmt.Errorf("missing the disk count of %s or %s", source, target)
	}
	return n, nil
}

func (n diskCounts) moving(total int) bool {
	return n.source > 0 && (n.source < total || n.target > 0)
}

// Asked and Drained count seconds from requesting the drain. Both are
// zero for the comparison at rest.
type drainReport struct {
	Source, ProbeHost string
	Disks, Remaining  int
	Asked, Drained    float64
}

func (d drainReport) overlap(on map[types.UID]string, probe types.UID) bool {
	for uid, host := range on {
		if uid != probe && host == d.Source {
			return true
		}
	}
	return false
}

func (r *result) observeStart(created time.Time, host string, now time.Time) {
	if host != "" && r.Runs.N == 0 {
		r.Drain.ProbeHost = host
		r.Runs = timesOf(map[string]time.Duration{host: now.Sub(created)})
	}
}

func (r *result) observeDrain(started, created, now time.Time) {
	if r.Drain.Drained == 0 {
		r.Drain.Asked = created.Sub(started).Seconds()
		r.Drain.Drained = now.Sub(started).Seconds()
	}
}

const draining = "draining"

// TestStartDuringDrain asks for one more Machine with a disk ready for it,
// at rest and during a drain. Use a fresh environment for each.
func TestStartDuringDrain(t *testing.T) {
	for _, phase := range []string{"idle", draining} {
		t.Run(phase, func(t *testing.T) {
			inEach(t, "start during drain", func(w *world, vms []int) {
				if len(w.env.Cells()) != 1 || len(w.hosts) != 2 || len(vms) != 1 || vms[0] < 2 || vms[0] >= perHost {
					w.t.Fatalf("need one size 1x2xN, with 2 to %d Machines and room for one more", perHost-1)
				}
				if *fixedDisks < 1 {
					w.t.Fatal("-load.disks must be positive")
				}
				w.disks = *fixedDisks
				w.grow(vms[0])
				w.compareStart(phase)
			})
		})
	}
}

type drainHosts struct {
	*world
	source, target string
}

func (h drainHosts) counts() diskCounts {
	parts, err := h.env.Holdings(h.t.Context())
	h.must(err)
	counts, err := countDisks(parts, h.source, h.target)
	h.must(err)
	return counts
}

// watchDrain reads the source condition without adding requests during the measurement.
func (h drainHosts) watchDrain(api versioned.Interface) func() metav1.ConditionStatus {
	ctx := h.t.Context()
	f := informers.NewSharedInformerFactory(api, 0)
	all := f.Runtime().V1alpha1().Hosts()
	synced := all.Informer().HasSynced
	f.StartWithContext(ctx)
	wait, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if !cache.WaitForCacheSync(wait.Done(), synced) {
		h.t.Fatal("did not see the Hosts")
	}
	return func() metav1.ConditionStatus {
		host, err := all.Lister().Get(h.source)
		h.must(err)
		d := meta.FindStatusCondition(host.Status.Conditions, runtimev1alpha1.ConditionDrained)
		if d == nil || d.ObservedGeneration != host.Generation || !host.Spec.Drain {
			return metav1.ConditionUnknown
		}
		if d.Reason == runtimev1alpha1.ReasonDraining || d.Status == metav1.ConditionTrue {
			return d.Status
		}
		return metav1.ConditionUnknown
	}
}

func (w *world) compareStart(phase string) {
	ctx := w.t.Context()
	probe, err := w.prepare("probe", 1)
	w.must(err)
	w.eventually(time.Minute, "the probe's disk is available", func() error {
		v := w.volume(probe.Name)
		if err := w.central.Get(ctx, client.ObjectKeyFromObject(v), v); err != nil {
			return err
		}
		if v.Status.Phase != storagev1alpha1.VolumePhaseAvailable {
			return fmt.Errorf("Volume %s is %s", v.Name, v.Status.Phase)
		}
		return nil
	})
	time.Sleep(settling)
	c := w.env.Cells()[0]
	hosts := w.loaded(c)
	h := drainHosts{w, hosts[0].Name(), hosts[1].Name()}
	n := len(w.machines) * w.disks
	// The scheduler packs the Machines on one host. Check the placement
	// and both plugins before calling this a drain of n disks.
	here := map[string]bool{h.source: true}
	if len(w.on(here, time.Now())) != len(w.machines) || h.counts() != (diskCounts{n, 0}) {
		w.t.Fatalf("expected all %d Machines and %d disks on %s", len(w.machines), n, h.source)
	}

	api, err := versioned.NewForConfig(c.Config())
	w.must(err)
	state := h.watchDrain(api)

	w.phase(phase, false, false, func(r *result) {
		r.Drain = &drainReport{Source: h.source, Disks: n, Remaining: n}
		r.Affected = 1
		var drain time.Time
		if phase == draining {
			r.Affected += len(w.machines)
			drain = time.Now()
			_, err := api.RuntimeV1alpha1().Hosts().Patch(ctx, h.source, types.MergePatchType,
				[]byte(`{"spec":{"drain":true}}`), metav1.PatchOptions{})
			w.must(err)
			w.eventually(10*time.Minute, "a disk is moving", func() error {
				disks, status := h.counts(), state()
				if status == metav1.ConditionTrue || disks.source == 0 {
					w.t.Fatal("drain finished before the probe, try more disks or Machines")
				}
				if status != metav1.ConditionFalse || !disks.moving(n) {
					return fmt.Errorf("Drained=%s, %d disks still on %s", status, disks.source, h.source)
				}
				r.Drain.Remaining = disks.source
				return nil
			})
		}

		created := time.Now()
		w.must(w.central.Create(ctx, probe))
		w.machines[probe.UID] = created
		h.finish(r, state, drain, probe.UID)
	})
}

// finish records the probe's first run and the drain separately. The
// phase ends only once every Machine runs where central says it runs.
func (h drainHosts) finish(r *result, state func() metav1.ConditionStatus, drain time.Time, probe types.UID) {
	created := h.machines[probe]
	// Use the very first snapshot for both timing and overlap. Scraping
	// central's metrics here would make host timing depend on central.
	first := true
	h.eventually(time.Hour, "the Machines run and the drain is done", func() error {
		on := h.placed(nil)
		r.observeStart(created, on[probe], time.Now())
		if !drain.IsZero() {
			if first && !r.Drain.overlap(on, probe) {
				h.t.Fatal("no background Machine left on the source by the time the probe was created")
			}
			first = false
			if state() != metav1.ConditionTrue {
				return fmt.Errorf("%s still drains", h.source)
			}
			r.observeDrain(drain, created, time.Now())
			for _, host := range on {
				if host == h.source {
					return fmt.Errorf("a Machine still runs on %s", host)
				}
			}
			if h.counts().source != 0 {
				return fmt.Errorf("%s still has disks", h.source)
			}
		}
		if len(on) != len(h.machines) {
			return fmt.Errorf("%d of %d Machines run", len(on), len(h.machines))
		}
		return h.view.shows(on, time.Time{})
	})
	r.Shown = timesOf(h.view.waited(map[types.UID]time.Time{probe: created}))
}
