//go:build unix

// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package scenarios

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/sim/wire"
	"github.com/ectobase/ectobase/pkg/sim"
)

var silentHost = withLoss("silent-host",
	"A host is well, but never lets go of the disks of a VM that is over there. A cell moves a VM offline away from it, inside the cell and to another cell: when the host's time is over, the cell cuts it off by itself, the VM starts where it moved to, and its Machine says what may be missing. A Machine that is deleted there goes as well. All of that is so too if the host is told to stop the VM and never does. If the stop is taken back in time, or a user only powered the VM off, nobody is cut off. Then a disk is detached from a VM that runs, and the host is not sure of the last writes, or says nothing. The VM runs on, and nobody is cut off. The disk is free for another Machine once the VM is powered off and on, or is rescheduled.",
	func(ctx context.Context, w *world) error { return w.silentHost(ctx) }, TwoCells, TwoHosts)

func (w *world) silentHost(ctx context.Context) error {
	here, there := w.cells[0], w.cells[1]
	class, err := w.class(ctx, "silent", smallVM)
	if err != nil {
		return err
	}
	for _, c := range w.cells {
		for _, h := range c.Hosts() {
			w.atTheEnd(func(ctx context.Context) error {
				return errors.Join(h.LosesWrites(ctx, false), h.KeepsDisks(ctx, false), h.IgnoreStops(ctx, false), w.setDrain(ctx, c, h, false))
			})
		}
	}
	writers := w.watchWriters(ctx)
	for _, way := range []struct {
		name   string
		fault  func(*sim.Host, context.Context, bool) error
		silent bool
		order  func(context.Context, *computev1alpha1.Machine) error
	}{
		{"unsure-power", (*sim.Host).LosesWrites, false, w.offAndOn},
		{"silent-power", keepsDisks, true, w.offAndOn},
		{"unsure-new-place", (*sim.Host).LosesWrites, false, w.reschedule},
		{"silent-new-place", keepsDisks, true, w.reschedule},
	} {
		if err := w.detached(ctx, here, class, way.name, way.fault, way.silent, way.order); err != nil {
			return fmt.Errorf("a disk is detached (%s):\n%w", way.name, err)
		}
	}

	if err := w.offlineOnly(ctx); err != nil {
		return err
	}
	if err := w.volume(ctx, "offline"); err != nil {
		return err
	}
	m := w.machine("offline", w.cells[:1], withVolume("offline"), ofClass(class))
	if err := w.create(ctx, m); err != nil {
		return err
	}
	if err := w.keepsItsEpoch(ctx, m, here); err != nil {
		return err
	}
	from, to := here, there
	for _, fault := range []struct {
		name string
		has  func(*sim.Host, context.Context, bool) error
	}{{"does not let go of the disk", keepsDisks}, {"never stops the VM", neverStops}} {
		if err := w.movesUnsure(ctx, m, from, func(h *sim.Host) error { return w.setDrain(ctx, from, h, true) }, fault.has, false,
			func(h *sim.Host) error { return w.undrain(ctx, from, h) }); err != nil {
			return fmt.Errorf("the VM moves inside %s, and its host %s:\n%w", from.Name(), fault.name, err)
		}
		if err := w.movesUnsure(ctx, m, to, func(*sim.Host) error {
			return errors.Join(w.allow(ctx, m, to), w.migrate(ctx, m, computev1alpha1.MigrationModeOffline))
		}, fault.has, false, nil); err != nil {
			return fmt.Errorf("the VM moves to %s, and its host %s:\n%w", to.Name(), fault.name, err)
		}
		from, to = to, from
	}
	if err := w.volume(ctx, "never-off"); err != nil {
		return err
	}
	neverOff := w.machine("never-off", w.cells[:1], withVolume("never-off"), ofClass(class))
	for _, way := range []struct {
		m   *computev1alpha1.Machine
		has func(*sim.Host, context.Context, bool) error
	}{{m, keepsDisks}, {neverOff, neverStops}} {
		gone, has := way.m, way.has
		if gone == neverOff {
			if err := w.create(ctx, gone); err != nil {
				return err
			}
		}
		was, err := w.placeOf(ctx, gone)
		if err != nil {
			return err
		}
		if err := errors.Join(has(was.host, ctx, true), w.central.Delete(ctx, gone)); err != nil {
			return err
		}
		if err := w.await(ctx, "the deleted Machine "+gone.Name+" is gone, although host "+was.host.Name()+" still has its VM or its disk", func() error {
			return isGone(ctx, w.central, w.key(gone.Name), &computev1alpha1.Machine{})
		}, w.lookBetween(here, there)...); err != nil {
			return err
		}
		if err := errors.Join(has(was.host, ctx, false), w.nothingOf(ctx, was.x.Name, was.cell)); err != nil {
			return err
		}
	}
	return writers()
}

// keepsItsEpoch: the VM of m in c is told to stop on a host that does not do it, and is to run
// on before the host's time is over, or was only powered off. It runs on where it is.
func (w *world) keepsItsEpoch(ctx context.Context, m *computev1alpha1.Machine, c *cell) error {
	was, err := w.placeOf(ctx, m)
	if err != nil {
		return err
	}
	look := []string{w.in(c, "get machineinstances,fences -o yaml"), w.inCentral("get machines,machineinstances -o yaml")}
	is := func(power runtimev1alpha1.Power) func() error {
		return func() error {
			x := &runtimev1alpha1.MachineInstance{}
			if err := c.api.Get(ctx, w.key(was.x.Name), x); err != nil {
				return err
			}
			if x.UID != was.x.UID || !x.DeletionTimestamp.IsZero() || x.Status.State != runtimev1alpha1.InstanceStateRunning || (x.Spec.Power == runtimev1alpha1.PowerOff) != (power == runtimev1alpha1.PowerOff) {
				return errors.New(line(x))
			}
			return isGone(ctx, c.api, w.key(fenceName(m, was.x.Spec.Epoch)), &runtimev1alpha1.Fence{})
		}
	}
	const past = wire.FastReleaseTimeout + 3*time.Second
	if err := errors.Join(was.host.IgnoreStops(ctx, true), w.setDrain(ctx, c, was.host, true)); err != nil {
		return err
	}
	if err := w.await(ctx, "host "+was.host.Name()+" is told to stop the VM", is(runtimev1alpha1.PowerOff), look...); err != nil {
		return err
	}
	if err := errors.Join(sleep(ctx, wire.FastReleaseTimeout/3), w.undrain(ctx, c, was.host)); err != nil {
		return err
	}
	if err := w.await(ctx, "the stop is taken back", is(runtimev1alpha1.PowerOn), look...); err != nil {
		return err
	}
	if err := w.stays(ctx, past, "the VM runs on with its epoch, as the drain was taken back in time", is(runtimev1alpha1.PowerOn), look...); err != nil {
		return err
	}
	if err := w.power(ctx, m, computev1alpha1.PowerOff); err != nil {
		return err
	}
	if err := w.await(ctx, "central hears that host "+was.host.Name()+" does not stop the VM", func() error {
		a := &runtimev1alpha1.MachineInstance{}
		if err := w.central.Get(ctx, w.key(copyName(m.Name, m.Status.Epoch)), a); err != nil {
			return err
		}
		if !meta.IsStatusConditionTrue(a.Status.Conditions, runtimev1alpha1.ConditionStopOverdue) {
			return errors.New(conditions(a.Status.Conditions))
		}
		return nil
	}, look...); err != nil {
		return err
	}
	if err := w.stays(ctx, 3*time.Second, "nobody is cut off for a VM that its user powered off", is(runtimev1alpha1.PowerOff), look...); err != nil {
		return err
	}
	if err := errors.Join(was.host.IgnoreStops(ctx, false), w.isAt(ctx, m, computev1alpha1.MachineStateStopped, 1), w.power(ctx, m, computev1alpha1.PowerOn)); err != nil {
		return err
	}
	return w.runsAt(ctx, m, 1)
}

// neverStops has h never stop a VM, and not let go of its disks either, as a VMM does that
// hangs.
func neverStops(h *sim.Host, ctx context.Context, never bool) error {
	return errors.Join(h.IgnoreStops(ctx, never), keepsDisks(h, ctx, never))
}

// detached takes a disk from a Machine whose VM runs in c, on a host that has fault, and
// checks that the VM runs on and keeps the disk from others, until order frees it. silent: the
// host says nothing at all, and its time is over before order comes.
func (w *world) detached(ctx context.Context, c *cell, class, name string, fault func(*sim.Host, context.Context, bool) error, silent bool, order func(context.Context, *computev1alpha1.Machine) error) error {
	data := name + "-more"
	for _, v := range []string{name, data} {
		if err := w.volume(ctx, v); err != nil {
			return err
		}
	}
	m := w.machine(name, []*cell{c}, withVolume(name), ofClass(class))
	m.Spec.Volumes = append(m.Spec.Volumes, computev1alpha1.MachineVolume{Name: "more", VolumeRef: computev1alpha1.LocalObjectReference{Name: data}})
	if err := w.create(ctx, m); err != nil {
		return err
	}
	was, err := w.placeOf(ctx, m)
	if err != nil {
		return err
	}
	runsOn, err := w.watchRunning(ctx, c, was.x.Name)
	if err != nil {
		return err
	}
	if err := errors.Join(fault(was.host, ctx, true), w.edit(ctx, m, func(s *computev1alpha1.MachineSpec) { s.Volumes = s.Volumes[:1] })); err != nil {
		return err
	}
	grant := was.x.Name + ".more"
	look := []string{w.in(c, "get machineinstances,volumeattachments,fences -o yaml"), w.inCentral("get machines,volumeattachments -o yaml")}
	if err := w.await(ctx, "host "+was.host.Name()+" does not free the disk "+data+", which was detached", func() error {
		g := &runtimev1alpha1.VolumeAttachment{}
		if err := c.api.Get(ctx, w.key(grant), g); err != nil {
			return err
		}
		ready := meta.FindStatusCondition(g.Status.Conditions, runtimev1alpha1.ConditionReady)
		switch {
		case g.DeletionTimestamp.IsZero():
			return errors.New("its grant is not being deleted")
		case silent && time.Since(g.DeletionTimestamp.Time) < wire.FastReleaseTimeout+2*time.Second:
			return errors.New("the time of the host is not over")
		case !silent && (ready == nil || ready.Status != metav1.ConditionFalse || ready.Reason != runtimev1alpha1.ReasonReleaseUnsure):
			return errors.New(conditions(g.Status.Conditions))
		case time.Since(g.DeletionTimestamp.Time) < 12*time.Second: // a move goes offline for it then
			return errors.New("it may still be on its way")
		}
		return nil
	}, look...); err != nil {
		return err
	}
	next := w.machine(name+"-next", []*cell{c}, withVolume(data), ofClass(class))
	if err := w.add(ctx, next); err != nil {
		return err
	}
	if err := w.stays(ctx, 2*time.Second, "the VM runs on with its epoch, and no other has the disk", func() error {
		if err := runsOn(); err != nil {
			return err
		}
		if err := isGone(ctx, c.api, w.key(fenceName(m, was.x.Spec.Epoch)), &runtimev1alpha1.Fence{}); err != nil {
			return err
		}
		if err := w.central.Get(ctx, w.key(next.Name), next); err != nil {
			return err
		}
		if next.Status.State == computev1alpha1.MachineStateRunning {
			return errors.New(machineLine(next))
		}
		return nil
	}, look...); err != nil {
		return err
	}

	begun := time.Now()
	if err := order(ctx, m); err != nil {
		return err
	}
	if err := w.await(ctx, "the VM of "+m.Name+" runs again, at a new epoch", func() error {
		if err := w.central.Get(ctx, w.key(m.Name), m); err != nil {
			return err
		}
		if m.Status.State != computev1alpha1.MachineStateRunning || m.Status.ExecutionEpoch <= was.x.Spec.Epoch || computev1alpha1.MigrationActive(m.Status.Migration) {
			return fmt.Errorf("%s; its cell runs it at epoch %d", machineLine(m), m.Status.ExecutionEpoch)
		}
		return nil
	}, look...); err != nil {
		return err
	}
	if err := w.await(ctx, "the Machine "+next.Name+" runs with the disk", func() error {
		if err := w.central.Get(ctx, w.key(next.Name), next); err != nil {
			return err
		}
		if next.Status.State != computev1alpha1.MachineStateRunning {
			return errors.New(machineLine(next))
		}
		return nil
	}, look...); err != nil {
		return err
	}
	// The one that has it now is told, and so is whoever detached it.
	if err := w.volumeMayLack(ctx, data, was.host, look...); err != nil {
		return err
	}
	note(ctx, "%s: the disk is another's %.0f s after the order", name, time.Since(begun).Seconds())
	if err := errors.Join(fault(was.host, ctx, false), w.nothingOf(ctx, was.x.Name, c)); err != nil {
		return err
	}
	return w.remove(ctx, m, next)
}

// keepsDisks is Host.KeepsDisks, but the computelet starts again when that ends: it has
// failed often by then, and would try again only minutes later.
func keepsDisks(h *sim.Host, ctx context.Context, keeps bool) error {
	if keeps {
		return h.KeepsDisks(ctx, true)
	}
	return errors.Join(h.KeepsDisks(ctx, false), h.Kill(ctx), h.Start(ctx))
}

// offAndOn powers m off, and on again once its VM has stopped.
func (w *world) offAndOn(ctx context.Context, m *computev1alpha1.Machine) error {
	if err := w.power(ctx, m, computev1alpha1.PowerOff); err != nil {
		return err
	}
	if err := w.isAt(ctx, m, computev1alpha1.MachineStateStopped, 1); err != nil {
		return err
	}
	return w.power(ctx, m, computev1alpha1.PowerOn)
}

// reschedule orders a new place for m.
func (w *world) reschedule(ctx context.Context, m *computev1alpha1.Machine) error {
	return w.annotate(ctx, w.central, m, computev1alpha1.AnnotationReschedule, "free the disk")
}

var silentHostWaits = withLoss("silent-host-by-address",
	"A cell moves a VM offline away from a host that is well, but does not let go of the disk. The storage can cut off only whole hosts by their addresses, and cannot tell whether this one still writes. The VM starts nowhere else, and it is said why. Once the host lets go after all, the VM goes on by itself, and nothing stays blocked.",
	func(ctx context.Context, w *world) error {
		if w.fixture.Volume != nil {
			leaveOut(ctx, "not checked: a host that is alive and silent, as the Machines do not use the simulated storage")
			return nil
		}
		c := w.cells[0]
		class, err := w.class(ctx, "silent", smallVM)
		if err != nil {
			return err
		}
		if err := w.offlineOnly(ctx); err != nil {
			return err
		}
		if err := w.volume(ctx, "waits"); err != nil {
			return err
		}
		m := w.machine("waits", []*cell{c}, withVolume("waits"), ofClass(class))
		writers := w.watchWriters(ctx)
		if err := w.create(ctx, m); err != nil {
			return err
		}
		was, err := w.placeOf(ctx, m)
		if err != nil {
			return err
		}
		h := was.host
		w.atTheEnd(func(ctx context.Context) error {
			return errors.Join(h.KeepsDisks(ctx, false), w.setDrain(ctx, c, h, false))
		})
		if err := errors.Join(h.KeepsDisks(ctx, true), w.setDrain(ctx, c, h, true)); err != nil {
			return err
		}
		waits := func() error {
			a := &runtimev1alpha1.MachineInstance{}
			if err := c.api.Get(ctx, w.key(copyName(m.Name, m.Status.Epoch)), a); err != nil {
				return err
			}
			said := meta.FindStatusCondition(a.Status.Conditions, runtimev1alpha1.ConditionLocalRecovery)
			if said == nil || !strings.Contains(said.Message, "host "+h.Name()+" is alive and has not let go") {
				return errors.New(conditions(a.Status.Conditions))
			}
			if a.Status.Execution == nil || a.Status.Execution.Epoch != was.x.Spec.Epoch {
				return errors.New(line(a))
			}
			return nil
		}
		look := []string{w.in(c, "get machineinstances,volumeattachments,fences -o yaml")}
		if err := w.await(ctx, "the VM waits, as the storage cannot tell whether host "+h.Name()+" still writes", waits, look...); err != nil {
			return err
		}
		if err := w.stays(ctx, 5*time.Second, "it goes on waiting", waits, look...); err != nil {
			return err
		}
		if err := errors.Join(h.KeepsDisks(ctx, false), w.runsAt(ctx, m, 2)); err != nil {
			return err
		}
		if m.Status.Host == h.Name() {
			return w.unexpected("the VM left host "+h.Name(), errors.New(machineLine(m)), 0, look...)
		}
		if err := errors.Join(w.undrain(ctx, c, h), w.nothingOf(ctx, was.x.Name, c)); err != nil {
			return err
		}
		if err := w.await(ctx, "no address is blocked", func() error { return w.addressesBlocked(ctx) }, look...); err != nil {
			return err
		}
		return writers()
	}, BlockByAddress, TwoHosts)
