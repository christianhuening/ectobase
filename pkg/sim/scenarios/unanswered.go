//go:build unix

// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package scenarios

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/pkg/sim"
)

var unansweredCall = scenario("unanswered-call",
	"The machine runtime of a host does not answer the power-on of a VM, and later not the call that gives it a volume. Only that VM waits: the host takes other Machines. It ends by itself when the user powers the VM off, or takes the volume away, and the late call then changes nothing. As a control, the creation of a VM is not answered: then the host takes no other Machine until it is known whether the VM is there.",
	func(ctx context.Context, w *world) error {
		const more = "more"
		c := w.cells[0]
		h := c.Hosts()[0]
		for _, o := range c.Hosts()[1:] {
			w.atTheEnd(func(ctx context.Context) error { return w.setDrain(ctx, c, o, false) })
			if err := w.setDrain(ctx, c, o, true); err != nil {
				return err
			}
		}
		for _, v := range []string{"disk", more} {
			if err := w.volume(ctx, v); err != nil {
				return err
			}
		}
		vm := w.machine("vm", []*cell{c}, withVolume("disk"))
		if err := w.create(ctx, vm); err != nil {
			return err
		}
		off := func() error {
			if err := w.power(ctx, vm, computev1alpha1.PowerOff); err != nil {
				return err
			}
			return w.isAt(ctx, vm, computev1alpha1.MachineStateStopped, 1)
		}
		if err := off(); err != nil {
			return err
		}

		// The power-on.
		if err := w.delays(ctx, h, "UpdatePower"); errors.Is(err, sim.ErrExternal) {
			leaveOut(ctx, "a call that the machine runtime does not answer: %v", err)
			return nil
		} else if err != nil {
			return err
		}
		if err := w.power(ctx, vm, computev1alpha1.PowerOn); err != nil {
			return err
		}
		if err := w.unresolved(ctx, c, h, "UpdatePower"); err != nil {
			return err
		}
		if err := w.takesAnother(ctx, h, "while-on", ""); err != nil {
			return fmt.Errorf("while the power-on of the VM has no answer:\n%w", err)
		}
		if err := w.unresolved(ctx, c, h, "UpdatePower"); err != nil {
			return err
		}
		if err := off(); err != nil {
			return err
		}
		if err := w.unresolved(ctx, c, h); err != nil {
			return fmt.Errorf("the user powered the VM off:\n%w", err)
		}
		if err := h.DelaysCalls(ctx, "UpdatePower", false); err != nil {
			return err
		}
		if err := w.stays(ctx, 5*time.Second, "the VM stays off when the power-on arrives late", func() error {
			inst, err := w.execution(ctx, c, vm)
			if err != nil {
				return err
			}
			if inst.Status.State != runtimev1alpha1.InstanceStateStopped {
				return errors.New(line(inst))
			}
			return nil
		}, w.in(c, "get machineinstances -o yaml")); err != nil {
			return err
		}

		// A volume that the VM gets at its next start.
		if err := w.delays(ctx, h, "AttachVolume"); err != nil {
			return err
		}
		if err := w.edit(ctx, vm, func(s *computev1alpha1.MachineSpec) {
			s.Volumes = append(s.Volumes, computev1alpha1.MachineVolume{Name: more, VolumeRef: computev1alpha1.LocalObjectReference{Name: more}})
		}); err != nil {
			return err
		}
		if err := w.devices(ctx, vm, h, []string{volumeName, interfaceName}, []string{more}); err != nil {
			return err
		}
		if err := w.power(ctx, vm, computev1alpha1.PowerOn); err != nil {
			return err
		}
		if err := w.unresolved(ctx, c, h, "AttachVolume"); err != nil {
			return err
		}
		if err := w.takesAnother(ctx, h, "while-plugged", ""); err != nil {
			return fmt.Errorf("while the AttachVolume of the VM has no answer:\n%w", err)
		}
		if err := w.unresolved(ctx, c, h, "AttachVolume"); err != nil {
			return err
		}
		if err := w.edit(ctx, vm, func(s *computev1alpha1.MachineSpec) { s.Volumes = s.Volumes[:1] }); err != nil {
			return err
		}
		if err := w.runsAt(ctx, vm, 1); err != nil {
			return fmt.Errorf("the user took the volume from the VM:\n%w", err)
		}
		if err := w.unresolved(ctx, c, h); err != nil {
			return err
		}
		if err := w.takesAnother(ctx, h, "next", more); err != nil {
			return fmt.Errorf("the VM gave the Volume %s back:\n%w", more, err)
		}
		if err := h.DelaysCalls(ctx, "AttachVolume", false); err != nil {
			return err
		}
		if err := w.devices(ctx, vm, h, []string{volumeName, interfaceName}, nil); err != nil {
			return fmt.Errorf("the AttachVolume arrived late:\n%w", err)
		}

		// The control: the creation.
		if err := w.delays(ctx, h, "CreateMachine"); err != nil {
			return err
		}
		made, waits := w.machine("made", []*cell{c}), w.machine("waits", []*cell{c})
		if err := w.add(ctx, made); err != nil {
			return err
		}
		if err := w.unresolved(ctx, c, h, "CreateMachine"); err != nil {
			return err
		}
		if err := w.await(ctx, "the host "+h.Name()+" takes no Machine, as it is not known whether the VM is there", func() error {
			rec := &runtimev1alpha1.HostAllocation{}
			if err := c.api.Get(ctx, client.ObjectKey{Name: h.Name()}, rec); err != nil {
				return err
			}
			if !rec.Spec.Quarantine.Has(runtimev1alpha1.QuarantineUnresolvedOperations) {
				return errors.New("its HostAllocation has no quarantine UnresolvedOperations")
			}
			return nil
		}, w.in(c, "get host,hostallocation "+h.Name()+" -o yaml")); err != nil {
			return err
		}
		if err := w.add(ctx, waits); err != nil {
			return err
		}
		if err := w.unplaced(ctx, waits); err != nil {
			return err
		}
		if err := h.DelaysCalls(ctx, "CreateMachine", false); err != nil {
			return err
		}
		for _, m := range []*computev1alpha1.Machine{made, waits} {
			if err := w.runsAt(ctx, m, 1); err != nil {
				return fmt.Errorf("the CreateMachine arrived late:\n%w", err)
			}
		}
		if err := w.remove(ctx, vm, made, waits); err != nil {
			return err
		}
		for _, o := range c.Hosts()[1:] {
			if err := w.undrain(ctx, c, o); err != nil {
				return err
			}
		}
		return nil
	})

// delays has the calls of method to h's machine runtime arrive late, until the scenario
// ends that.
func (w *world) delays(ctx context.Context, h *sim.Host, method string) error {
	w.atTheEnd(func(ctx context.Context) error {
		if err := h.DelaysCalls(ctx, method, false); !errors.Is(err, sim.ErrExternal) {
			return err
		}
		return nil
	})
	return h.DelaysCalls(ctx, method, true)
}

// unresolved waits until the inventory of h has unresolved calls of ops, and of nothing else.
func (w *world) unresolved(ctx context.Context, c *cell, h *sim.Host, ops ...string) error {
	expected := "the host " + h.Name() + " has no call without a known outcome"
	if len(ops) > 0 {
		expected = fmt.Sprintf("the host %s does not know what its calls %v did", h.Name(), ops)
	}
	return w.inventory(ctx, c, h.Name(), expected, time.Now(), func(i *runtimev1alpha1.HostInventory) bool {
		for _, u := range i.UnresolvedOperations {
			if !slices.Contains(ops, u.Op) {
				return false
			}
		}
		return len(ops) == 0 || len(i.UnresolvedOperations) > 0
	})
}

// takesAnother creates the Machine name, which runs on h, and removes it. Its disk is
// volume, if one is given.
func (w *world) takesAnother(ctx context.Context, h *sim.Host, name, volume string) error {
	m := w.machine(name, []*cell{w.cells[0]})
	if volume != "" {
		withVolume(volume)(m)
	}
	if err := w.create(ctx, m); err != nil {
		return fmt.Errorf("the host %s takes another Machine:\n%w", h.Name(), err)
	}
	if m.Status.Host != h.Name() {
		return w.unexpected("the Machine "+name+" runs on "+h.Name(), errors.New(machineLine(m)), 0)
	}
	return w.remove(ctx, m)
}
