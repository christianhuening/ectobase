//go:build unix

// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package scenarios

import (
	"context"
	"errors"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/pkg/sim"
)

var removeHost = withLoss("remove-host",
	"An operator takes a host out of a cell. The cell refuses to delete its Host while it is in service, and while a VM is still on it, which the refusal names. Once the host is drained and off, the Host goes. A lost host cannot be drained: its Host goes once its VM was cut off and nothing blocks the host any more, and until then the refusal names the Fence. An operator who cannot wait forces it, for this registration of the host alone: the host is lost from then on, whether it is off or still on. Its VM is cut off by the address of the host and starts elsewhere, nobody has to confirm anything, and the Host goes. A machine that comes back, or was never off, registers as a new host. One that was never off may still have what the cell no longer knows of, and is restarted.",
	func(ctx context.Context, w *world) error {
		if w.fixture.Volume != nil {
			leaveOut(ctx, "not checked: how a Host is deleted whose Fence blocks it, as the Machines do not use the simulated storage")
			return nil
		}
		c := w.cells[0]
		h := c.Hosts()[0]
		w.hostsDeleted = true
		w.atTheEnd(func(ctx context.Context) error { return w.returnHost(ctx, c, h) })
		class, err := w.class(ctx, "small", corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("256Mi")})
		if err != nil {
			return err
		}
		for _, round := range []struct {
			name string
			run  func(context.Context, *cell, *sim.Host, *computev1alpha1.Machine) error
		}{
			{"drained", w.removesDrained},
			{"lost", w.removesLost},
			{"forced", func(ctx context.Context, c *cell, h *sim.Host, m *computev1alpha1.Machine) error {
				return errors.Join(h.PowerOff(ctx), w.removesByForce(ctx, c, h, m)) // nobody waits until the cell found out that it is off
			}},
			{"forced-on", w.removesRunning},
		} {
			m := w.machine(round.name, []*cell{c}, ofClass(class))
			if err := w.together(ctx, c, h, m); err != nil {
				return err
			}
			was, err := w.hostOf(ctx, c, h)
			if err != nil {
				return err
			}
			if err := w.keepsHost(ctx, c, h, "it is in service"); err != nil {
				return err
			}
			if err := round.run(ctx, c, h, m); err != nil {
				return fmt.Errorf("the host %s (%s):\n%w", h.Name(), round.name, err)
			}
			if err := w.returnHost(ctx, c, h); err != nil {
				return fmt.Errorf("the machine of the deleted Host %s (%s) starts again:\n%w", h.Name(), round.name, err)
			}
			now, err := w.hostOf(ctx, c, h)
			if err != nil {
				return err
			}
			if now.UID == was.UID || now.Spec.Drain {
				return w.unexpected("the machine registered as a new host", fmt.Errorf("the Host has the UID %s and spec.drain=%t, before it was %s", now.UID, now.Spec.Drain, was.UID), 0, w.in(c, "get host "+h.Name()+" -o yaml"))
			}
			if err := w.remove(ctx, m); err != nil {
				return err
			}
		}
		return nil
	}, BlockByAddress, TwoHosts)

// removesDrained: the VM has nowhere to go at first, so it is still there while the host drains.
func (w *world) removesDrained(ctx context.Context, c *cell, h *sim.Host, m *computev1alpha1.Machine) error {
	for _, o := range c.Hosts() {
		if err := w.setDrain(ctx, c, o, true); err != nil {
			return err
		}
	}
	if err := w.keepsHost(ctx, c, h, "the instance "+w.ns+"/"+w.run(m, 1)); err != nil {
		return err
	}
	for _, o := range c.Hosts() {
		if o.Name() != h.Name() {
			if err := w.undrain(ctx, c, o); err != nil {
				return err
			}
		}
	}
	if err := w.drained(ctx, c, h); err != nil {
		return err
	}
	if err := errors.Join(h.PowerOff(ctx), w.deleteHost(ctx, c, h)); err != nil {
		return err
	}
	return w.notCutOff(ctx, c, m)
}

// removesLost: the VM runs elsewhere, and the storage still blocks the address of its old host.
func (w *world) removesLost(ctx context.Context, c *cell, h *sim.Host, m *computev1alpha1.Machine) error {
	f := &runtimev1alpha1.Fence{ObjectMeta: metav1.ObjectMeta{Namespace: w.ns, Name: fenceName(m, m.Status.ExecutionEpoch)}}
	if err := h.PowerOff(ctx); err != nil {
		return err
	}
	if err := w.elsewhere(ctx, c, h, m); err != nil {
		return err
	}
	if err := w.stands(ctx, c, f, "is lost"); err != nil {
		return err
	}
	if err := w.keepsHost(ctx, c, h, "the Fence "+f.Namespace+"/"+f.Name); err != nil {
		return err
	}
	if err := errors.Join(w.annotate(ctx, c.api, f, runtimev1alpha1.AnnotationHostExclusionConfirmed, "powered off"), c.api.Delete(ctx, f)); err != nil {
		return err
	}
	if err := w.await(ctx, "nothing blocks the host "+h.Name()+" any more, so its Host can be deleted", func() error { return w.deleteHost(ctx, c, h) },
		w.in(c, "get fences,machineinstances,networkattachments,volumeattachments -o yaml")); err != nil {
		return err
	}
	return w.await(ctx, "the Host is gone, so its Fence goes too", func() error {
		return isGone(ctx, c.api, client.ObjectKeyFromObject(f), &runtimev1alpha1.Fence{})
	}, w.in(c, "get fence "+f.Name+" -o yaml"))
}

// removesByForce: the cell did not find the host lost, but from the deletion of its Host on all
// goes as if it had. Only the Host goes by itself, though the storage still blocks the address.
func (w *world) removesByForce(ctx context.Context, c *cell, h *sim.Host, m *computev1alpha1.Machine) error {
	f := &runtimev1alpha1.Fence{ObjectMeta: metav1.ObjectMeta{Namespace: w.ns, Name: fenceName(m, m.Status.ExecutionEpoch)}}
	host, err := w.hostOf(ctx, c, h)
	if err != nil {
		return err
	}
	if err := w.annotate(ctx, c.api, host, runtimev1alpha1.AnnotationForceDelete, "another-registration"); err != nil {
		return err
	}
	if err := w.keepsHost(ctx, c, h, runtimev1alpha1.AnnotationForceDelete+"="+string(host.UID)); err != nil {
		return err
	}
	if err := w.forceDeleteHost(ctx, c, h); err != nil {
		return err
	}
	if err := w.elsewhere(ctx, c, h, m); err != nil {
		return err
	}
	if err := w.recoveryIsOver(ctx, m); err != nil {
		return err
	}
	if err := w.await(ctx, "the VM was cut off, so the Host is gone", func() error {
		now, err := w.hostOf(ctx, c, h)
		if err == nil && now.UID == host.UID {
			return fmt.Errorf("it is there: %s", conditions(now.Status.Conditions))
		}
		return client.IgnoreNotFound(err)
	}, w.in(c, "get hosts,machineinstances,fences -o yaml")); err != nil {
		return err
	}
	if err := c.api.Get(ctx, client.ObjectKeyFromObject(f), f); err != nil {
		return err
	}
	if len(f.Spec.HostAddresses) == 0 || f.Annotations[runtimev1alpha1.AnnotationHostExclusionConfirmed] != "" {
		return w.unexpected("the Fence cut the deleted host off by its address, and nobody confirmed anything", fmt.Errorf("%s: %v", line(f), f.Spec), 0, w.in(c, "get fence "+f.Name+" -o yaml"))
	}
	// The storage still blocks the address, as after any loss of a host that never comes back.
	if err := errors.Join(w.annotate(ctx, c.api, f, runtimev1alpha1.AnnotationHostExclusionConfirmed, "powered off"), c.api.Delete(ctx, f)); err != nil {
		return err
	}
	return w.await(ctx, "an operator ended the Fence of the deleted host", func() error {
		return isGone(ctx, c.api, client.ObjectKeyFromObject(f), &runtimev1alpha1.Fence{})
	}, w.in(c, "get fence "+f.Name+" -o yaml"))
}

// removesRunning: the machine runs on, and registers as a new host at once. What it had of m it lets go
// of only if it gets to that before the cell forgets m. So it is restarted, as the guide for operators says.
func (w *world) removesRunning(ctx context.Context, c *cell, h *sim.Host, m *computev1alpha1.Machine) error {
	was, err := w.hostOf(ctx, c, h)
	if err != nil {
		return err
	}
	if err := w.removesByForce(ctx, c, h, m); err != nil {
		return err
	}
	if err := w.await(ctx, "the host "+h.Name()+", which was never off, registered as a new one", func() error {
		now, err := w.hostOf(ctx, c, h)
		if err == nil && now.UID == was.UID {
			return errors.New("the old Host is there")
		}
		return err
	}, w.in(c, "get host "+h.Name()+" -o yaml")); err != nil {
		return err
	}
	return h.Reboot(ctx)
}

func (w *world) hostOf(ctx context.Context, c *cell, h *sim.Host) (*runtimev1alpha1.Host, error) {
	host := &runtimev1alpha1.Host{}
	return host, c.api.Get(ctx, client.ObjectKey{Name: h.Name()}, host)
}

func (w *world) deleteHost(ctx context.Context, c *cell, h *sim.Host) error {
	return c.api.Delete(ctx, &runtimev1alpha1.Host{ObjectMeta: metav1.ObjectMeta{Name: h.Name()}})
}

// forceDeleteHost deletes the Host of h as an operator does who does not wait for what
// depends on it.
func (w *world) forceDeleteHost(ctx context.Context, c *cell, h *sim.Host) error {
	host, err := w.hostOf(ctx, c, h)
	if err != nil {
		return err
	}
	if err := w.annotate(ctx, c.api, host, runtimev1alpha1.AnnotationForceDelete, string(host.UID)); err != nil {
		return err
	}
	return w.deleteHost(ctx, c, h)
}

// keepsHost checks that c refuses to delete the Host of h, and says why.
func (w *world) keepsHost(ctx context.Context, c *cell, h *sim.Host, why string) error {
	if err := w.deleteHost(ctx, c, h); !apierrors.IsForbidden(err) || !strings.Contains(err.Error(), why) {
		return w.unexpected(fmt.Sprintf("the cell refuses to delete the Host %s, and says %q", h.Name(), why), fmt.Errorf("the answer was: %v", err), 0,
			w.in(c, "get hosts,machineinstances,fences -o yaml"))
	}
	return nil
}
