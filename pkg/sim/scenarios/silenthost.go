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
	"A host is well, but never lets go of the disks of a VM that is over there. A cell moves a VM offline away from it, inside the cell and to another cell: when the host's time is over, the cell cuts it off by itself, the VM starts where it moved to, and its Machine says what may be missing. A Machine that is deleted there goes as well. Then a disk is detached from a VM that runs, and the host is not sure of the last writes, or says nothing. The VM runs on, and nobody is cut off. The disk is free for another Machine once the VM is powered off and on, or is rescheduled.",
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
				return errors.Join(h.LosesWrites(ctx, false), h.KeepsDisks(ctx, false), w.setDrain(ctx, c, h, false))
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
	if err := w.movesUnsure(ctx, m, here, func(h *sim.Host) error { return w.setDrain(ctx, here, h, true) }, keepsDisks, false,
		func(h *sim.Host) error { return w.undrain(ctx, here, h) }); err != nil {
		return fmt.Errorf("the VM moves inside %s:\n%w", here.Name(), err)
	}
	if err := w.movesUnsure(ctx, m, there, func(*sim.Host) error {
		return errors.Join(w.allow(ctx, m, there), w.migrate(ctx, m, computev1alpha1.MigrationModeOffline))
	}, keepsDisks, false, nil); err != nil {
		return fmt.Errorf("the VM moves to %s:\n%w", there.Name(), err)
	}
	was, err := w.placeOf(ctx, m)
	if err != nil {
		return err
	}
	if err := errors.Join(was.host.KeepsDisks(ctx, true), w.central.Delete(ctx, m)); err != nil {
		return err
	}
	if err := w.await(ctx, "the deleted Machine is gone, although host "+was.host.Name()+" still has its disk", func() error {
		return isGone(ctx, w.central, w.key(m.Name), &computev1alpha1.Machine{})
	}, w.lookBetween(here, there)...); err != nil {
		return err
	}
	if err := errors.Join(keepsDisks(was.host, ctx, false), w.nothingOf(ctx, was.x.Name, was.cell)); err != nil {
		return err
	}
	return writers()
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
