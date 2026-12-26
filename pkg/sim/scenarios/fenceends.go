//go:build unix

// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package scenarios

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/sim/wire"
	"github.com/ectobase/ectobase/pkg/sim"
)

var fenceEnds = withLoss("fence-ends",
	"The storage cuts a lost host off by its addresses, and the host's two VMs go on elsewhere. The blocks stand, and the storage takes the host for nothing, until the host is back and let go of both: then the Fences end by themselves, and it takes work again. If it stays away, a deleted Fence waits and says for what. Once an operator confirmed that the host is off, the block of that Fence goes; that of the other one still keeps the host out, until its end is forced. A forced end does not ask what the host does: if the old VM still runs there, two hosts can write to its disk until the host is back. The Fences themselves stay on record until the host let go, and say so.",
	func(ctx context.Context, w *world) error {
		if w.fixture.Volume != nil {
			leaveOut(ctx, "not checked: how a block by address ends, as the Machines do not use the simulated storage")
			return nil
		}
		c := w.cells[0]
		h := c.Hosts()[0]
		w.atTheEnd(func(ctx context.Context) error { return w.returnHost(ctx, c, h) })
		class, err := w.class(ctx, "small", corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("256Mi")})
		if err != nil {
			return err
		}
		for _, round := range []struct {
			name string
			lose func(context.Context) error
			then func(context.Context, *cutOffHost) error
		}{
			{"returns", h.Pause, w.endsByItself},
			{"is-off", h.PowerOff, w.endsByWord},
			{"runs-on", h.Pause, w.endsForced},
		} {
			if err := w.fenceEnds(ctx, c, h, class, round.name, round.lose, round.then); err != nil {
				return fmt.Errorf("the host %s %s:\n%w", h.Name(), round.name, err)
			}
		}
		return nil
	}, BlockByAddress, TwoHosts)

// cutOffHost is a lost host whose two VMs run elsewhere now, and the Fence of each.
type cutOffHost struct {
	cell   *cell
	host   *sim.Host
	fences []*runtimev1alpha1.Fence
}

// fenceEnds loses h with two VMs on it, waits until both run elsewhere, checks that their
// Fences stay, and goes on with then. At the end the host is in service again, and nothing
// blocks it.
func (w *world) fenceEnds(ctx context.Context, c *cell, h *sim.Host, class, name string, lose func(context.Context) error, then func(context.Context, *cutOffHost) error) error {
	machines := []*computev1alpha1.Machine{w.machine(name+"-first", []*cell{c}, ofClass(class)), w.machine(name+"-second", []*cell{c}, ofClass(class))}
	if err := w.together(ctx, c, h, machines...); err != nil {
		return err
	}
	l := &cutOffHost{cell: c, host: h}
	for _, m := range machines {
		l.fences = append(l.fences, &runtimev1alpha1.Fence{ObjectMeta: metav1.ObjectMeta{Namespace: w.ns, Name: fenceName(m, m.Status.ExecutionEpoch)}})
	}
	if err := lose(ctx); err != nil {
		return err
	}
	if err := w.elsewhere(ctx, c, h, machines...); err != nil {
		return err
	}
	for _, f := range l.fences {
		if err := w.stands(ctx, c, f, "is lost"); err != nil {
			return err
		}
	}
	// Its provider looks at the hosts from time to time.
	if err := w.await(ctx, "the storage does not take the host "+h.Name()+", which it blocks", func() error { return w.storageTakes(ctx, l, false) }, w.in(c, "get hostproviderstatuses -o yaml")); err != nil {
		return err
	}
	if err := w.stays(ctx, 5*time.Second, "both Fences and their blocks stay while the host "+h.Name()+" is away, and the storage does not take it",
		func() error { return errors.Join(w.blocked(ctx, l, l.fences...), w.storageTakes(ctx, l, false)) }, w.in(c, "get fences,hostproviderstatuses -o yaml")); err != nil {
		return err
	}
	if err := then(ctx, l); err != nil {
		return err
	}
	if err := w.await(ctx, "the host "+h.Name()+" is back and let go of its old VMs, so no Fence and no block is left", func() error {
		for _, f := range l.fences {
			if err := isGone(ctx, c.api, client.ObjectKeyFromObject(f), &runtimev1alpha1.Fence{}); err != nil {
				return err
			}
		}
		return w.addressesBlocked(ctx)
	}, w.in(c, "get fences -o yaml")); err != nil {
		return err
	}
	if err := w.await(ctx, "the storage takes the host "+h.Name()+" again", func() error { return w.storageTakes(ctx, l, true) }, w.in(c, "get hostproviderstatuses -o yaml")); err != nil {
		return err
	}
	if err := w.takesWork(ctx, c, h, class, name+"-after"); err != nil {
		return err
	}
	return w.remove(ctx, machines...)
}

// endsByItself: the host was only away, and its VMs ran on. It ends them, and nobody has to
// help.
func (w *world) endsByItself(ctx context.Context, l *cutOffHost) error {
	if err := l.host.Resume(ctx); err != nil {
		return err
	}
	if err := w.inService(ctx, l.cell, l.host); err != nil {
		return err
	}
	return nil
}

// endsByWord: the host is off. An operator ends the first Fence by the word that it is, and
// the second one by force.
func (w *world) endsByWord(ctx context.Context, l *cutOffHost) error {
	first, second := l.fences[0], l.fences[1]
	if err := l.cell.api.Delete(ctx, first); err != nil {
		return err
	}
	if err := w.stands(ctx, l.cell, first, runtimev1alpha1.AnnotationHostExclusionConfirmed); err != nil {
		return fmt.Errorf("an operator deleted it, and nobody confirmed anything:\n%w", err)
	}
	if err := w.stays(ctx, 3*time.Second, "a deleted Fence stays, with its block, until somebody confirms that the host is off",
		func() error { return w.blocked(ctx, l, l.fences...) }, w.in(l.cell, "get fences -o yaml")); err != nil {
		return err
	}
	if err := w.annotate(ctx, l.cell.api, first, runtimev1alpha1.AnnotationHostExclusionConfirmed, "powered off"); err != nil {
		return err
	}
	if err := w.onlyBlocked(ctx, l, second); err != nil {
		return err
	}
	if err := w.stays(ctx, 3*time.Second, "the storage does not take "+l.host.Name()+", which the other Fence still blocks by the same address",
		func() error { return errors.Join(w.blocked(ctx, l, second), w.storageTakes(ctx, l, false)) }, w.in(l.cell, "get fences,hostproviderstatuses -o yaml")); err != nil {
		return err
	}
	if err := w.force(ctx, l.cell.api, second); err != nil {
		return err
	}
	if err := w.onlyBlocked(ctx, l); err != nil {
		return err
	}
	return w.returnHost(ctx, l.cell, l.host)
}

// endsForced: the old VMs still run, and nobody looked. Once both Fences were forced, the
// storage lets them write beside the new ones. That is the danger that the operator took.
func (w *world) endsForced(ctx context.Context, l *cutOffHost) error {
	if err := w.oneWriter(ctx); err != nil {
		return w.unexpected("while the host is blocked, only the new VMs can write", err, 0)
	}
	for i, f := range l.fences {
		if err := w.force(ctx, l.cell.api, f); err != nil {
			return err
		}
		if err := w.onlyBlocked(ctx, l, l.fences[i+1:]...); err != nil {
			return err
		}
	}
	if err := w.await(ctx, "nothing keeps the old VMs from writing beside the new ones, and the simulated storage says so", func() error {
		if w.oneWriter(ctx) == nil {
			return errors.New("no volume has two writers")
		}
		return nil
	}); err != nil {
		return err
	}
	if err := l.host.Resume(ctx); err != nil {
		return err
	}
	if err := w.inService(ctx, l.cell, l.host); err != nil {
		return err
	}
	return w.await(ctx, "the host is back and ended the old VMs, so only the new ones can write", func() error { return w.oneWriter(ctx) })
}

// force ends f as an operator does who does not wait for its host.
func (w *world) force(ctx context.Context, api client.Client, f *runtimev1alpha1.Fence) error {
	if err := api.Get(ctx, client.ObjectKeyFromObject(f), f); err != nil {
		return err
	}
	if err := w.annotate(ctx, api, f, runtimev1alpha1.AnnotationForceLift, strconv.FormatInt(f.Spec.Epoch, 10)); err != nil {
		return err
	}
	return api.Delete(ctx, f)
}

// stands waits until f is Complete, its host is lost, and it says that something stands and
// also says.
func (w *world) stands(ctx context.Context, c *cell, f *runtimev1alpha1.Fence, says string) error {
	return w.await(ctx, fmt.Sprintf("the Fence %s is Complete, its host is lost, and it says that something stands, and %q", f.Name, says), func() error {
		if err := c.api.Get(ctx, client.ObjectKeyFromObject(f), f); err != nil {
			return err
		}
		healthy, lifted := meta.FindStatusCondition(f.Status.Conditions, runtimev1alpha1.ConditionHostHealthy), meta.FindStatusCondition(f.Status.Conditions, runtimev1alpha1.ConditionLifted)
		if !meta.IsStatusConditionTrue(f.Status.Conditions, runtimev1alpha1.ConditionComplete) || healthy == nil || healthy.Reason != runtimev1alpha1.ReasonHostStillLost || healthy.ObservedGeneration != f.Generation ||
			lifted == nil || lifted.Reason != runtimev1alpha1.ReasonStands || lifted.ObservedGeneration != f.Generation || !strings.Contains(healthy.Message+" "+lifted.Message, says) {
			return fmt.Errorf("%s: %s", line(f), conditions(f.Status.Conditions))
		}
		return nil
	}, w.in(c, "get fence "+f.Name+" -o yaml"))
}

// onlyBlocked waits until of the Fences of l only left block anything.
func (w *world) onlyBlocked(ctx context.Context, l *cutOffHost, left ...*runtimev1alpha1.Fence) error {
	return w.await(ctx, fmt.Sprintf("%d of the Fences of the host %s have their blocks, and the others say that nothing stands and that they wait for the host", len(left), l.host.Name()),
		func() error { return w.blocked(ctx, l, left...) }, w.in(l.cell, "get fences -o yaml"))
}

// blocked is an error unless the storage blocks one address for the volume of each Fence of
// left, and no other one. The other Fences of l say that nothing stands, and that they stay
// on record until the host let go.
func (w *world) blocked(ctx context.Context, l *cutOffHost, left ...*runtimev1alpha1.Fence) error {
	var volumes []string
	for _, f := range l.fences {
		got := &runtimev1alpha1.Fence{}
		if err := l.cell.api.Get(ctx, client.ObjectKeyFromObject(f), got); err != nil {
			return err
		}
		if !slices.Contains(left, f) {
			if c := meta.FindStatusCondition(got.Status.Conditions, runtimev1alpha1.ConditionLifted); c == nil || c.Status != metav1.ConditionTrue || !strings.Contains(c.Message, "until host "+l.host.Name()+" let go") {
				return fmt.Errorf("%s: %s", line(got), conditions(got.Status.Conditions))
			}
			continue
		}
		for _, v := range got.Spec.Volumes {
			volumes = append(volumes, string(v.VolumeUID))
		}
	}
	return w.addressesBlocked(ctx, volumes...)
}

// addressesBlocked is an error unless the storage blocks one address for each of volumes, and
// no other one that it did not block before the scenario.
func (w *world) addressesBlocked(ctx context.Context, volumes ...string) error {
	now, err := w.holdings(ctx)
	if err != nil {
		return err
	}
	blocks, _ := w.books.blocks(now)
	blocks = slices.DeleteFunc(blocks, func(b string) bool { return !strings.Contains(b, ": address ") })
	for _, v := range volumes {
		if !slices.ContainsFunc(blocks, func(b string) bool { return strings.Contains(b, v) }) {
			return fmt.Errorf("no address is blocked at the volume %s: %q", v, blocks)
		}
	}
	if len(blocks) != len(volumes) {
		return fmt.Errorf("the storage blocks %q", blocks)
	}
	return nil
}

// storageTakes is an error unless the storage reports the host of l as ready, or as not.
func (w *world) storageTakes(ctx context.Context, l *cutOffHost, takes bool) error {
	all := &runtimev1alpha1.HostProviderStatusList{}
	if err := l.cell.api.List(ctx, all); err != nil {
		return err
	}
	for _, r := range all.Items {
		if r.Spec.HostRef.Name != l.host.Name() || r.Spec.ProviderRef.Name != wire.VolumePool {
			continue
		}
		if meta.IsStatusConditionTrue(r.Status.Conditions, runtimev1alpha1.ConditionProviderReady) != takes {
			return fmt.Errorf("it says of the host %s: %s", l.host.Name(), condition(r.Status.Conditions, runtimev1alpha1.ConditionProviderReady))
		}
		return nil
	}
	return errors.New("the storage says nothing of the host " + l.host.Name())
}
