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
	"github.com/ectobase/ectobase/pkg/sim"
)

var addedDiskStorageAway = scenario("added-disk-storage-away",
	"A host does not reach the storage any more, and a VM that runs there gets another disk. The VM runs on and stays Ready, and says what the disk waits for. It is powered off as asked, and starts again only with the disk, once the storage is back. Then the same happens with one more disk, and the host is drained: the VM goes to another host without its memory, and has every disk there.",
	func(ctx context.Context, w *world) error {
		if w.fixture.Volume != nil {
			leaveOut(ctx, "not checked: a disk that comes while its storage is away, as the Machines do not use the simulated storage")
			return nil
		}
		c := w.cells[0]
		for _, v := range []string{"disk", "second", "third"} {
			if err := w.volume(ctx, v); err != nil {
				return err
			}
		}
		m := w.machine("grows", []*cell{c}, withVolume("disk"))
		if err := w.create(ctx, m); err != nil {
			return err
		}
		_, h, err := w.cellOf(ctx, m)
		if err != nil {
			return err
		}

		if err := w.getsADiskWithoutStorage(ctx, m, c, h, "second"); err != nil {
			return err
		}
		if err := w.power(ctx, m, computev1alpha1.PowerOff); err != nil {
			return err
		}
		if err := w.isAt(ctx, m, computev1alpha1.MachineStateStopped, 1); err != nil {
			return err
		}
		if err := w.power(ctx, m, computev1alpha1.PowerOn); err != nil {
			return err
		}
		if err := w.stays(ctx, 5*time.Second, "the VM does not start without its new disk", func() error {
			x, err := w.execution(ctx, c, m)
			if err != nil {
				return err
			}
			if running(x) {
				return errors.New(line(x))
			}
			return nil
		}, w.in(c, "get machineinstances,volumeattachments -o yaml")); err != nil {
			return err
		}
		if err := w.failsCheck(ctx, c, sim.VolumePlugin, false, h); err != nil {
			return err
		}
		if err := w.runsAt(ctx, m, 1); err != nil {
			return err
		}
		if err := w.devices(ctx, m, h, []string{volumeName, "second"}, nil); err != nil {
			return err
		}

		if err := w.getsADiskWithoutStorage(ctx, m, c, h, "third"); err != nil {
			return err
		}
		w.atTheEnd(func(ctx context.Context) error { return w.setDrain(ctx, c, h, false) })
		if err := w.setDrain(ctx, c, h, true); err != nil {
			return err
		}
		// The host stops the VM. It lets go of the disks only with its plugin.
		if err := w.await(ctx, "the host "+h.Name()+" has stopped the VM of "+m.Name, func() error {
			x, err := w.execution(ctx, c, m)
			if err != nil {
				return err
			}
			if x.Spec.HostRef != nil && x.Spec.HostRef.Name == h.Name() && running(x) {
				return errors.New(line(x))
			}
			return nil
		}, w.in(c, "get machineinstances,volumeattachments -o yaml")); err != nil {
			return err
		}
		if err := w.failsCheck(ctx, c, sim.VolumePlugin, false, h); err != nil {
			return err
		}
		if err := w.runsAt(ctx, m, 2); err != nil {
			return fmt.Errorf("the host %s is drained:\n%w", h.Name(), err)
		}
		if x, err := w.execution(ctx, c, m); err != nil {
			return err
		} else if x.Spec.Migration != nil && x.Spec.Migration.ReceiveAttemptID != "" {
			return w.unexpected("the VM does not come live, as its guest lacks a disk", errors.New(line(x)), 0, w.in(c, "get machineinstances -o yaml"))
		}
		_, to, err := w.cellOf(ctx, m)
		if err != nil {
			return err
		}
		if err := w.devices(ctx, m, to, []string{volumeName, "second", "third"}, nil); err != nil {
			return err
		}
		return w.undrain(ctx, c, h)
	}, TwoHosts)

// getsADiskWithoutStorage takes the storage away from h, where the VM of m runs, and gives m
// the volume. The VM has to run on, and to say for a while that it is Ready without the disk.
func (w *world) getsADiskWithoutStorage(ctx context.Context, m *computev1alpha1.Machine, c *cell, h *sim.Host, volume string) error {
	if err := w.failsCheck(ctx, c, sim.VolumePlugin, true, h); err != nil {
		return err
	}
	x, err := w.execution(ctx, c, m)
	if err != nil {
		return err
	}
	runsOn, err := w.watchRunning(ctx, c, x.Name)
	if err != nil {
		return err
	}
	if err := w.edit(ctx, m, func(s *computev1alpha1.MachineSpec) {
		s.Volumes = append(s.Volumes, computev1alpha1.MachineVolume{Name: volume, VolumeRef: computev1alpha1.LocalObjectReference{Name: volume}})
	}); err != nil {
		return err
	}
	says := func() error {
		x, err := w.execution(ctx, c, m)
		if err != nil {
			return err
		}
		ready := meta.FindStatusCondition(x.Status.Conditions, runtimev1alpha1.ConditionReady)
		if ready == nil || ready.Status != metav1.ConditionTrue || ready.Reason != runtimev1alpha1.ReasonVolumeNotPlugged ||
			!strings.Contains(ready.Message, "volume "+volume) || strings.Contains(ready.Message, "power cycle") {
			return errors.New(line(x))
		}
		return nil
	}
	look := w.in(c, "get machineinstances,volumeattachments -o yaml")
	if err := w.await(ctx, "the VM of "+m.Name+" is Ready, and says what its new volume "+volume+" waits for", says, look); err != nil {
		return err
	}
	if err := w.stays(ctx, 3*time.Second, "the VM of "+m.Name+" stays Ready without the volume "+volume, says, look); err != nil {
		return err
	}
	return runsOn()
}
