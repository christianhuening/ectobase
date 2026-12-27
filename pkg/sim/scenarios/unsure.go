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

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
	"github.com/ectobase/ectobase/pkg/sim"
)

var unsureSource = withLoss("unsure-source",
	"A cell moves its VMs, live and offline, away from a host that lets go of the disks without knowing whether every write arrived. The cell cuts each old epoch off by itself, also without central, and the VM starts from its disks where it moved to. Between cells it is the same. The host of the last move even reboots before it says anything. Then a VM's process dies on such a host, and starts again, and its Machine is deleted, and goes. Each time the Volumes say that writes may be missing, until somebody acknowledges it, and one event does. After a move and a deletion where every write arrived they say nothing.",
	func(ctx context.Context, w *world) error { return w.unsure(ctx) }, TwoCells, TwoHosts)

func (w *world) unsure(ctx context.Context) error {
	here, there := w.cells[0], w.cells[1]
	class, err := w.class(ctx, "unsure", smallVM)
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
	// One moves live, with two disks. The other has one, whose class forbids that.
	for _, name := range []string{"live", "live-more"} {
		if err := w.volume(ctx, name); err != nil {
			return err
		}
	}
	live := w.machine("live", w.cells[:1], withVolume("live"), ofClass(class))
	live.Spec.Volumes = append(live.Spec.Volumes, computev1alpha1.MachineVolume{Name: "more", VolumeRef: computev1alpha1.LocalObjectReference{Name: "live-more"}})
	if err := w.offlineOnly(ctx); err != nil {
		return err
	}
	if err := w.volume(ctx, "offline"); err != nil {
		return err
	}
	offline := w.machine("offline", w.cells[:1], withVolume("offline"), ofClass(class))
	writers := w.watchWriters(ctx)

	for _, m := range []*computev1alpha1.Machine{live, offline} {
		if err := w.create(ctx, m); err != nil {
			return err
		}
		if err := w.movesUnsure(ctx, m, here, func(h *sim.Host) error {
			w.atTheEnd(w.env.Central().Start)
			if err := w.env.Central().Stop(ctx); err != nil {
				return err
			}
			return w.setDrain(ctx, here, h, true)
		}, (*sim.Host).LosesWrites, false, func(h *sim.Host) error {
			if err := w.env.Central().Start(ctx); err != nil {
				return err
			}
			return w.undrain(ctx, here, h)
		}); err != nil {
			return fmt.Errorf("the VM of %s moves inside %s:\n%w", m.Name, here.Name(), err)
		}
		mode := computev1alpha1.MigrationModeLive
		if m == offline {
			mode = computev1alpha1.MigrationModeOffline
		}
		moves := func(to *cell) func(*sim.Host) error {
			return func(*sim.Host) error {
				if err := w.allow(ctx, m, to); err != nil {
					return err
				}
				return w.migrate(ctx, m, mode)
			}
		}
		if err := w.movesUnsure(ctx, m, there, moves(there), (*sim.Host).LosesWrites, false, nil); err != nil {
			return fmt.Errorf("the VM of %s moves to %s:\n%w", m.Name, there.Name(), err)
		}
		if m != live {
			continue
		}
		// The disks are only gone with the old boot of the host, which nobody can vouch for.
		if err := w.movesUnsure(ctx, m, here, moves(here), (*sim.Host).KeepsDisks, true, nil); err != nil {
			return fmt.Errorf("the VM of %s moves to %s, and its old host reboots:\n%w", m.Name, here.Name(), err)
		}
		if err := w.movesUnsure(ctx, m, here, nil, (*sim.Host).LosesWrites, false, nil); err != nil {
			return fmt.Errorf("the VM of %s ends by itself:\n%w", m.Name, err)
		}
		if err := w.goesUnsure(ctx, m, here); err != nil {
			return fmt.Errorf("the Machine %s is deleted:\n%w", m.Name, err)
		}
	}
	// The control: where every write arrived, nobody says otherwise.
	if err := w.movesSure(ctx, offline, here); err != nil {
		return fmt.Errorf("the VM of %s moves to %s from a host that says that every write arrived:\n%w", offline.Name, here.Name(), err)
	}
	if err := w.lacksNothing(ctx, offline); err != nil {
		return err
	}
	if err := w.remove(ctx, offline); err != nil {
		return err
	}
	if err := w.lacksNothing(ctx, offline); err != nil {
		return err
	}
	return writers()
}

// movesUnsure is leavesUnsure of a host that is well again afterwards, so that nothing is
// left of the epoch.
func (w *world) movesUnsure(ctx context.Context, m *computev1alpha1.Machine, to *cell, order func(*sim.Host) error, fault func(*sim.Host, context.Context, bool) error, reboots bool, after func(*sim.Host) error) error {
	was, err := w.placeOf(ctx, m)
	if err != nil {
		return err
	}
	if err := w.leavesUnsure(ctx, m, was, to, order, fault, reboots, after); err != nil {
		return err
	}
	return errors.Join(fault(was.host, ctx, false), w.nothingOf(ctx, was.x.Name, was.cell))
}

// movesSure moves m offline to the cell to, and waits until nothing is left of the epoch
// before.
func (w *world) movesSure(ctx context.Context, m *computev1alpha1.Machine, to *cell) error {
	was, err := w.placeOf(ctx, m)
	if err != nil {
		return err
	}
	epoch := m.Status.Epoch
	if err := w.allow(ctx, m, to); err != nil {
		return err
	}
	if err := w.migrate(ctx, m, computev1alpha1.MigrationModeOffline); err != nil {
		return err
	}
	if err := w.await(ctx, "the VM of "+m.Name+" runs in "+to.Name()+", and its migration succeeded", func() error {
		if err := w.central.Get(ctx, w.key(m.Name), m); err != nil {
			return err
		}
		c := meta.FindStatusCondition(m.Status.Conditions, computev1alpha1.ConditionMigration)
		if m.Status.Epoch <= epoch || m.Status.State != computev1alpha1.MachineStateRunning || c == nil || c.Reason != computev1alpha1.ReasonSucceeded {
			return errors.New(machineLine(m))
		}
		return nil
	}, w.lookBetween(was.cell, to)...); err != nil {
		return err
	}
	return w.nothingOf(ctx, was.x.Name, was.cell)
}

// vmPlace is where a Machine's VM is.
type vmPlace struct {
	cell *cell
	host *sim.Host
	x    *runtimev1alpha1.MachineInstance
}

func (w *world) placeOf(ctx context.Context, m *computev1alpha1.Machine) (vmPlace, error) {
	if err := w.central.Get(ctx, w.key(m.Name), m); err != nil {
		return vmPlace{}, err
	}
	c, h, err := w.cellOf(ctx, m)
	if err != nil {
		return vmPlace{}, err
	}
	_, x, err := w.placesOf(ctx, c, m)
	if err == nil && x == nil {
		err = fmt.Errorf("%s has no instance in %s", m.Name, c.Name())
	}
	return vmPlace{c, h, x}, err
}

// leavesUnsure has m leave its place was by order, after fault has begun on that host,
// and waits until its VM runs on another host of the cell to and the Machine says what it
// may have lost. A host that reboots does so once it was told to let go of the disks.
// Without an order the VM's process dies, and may start again on the same host.
func (w *world) leavesUnsure(ctx context.Context, m *computev1alpha1.Machine, was vmPlace, to *cell, order func(*sim.Host) error, fault func(*sim.Host, context.Context, bool) error, reboots bool, after func(*sim.Host) error) error {
	from, host, old := was.cell, was.host, was.x
	look := w.lookBetween(from, to)
	warned, err := w.warnings(ctx, m)
	if err != nil {
		return err
	}
	if err := fault(host, ctx, true); err != nil {
		return err
	}
	ends := order == nil
	if ends {
		order = func(h *sim.Host) error { return h.EndMachine(ctx, m.UID) }
	}
	begun := time.Now()
	if err := order(host); err != nil {
		return err
	}
	if reboots {
		if err := w.await(ctx, host.Name()+" is told to let go of a disk of "+old.Name, func() error {
			list := &runtimev1alpha1.VolumeAttachmentList{}
			if err := from.api.List(ctx, list, client.InNamespace(w.ns)); err != nil {
				return err
			}
			for _, g := range list.Items {
				if strings.HasPrefix(g.Name, old.Name+".") && !g.DeletionTimestamp.IsZero() {
					return nil
				}
			}
			return errors.New("none of its grants is being deleted")
		}, look...); err != nil {
			return err
		}
		if err := errors.Join(fault(host, ctx, false), host.Reboot(ctx)); err != nil {
			return err
		}
	}
	var x *runtimev1alpha1.MachineInstance
	if err := w.await(ctx, "the VM of "+m.Name+" runs in "+to.Name()+", at a new epoch", func() error {
		var err error
		if _, x, err = w.placesOf(ctx, to, m); err != nil {
			return err
		}
		if x == nil {
			return errors.New("it has no host there")
		}
		if x.UID == old.UID || !running(x) || !x.DeletionTimestamp.IsZero() || x.Spec.Role == runtimev1alpha1.RoleMigrationTarget ||
			meta.IsStatusConditionTrue(x.Status.Conditions, runtimev1alpha1.ConditionRecoveryRequested) || x.Spec.Migration != nil {
			return errors.New(line(x))
		}
		return nil
	}, look...); err != nil {
		return err
	}
	took := time.Since(begun)
	if to == from && x.Spec.HostRef.Name == host.Name() && !ends {
		return w.unexpected("the VM of "+m.Name+" left host "+host.Name(), errors.New(line(x)), 0, look...)
	}
	if t := x.Spec.TargetHostRef; m.Name != "offline" && !ends && (t == nil || t.Name != x.Spec.HostRef.Name) {
		return w.unexpected("the VM of "+m.Name+" starts again on the host that it moved to", errors.New(line(x)), 0, look...)
	}
	if after != nil {
		if err := after(host); err != nil {
			return err
		}
	}
	if err := w.await(ctx, "the Machine "+m.Name+" runs, and says that the last writes on host "+host.Name()+" may be missing", func() error {
		if err := w.central.Get(ctx, w.key(m.Name), m); err != nil {
			return err
		}
		said := []string{machineLine(m)}
		found := false
		for _, kind := range []string{computev1alpha1.ConditionMigration, computev1alpha1.ConditionRecovery} {
			c := meta.FindStatusCondition(m.Status.Conditions, kind)
			if c == nil {
				continue
			}
			said = append(said, fmt.Sprintf("%s=%s/%s: %s", kind, c.Status, c.Reason, c.Message))
			// After a VM that ended by itself central names the epoch that runs, and the event the host.
			fresh := strings.Contains(c.Message, "host "+host.Name()+" ") || ends && kind == computev1alpha1.ConditionRecovery && strings.Contains(c.Message, fmt.Sprintf("epoch %d;", m.Status.Epoch))
			found = found || fresh && c.Reason != computev1alpha1.ReasonAdvancing && strings.Contains(c.Message, "may be missing")
			if m.Name != "offline" && kind == computev1alpha1.ConditionMigration && c.Reason == computev1alpha1.ReasonSucceeded {
				return errors.New("a live migration without the guest's memory is no success:\n" + c.Message)
			}
		}
		if !found || m.Status.Host != x.Spec.HostRef.Name || m.Status.State != computev1alpha1.MachineStateRunning || computev1alpha1.MigrationActive(m.Status.Migration) {
			return errors.New(strings.Join(said, "\n"))
		}
		return nil
	}, look...); err != nil {
		return err
	}
	if err := w.mayLack(ctx, m, host, warned, look...); err != nil {
		return err
	}
	note(ctx, "%s, %s -> %s: the VM runs again after %.0f s", m.Name, host.Name(), x.Spec.HostRef.Name, took.Seconds())
	return nil
}

// goesUnsure deletes m, whose host in c is not sure of the last writes. It goes with all that
// it had, but for its volumes, which say that they may lack writes.
func (w *world) goesUnsure(ctx context.Context, m *computev1alpha1.Machine, c *cell) error {
	_, host, err := w.cellOf(ctx, m)
	if err != nil {
		return err
	}
	warned, err := w.warnings(ctx, m)
	if err != nil {
		return err
	}
	if err := host.LosesWrites(ctx, true); err != nil {
		return err
	}
	if err := w.central.Delete(ctx, m); err != nil {
		return err
	}
	if err := w.await(ctx, "the deleted Machine "+m.Name+" is gone, and so are its copies", func() error {
		for _, api := range []client.Client{w.central, c.api} {
			for _, l := range []client.ObjectList{&runtimev1alpha1.MachineInstanceList{}, &runtimev1alpha1.VolumeAttachmentList{}, &runtimev1alpha1.NetworkAttachmentList{}, &runtimev1alpha1.FenceList{}} {
				left, err := w.objects(ctx, api, l)
				if err != nil {
					return err
				}
				for _, o := range left {
					if o.GetLabels()[runtimev1alpha1.LabelMachineUID] == string(m.UID) {
						return errors.New(line(o) + " is there")
					}
				}
			}
		}
		return isGone(ctx, w.central, w.key(m.Name), &computev1alpha1.Machine{})
	}, w.lookBetween(c, c)...); err != nil {
		return err
	}
	if err := w.mayLack(ctx, m, host, warned); err != nil {
		return err
	}
	return host.LosesWrites(ctx, false)
}

// warnings counts the Warning events that say that m may have lost its last writes.
func (w *world) warnings(ctx context.Context, m *computev1alpha1.Machine) (int, error) {
	events := &corev1.EventList{}
	if err := w.central.List(ctx, events, client.InNamespace(w.ns)); err != nil {
		return 0, err
	}
	n := 0
	for _, e := range events.Items {
		if e.InvolvedObject.UID == m.UID && e.Type == corev1.EventTypeWarning && strings.Contains(e.Message, "may be missing") {
			n++
		}
	}
	return n, nil
}

// missingWrites is what the Volume name says of its last writes, nil for nothing.
func (w *world) missingWrites(ctx context.Context, name string) (*storagev1alpha1.Volume, *metav1.Condition, error) {
	v := &storagev1alpha1.Volume{}
	if err := w.central.Get(ctx, w.key(name), v); err != nil {
		return nil, nil, err
	}
	return v, meta.FindStatusCondition(v.Status.Conditions, storagev1alpha1.ConditionLastWritesMissing), nil
}

// lacksNothing: none of m's Volumes says that writes may be missing.
func (w *world) lacksNothing(ctx context.Context, m *computev1alpha1.Machine) error {
	for _, v := range m.Spec.Volumes {
		if _, c, err := w.missingWrites(ctx, v.VolumeRef.Name); err != nil {
			return err
		} else if c != nil {
			return w.unexpected("every write to "+v.VolumeRef.Name+" arrived", errors.New(c.Message), 0, w.inCentral("get volumes -o yaml"))
		}
	}
	return nil
}

// mayLack checks that each Volume of m says that writes from host may be missing, until
// somebody acknowledges it, and that one event more than the warned ones says so.
func (w *world) mayLack(ctx context.Context, m *computev1alpha1.Machine, host *sim.Host, warned int, look ...string) error {
	look = append(look, w.inCentral("get volumes,machineinstances,events -o yaml"))
	for _, v := range m.Spec.Volumes {
		if err := w.volumeMayLack(ctx, v.VolumeRef.Name, host, look...); err != nil {
			return err
		}
	}
	return w.await(ctx, "one event more says that "+m.Name+" may have lost its last writes", func() error {
		if n, err := w.warnings(ctx, m); err != nil || n != warned+1 {
			return errors.Join(err, fmt.Errorf("%d do, and %d did before", n, warned))
		}
		return nil
	}, look...)
}

func (w *world) volumeMayLack(ctx context.Context, name string, host *sim.Host, look ...string) error {
	if err := w.await(ctx, "the Volume "+name+" says that writes from host "+host.Name()+" may be missing", func() error {
		v, c, err := w.missingWrites(ctx, name)
		if err != nil {
			return err
		}
		if c == nil || !strings.Contains(c.Message, "host "+host.Name()+" ") {
			return errors.New(conditions(v.Status.Conditions))
		}
		return w.central.Patch(ctx, v, client.RawPatch(mergePatch, fmt.Appendf(nil, `{"metadata":{"annotations":{%q:"%d"}}}`,
			storagev1alpha1.AnnotationMissingWritesAcknowledged, storagev1alpha1.MissingWritesEpoch(v))))
	}, look...); err != nil {
		return err
	}
	return w.await(ctx, "the Volume "+name+" says it no more once that is acknowledged", func() error {
		_, c, err := w.missingWrites(ctx, name)
		if err == nil && c != nil {
			err = errors.New(c.Message)
		}
		return err
	}, look...)
}

// watchWriters looks all the while that no storage lets two attachments write to one
// volume. The returned func ends that and says what it saw.
func (w *world) watchWriters(ctx context.Context) func() error {
	ctx, stop := context.WithCancel(ctx)
	w.atTheEnd(func(context.Context) error { stop(); return nil })
	seen := make(chan error, 1)
	go func() {
		var wrong error
		for ctx.Err() == nil && wrong == nil {
			wrong = w.oneWriter(ctx)
			time.Sleep(10 * time.Millisecond)
		}
		seen <- wrong
	}()
	return func() error {
		stop()
		if err := <-seen; err != nil {
			return w.unexpected("at most one attachment may write to a volume", err, 0)
		}
		return nil
	}
}
