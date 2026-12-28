// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package computelet

import (
	"context"
	"errors"
	"fmt"
	"slices"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	corev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/core/v1alpha1"
	machinev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/machine/v1alpha1"
)

// A disk for a guest that runs (models/tla, LiveDisk). An AttachVolume names a path of this
// host, and once its disk was let go that path may be another customer's disk. So three
// things hold for each: it is made only at a runtime that refuses a late copy of it once a
// DetachVolume came (AttachVolumeRequest.order), its disk is unstaged only after such a
// DetachVolume (releaseRemovedVolumes), and no live migration starts before its outcome is
// known (openPlugs).

// plugRunning gives the guest of machine, inst's, which runs, those of volumes that it
// lacks and that this pass staged, and returns the machine as it is then. It repeats each
// call without an answer, also if the machine lists the volume: only an answer ends that.
// What a volume waits for is noted in disks. One is left out, and comes with the next start,
// if the runtime does not promise that its AttachVolume may be repeated.
func (r *instanceReconciler) plugRunning(ctx context.Context, g *gate, inst *runtimev1alpha1.MachineInstance, machine *machinev1alpha1.Machine, volumes []*machinev1alpha1.Volume,
	staged map[string]*corev1alpha1.VolumeDevice, vols map[string]*runtimev1alpha1.VolumeAttachment, disks *onTheWay) (*machinev1alpha1.Machine, error) {
	ref := machine.GetRef()
	if machine.GetState() != machinev1alpha1.MachineState_MACHINE_STATE_RUNNING {
		return machine, nil
	}
	open := r.openPlugs(ref)
	plugged := map[string]*runtimev1alpha1.VolumeAttachment{}
	for n, v := range inst.Spec.Volumes {
		if n == 0 {
			continue // never the boot volume
		}
		i := slices.IndexFunc(volumes, func(m *machinev1alpha1.Volume) bool { return m.GetName() == v.Name })
		if i < 0 || staged[v.Name] == nil {
			continue
		}
		volume, lacks := volumes[i], !keepsVolume(machine, ref, v.Name, volumes[i].GetAttachmentId())
		if !lacks && !slices.ContainsFunc(open, func(k JournalKey) bool { return k.Name == v.Name && k.Attachment == volume.GetAttachmentId() }) {
			continue
		}
		err := r.plugOne(ctx, g, inst, machine, v, volume, staged, open, disks)
		switch {
		case err == nil:
			plugged[v.Name] = vols[v.AttachmentName]
		case errors.Is(err, errNotPromised) && lacks:
		case errors.Is(err, errNotPromised) || ofOneDisk(err):
			disks.note(v.Name, vols[v.AttachmentName], err)
		default:
			return nil, err
		}
	}
	if len(plugged) == 0 {
		return machine, nil
	}
	now, err := r.existingMachine(ctx, ref)
	if err != nil {
		return nil, err
	}
	if now == nil {
		return nil, errors.New("the machine is gone since it got a volume")
	}
	for _, v := range lacking(now, volumes) {
		if va, ok := plugged[v.GetName()]; ok {
			disks.note(v.GetName(), va, errors.New("the machine runtime took it, and does not list it"))
		}
	}
	return now, nil
}

// plugOne makes the AttachVolume of volume, inst's v, for the guest of machine.
func (r *instanceReconciler) plugOne(ctx context.Context, g *gate, inst *runtimev1alpha1.MachineInstance, machine *machinev1alpha1.Machine, v runtimev1alpha1.InstanceVolume, volume *machinev1alpha1.Volume,
	staged map[string]*corev1alpha1.VolumeDevice, open []JournalKey, disks *onTheWay) error {
	other := func(name, attachment string) bool {
		return name == v.Name && attachment != "" && attachment != volume.GetAttachmentId()
	}
	switch {
	case MigrationHolds(inst, machine):
		return &gateRefusal{Reason: runtimev1alpha1.ReasonPending, Waits: true, Message: "it waits for the end of the live migration"}
	case disks.taken[v.Name],
		slices.ContainsFunc(machine.GetVolumes(), func(m *machinev1alpha1.Volume) bool { return other(m.GetName(), m.GetAttachmentId()) }),
		slices.ContainsFunc(open, func(k JournalKey) bool { return other(k.Name, k.Attachment) }):
		return &gateRefusal{Reason: runtimev1alpha1.ReasonPending, Waits: true, Message: "it waits until the guest let go of the volume that had its name before"}
	}
	pctx, err := g.check(ctx, opPlug, "", "")
	if err != nil {
		return err
	}
	if err := r.authorizeVolume(ctx, opPlug, inst, v, staged, g.a.hostUID); err != nil {
		return err
	}
	if _, err := eriCall(onlyPromised(pctx), r, endpointMachineRuntime, r.machines.AttachVolume, &machinev1alpha1.AttachVolumeRequest{Ref: machine.GetRef(), Volume: volume}); err != nil {
		return fmt.Errorf("%w %s: %w", errPlug, v.Name, err)
	}
	return nil
}

// openPlugs are the AttachVolumes of ref's machine without a known outcome.
func (r *instanceReconciler) openPlugs(ref *machinev1alpha1.MachineRef) []JournalKey {
	var out []JournalKey
	for _, e := range r.journal.Unresolved() {
		k := e.Key
		if k.Name, k.Attachment, k.Intent = "", "", ""; e.Op == JournalAttachVolume && k == machineCallKey(ref) {
			out = append(out, e.Key)
		}
	}
	return out
}

// openPlug says why no live migration starts while open has any, "" if it has none: the
// guest may get, or have, a disk that its target lacks.
func openPlug(open []JournalKey) string {
	if len(open) == 0 {
		return ""
	}
	return fmt.Sprintf("whether the guest has the volume %s is not known: the machine runtime did not answer the call for it", open[0].Name)
}
