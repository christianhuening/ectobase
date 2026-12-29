// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

// Package cellagent delivers instances placed on a pool from central into the
// pool's cluster and keeps those copies in sync.
package cellagent

import (
	"bytes"
	"fmt"
	"slices"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/structured-merge-diff/v6/fieldpath"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	runtimeac "github.com/ectobase/ectobase/client-go/applyconfigurations/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/applyutil"
)

// FieldManager is the server-side-apply field manager of the cell agent, in both clusters.
const FieldManager = "ectobase-cell-agent"

// Grants are an instance's grants in central, by name.
type Grants struct {
	Network map[string]*runtimev1alpha1.NetworkAttachment
	Volume  map[string]*runtimev1alpha1.VolumeAttachment
}

// placedOn reports whether inst, which holds a place, holds it in cell. It has no grants
// to wait for. An instance of any other kind than that and an assignment is not
// delivered.
func placedOn(inst *runtimev1alpha1.MachineInstance, cell string) bool {
	return inst.Spec.Role == runtimev1alpha1.RoleReservation && inst.Spec.CellRef != nil && inst.Spec.CellRef.Name == cell
}

// Deliverable reports whether the assignment inst may be delivered to this cell for the
// first time: it is placed on cell and every grant it names belongs to it,
// is Ready on that same cell (by name and UID, the instance's cellRef) and is not being
// deleted. A grant's Ready is only meaningful for the cell its provider
// made it Ready on.
func Deliverable(inst *runtimev1alpha1.MachineInstance, grants Grants, cell string) bool {
	ok, _ := firstDelivery(inst, grants, cell)
	return ok
}

// firstDelivery also names the grant to wait for. A cell that does not
// serve this assignment has nothing to report.
func firstDelivery(inst *runtimev1alpha1.MachineInstance, grants Grants, cell string) (bool, string) {
	placed := inst.Spec.CellRef
	if placed == nil || placed.Name != cell {
		return false, ""
	}
	readyOnCell := func(grant client.Object, phase runtimev1alpha1.GrantPhase, ref *runtimev1alpha1.CellObjectReference) bool {
		return belongsTo(grant, inst) && grant.GetDeletionTimestamp().IsZero() &&
			phase == runtimev1alpha1.GrantPhaseReady && ref != nil && *ref == *placed
	}
	for _, iface := range inst.Spec.Interfaces {
		na := grants.Network[iface.AttachmentName]
		if na == nil || !readyOnCell(na, na.Status.Phase, na.Spec.CellRef) {
			return false, "waiting for network grant " + iface.AttachmentName + " in central"
		}
	}
	for _, vol := range inst.Spec.Volumes {
		va := grants.Volume[vol.AttachmentName]
		if va == nil || !readyOnCell(va, va.Status.Phase, va.Spec.CellRef) {
			return false, "waiting for volume grant " + vol.AttachmentName + " in central"
		}
	}
	return true, ""
}

// InstanceReplica returns the pool-cluster copy of a central instance: its
// spec verbatim but spec.hostRef, and its labels plus the central UID, with
// the machine-uid label its spec.machineRef.uid. It
// has no owner, because the Machine exists only in central.
//
// spec.hostRef is the cell's: its host scheduler places the copy (spec §4.4).
// Central never sets it (its admission refuses it), and the copy never
// carries central's: the cell agent's apply would force a placement past the
// host scheduler, and on a bound copy the cell refuses it (a rebind in one
// write), which would stop the copy's sync for good.
func InstanceReplica(inst *runtimev1alpha1.MachineInstance) (*runtimeac.MachineInstanceApplyConfiguration, error) {
	spec := &runtimeac.MachineInstanceSpecApplyConfiguration{}
	if err := applyutil.Convert(inst.Spec, spec); err != nil {
		return nil, fmt.Errorf("copying instance spec: %w", err)
	}
	spec.HostRef = nil
	labels := replicaLabels(inst.Labels, inst.UID)
	// The copy's Machine is its spec's: the cell keys sibling exclusion on
	// the label (cell allocation and fencing design §10 A6).
	if uid := inst.Spec.MachineRef.UID; uid != "" {
		labels[runtimev1alpha1.LabelMachineUID] = string(uid)
	} else {
		delete(labels, runtimev1alpha1.LabelMachineUID)
	}
	return runtimeac.MachineInstance(inst.Name, inst.Namespace).
		WithLabels(labels).
		WithSpec(spec), nil
}

// NetworkAttachmentReplica returns the pool-cluster copy of a central
// NetworkAttachment, owned by the pool-local instance, and the status to copy
// onto it. backendRef is an input of the provider that stays in central.
func NetworkAttachmentReplica(na *runtimev1alpha1.NetworkAttachment, instanceUID types.UID) (obj, status *runtimeac.NetworkAttachmentApplyConfiguration, err error) {
	spec := &runtimeac.NetworkAttachmentSpecApplyConfiguration{}
	if err := applyutil.Convert(networkGrantSpec(na.Spec), spec); err != nil {
		return nil, nil, fmt.Errorf("copying network attachment spec: %w", err)
	}
	obj = runtimeac.NetworkAttachment(na.Name, na.Namespace).
		WithLabels(replicaLabels(na.Labels, na.UID)).
		WithOwnerReferences(instanceOwner(na.Spec.InstanceName, instanceUID)).
		WithSpec(spec)
	status = runtimeac.NetworkAttachment(na.Name, na.Namespace).WithStatus(networkGrantStatus(na))
	return obj, status, nil
}

func networkGrantSpec(spec runtimev1alpha1.NetworkAttachmentSpec) runtimev1alpha1.NetworkAttachmentSpec {
	spec.BackendRef = nil
	return spec
}

func networkGrantStatus(na *runtimev1alpha1.NetworkAttachment) *runtimeac.NetworkAttachmentStatusApplyConfiguration {
	st := runtimeac.NetworkAttachmentStatus().
		WithPhase(na.Status.Phase).
		WithContext(na.Status.Context...)
	if na.Status.LiveMigration {
		st.WithLiveMigration(true)
	}
	if c := readyCondition(na.Status.Conditions); c != nil {
		st.WithConditions(c)
	}
	return st
}

// VolumeAttachmentReplica returns the pool-cluster copy of a central
// VolumeAttachment, owned by the pool-local assignment, and the status to copy
// onto it. No host ever has it: the grants of the executions are the cell's.
// The copy carries the cell agent's finalizer: once it is being deleted, it stays
// until the cell let go of it (see Reconciler.settleVolumeCopies).
func VolumeAttachmentReplica(va *runtimev1alpha1.VolumeAttachment, instanceUID types.UID) (obj, status *runtimeac.VolumeAttachmentApplyConfiguration, err error) {
	spec := &runtimeac.VolumeAttachmentSpecApplyConfiguration{}
	if err := applyutil.Convert(va.Spec, spec); err != nil {
		return nil, nil, fmt.Errorf("copying volume attachment spec: %w", err)
	}
	obj = runtimeac.VolumeAttachment(va.Name, va.Namespace).
		WithLabels(replicaLabels(va.Labels, va.UID)).
		WithOwnerReferences(instanceOwner(va.Spec.InstanceName, instanceUID)).
		WithFinalizers(runtimev1alpha1.FinalizerCellAgent).
		WithSpec(spec)
	status = runtimeac.VolumeAttachment(va.Name, va.Namespace).WithStatus(volumeGrantStatus(va))
	return obj, status, nil
}

func volumeGrantStatus(va *runtimev1alpha1.VolumeAttachment) *runtimeac.VolumeAttachmentStatusApplyConfiguration {
	st := runtimeac.VolumeAttachmentStatus().
		WithPhase(va.Status.Phase).
		WithContext(va.Status.Context...)
	// A cell that moves its Machine itself goes by them.
	if va.Status.LiveMigration {
		st.WithLiveMigration(true)
	}
	if why := va.Status.LiveMigrationRefusal; why != "" {
		st.WithLiveMigrationRefusal(why)
	}
	if c := readyCondition(va.Status.Conditions); c != nil {
		st.WithConditions(c)
	}
	return st
}

// readyCondition is a grant's Ready condition as its provider wrote it in
// central, for its copy, or nil.
func readyCondition(conds []metav1.Condition) *metav1ac.ConditionApplyConfiguration {
	c := meta.FindStatusCondition(conds, runtimev1alpha1.ConditionReady)
	if c == nil {
		return nil
	}
	return metav1ac.Condition().WithType(c.Type).WithStatus(c.Status).WithReason(c.Reason).WithMessage(c.Message).
		WithObservedGeneration(c.ObservedGeneration).WithLastTransitionTime(c.LastTransitionTime)
}

// The apiserver writes a grant and its status separately.
type grantChanges struct {
	main, status bool
}

func networkGrantChanges(na, copied *runtimev1alpha1.NetworkAttachment, owner types.UID) grantChanges {
	return grantChanges{
		main:   !sameGrantMeta(copied, na, na.Spec.InstanceName, owner) || !sameNetworkSpec(copied.Spec, na.Spec),
		status: copied.UID == "" || !apiequality.Semantic.DeepEqual(networkGrantStatus(copied), networkGrantStatus(na)),
	}
}

func volumeGrantChanges(va, copied *runtimev1alpha1.VolumeAttachment, owner types.UID) grantChanges {
	return grantChanges{
		main: !sameGrantMeta(copied, va, va.Spec.InstanceName, owner) || !slices.Contains(copied.Finalizers, runtimev1alpha1.FinalizerCellAgent) ||
			!apiequality.Semantic.DeepEqual(copied.Spec, va.Spec),
		status: copied.UID == "" || !apiequality.Semantic.DeepEqual(volumeGrantStatus(copied), volumeGrantStatus(va)),
	}
}

// Device kinds are a set, so their order can differ in the cell.
func sameNetworkSpec(have, want runtimev1alpha1.NetworkAttachmentSpec) bool {
	want = networkGrantSpec(want)
	if !slices.Equal(have.DeviceKinds, want.DeviceKinds) && sets.New(have.DeviceKinds...).Equal(sets.New(want.DeviceKinds...)) {
		want.DeviceKinds = have.DeviceKinds
	}
	return apiequality.Semantic.DeepEqual(have, want)
}

func sameGrantMeta(copied, original metav1.Object, instance string, owner types.UID) bool {
	ref := metav1.GetControllerOfNoCopy(copied)
	want := instanceOwner(instance, owner)
	return copied.GetUID() != "" && ref != nil && ref.UID == *want.UID && ref.Name == *want.Name &&
		ref.Kind == *want.Kind && ref.APIVersion == *want.APIVersion &&
		ref.BlockOwnerDeletion != nil && *ref.BlockOwnerDeletion == *want.BlockOwnerDeletion &&
		sameGrantLabels(copied, replicaLabels(original.GetLabels(), original.GetUID()))
}

// Other writers can add labels. An extra label the agent applied, though,
// needs another apply to remove it when central no longer has it.
func sameGrantLabels(copied metav1.Object, want map[string]string) bool {
	have := copied.GetLabels()
	for k, v := range want {
		if got, ok := have[k]; !ok || got != v {
			return false
		}
	}
	if len(have) == len(want) {
		return true
	}
	for _, entry := range copied.GetManagedFields() {
		if entry.Manager != FieldManager || entry.Operation != metav1.ManagedFieldsOperationApply || entry.Subresource != "" {
			continue
		}
		var owned fieldpath.Set
		if entry.FieldsV1 == nil || owned.FromJSON(bytes.NewReader(entry.FieldsV1.GetRawBytes())) != nil {
			return false
		}
		for k := range have {
			if _, keep := want[k]; !keep && owned.Has(fieldpath.MakePathOrDie("metadata", "labels", k)) {
				return false
			}
		}
	}
	return true
}

// Fate is what the cell agent does with an instance's pool-cluster copy.
type Fate int

const (
	// Keep leaves the pool cluster as it is.
	Keep Fate = iota
	// Sync delivers the instance, or keeps its copy in sync with central.
	Sync
	// Delete removes the copy: its central original is gone, or replaced by
	// a new incarnation that the next reconcile delivers. The caller confirms
	// it with Superseded against a live read of central first.
	Delete
)

func (f Fate) String() string {
	return [...]string{"Keep", "Sync", "Delete"}[f]
}

// Decide returns what to do with an instance's copy, given its central
// original as the pool-filtered cache shows it (nil if the cache does not
// have it) and its copy (nil if the pool cluster does not). A central that
// cannot be read must never reach Decide as "absent": that would delete
// copies whenever central is unreachable. Delete is only a proposal: absence
// from the cache is not evidence, so the caller deletes only once Superseded
// confirms it, or the original's deletion, against a live read of central. An
// original being deleted waits for its copy: that one goes, and none is made.
func Decide(central, replica *runtimev1alpha1.MachineInstance, deliverable bool) Fate {
	switch {
	case central == nil && replica == nil:
		return Keep
	case central == nil:
		return Delete
	case replica != nil && replica.Labels[runtimev1alpha1.LabelCentralUID] != string(central.UID):
		return Delete
	case central.DeletionTimestamp != nil && replica != nil:
		return Delete
	case central.DeletionTimestamp != nil:
		return Keep
	case replica != nil:
		return Sync // delivery is sticky
	case deliverable:
		return Sync
	default:
		return Keep
	}
}

// Superseded reports whether a copy's central original is gone or replaced,
// given the original's UID as a live, uncached read of central shows it (""
// if central does not have it). That, or the original's own deletion, is the
// only evidence that allows deleting a copy: a live original with the copy's
// central UID keeps the copy, whatever its cell label says.
func Superseded(copied metav1.Object, live types.UID) bool {
	return live == "" || copied.GetLabels()[runtimev1alpha1.LabelCentralUID] != string(live)
}

// replicaLabels are a central object's labels on its copy, plus the central
// UID, without the host label: the cell owns it (cell-apiserver spec §4.4),
// so a central label never binds a copy to a host. The cell agent's applies
// never include it, so they never remove the label the host scheduler sets.
func replicaLabels(labels map[string]string, centralUID types.UID) map[string]string {
	out := make(map[string]string, len(labels)+1)
	for k, v := range labels {
		if k == runtimev1alpha1.LabelHost {
			continue
		}
		out[k] = v
	}
	out[runtimev1alpha1.LabelCentralUID] = string(centralUID)
	return out
}

func instanceOwner(name string, uid types.UID) *metav1ac.OwnerReferenceApplyConfiguration {
	return metav1ac.OwnerReference().
		WithAPIVersion(runtimev1alpha1.SchemeGroupVersion.String()).
		WithKind("MachineInstance").
		WithName(name).
		WithUID(uid).
		WithController(true).
		WithBlockOwnerDeletion(true)
}

func hostRef(h runtimev1alpha1.HostReference) *runtimeac.HostReferenceApplyConfiguration {
	return runtimeac.HostReference().WithName(h.Name).WithUID(h.UID).WithGeneration(h.Generation)
}
