// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// VolumeAttachmentSpec says which volume of which instance it is for, and which provider
// serves it.
type VolumeAttachmentSpec struct {
	VolumeRef    LocalObjectReference
	InstanceName string
	// InstanceUID is the UID of that instance. In a cell, on the copy of an assignment's
	// grant, it is still the UID that the assignment has in central. It never changes.
	InstanceUID types.UID
	Volume      string
	CellRef     *CellObjectReference
	Epoch       int64
	Mode        GrantMode
	// StorageProviderRef is the VolumePool that serves the grant. It is set once the
	// Volume has its place, and never changes. No host takes a grant without one.
	StorageProviderRef *StorageProviderReference
	// Delegation is, on a grant of an assignment, the range of the Volume's epochs that
	// the cell may use. It is set on no other grant.
	Delegation *EpochDelegation
	// AssignmentRef is, on a grant of an execution, the assignment and the grant there
	// that this one comes from. It is set on no other grant and never changes.
	AssignmentRef *GrantAssignmentReference
}

// VolumeAttachmentStatus is how far the grant is. The volume provider writes it, except
// for hostBinding. hostBinding and authorization are only on the grant of an execution, in
// the cell.
type VolumeAttachmentStatus struct {
	// Phase is Pending, Constrained or Ready. Empty means Pending.
	Phase GrantPhase
	// AllowedTopology are the cells in which the provider can serve the grant, as
	// selectors over the labels of the ComputeCells. One of them has to match. Empty means
	// any cell, once the phase is Constrained.
	AllowedTopology []metav1.LabelSelector
	// Context is how the host reaches the volume: an encoded VolumeConnection message of
	// the ERI. It is written before the grant becomes Ready.
	Context []byte
	// LiveMigration: the volume allows a live migration. Its VolumeClass permits it, and
	// the provider can pass the volume from one host to another while the VM runs.
	LiveMigration bool
	// LiveMigrationRefusal says why liveMigration is not true.
	LiveMigrationRefusal LiveMigrationRefusal
	// PromotedEpoch is the epoch at which the provider made this host the writer after a
	// live migration.
	PromotedEpoch int64
	// Handover is, after a live migration, how the host before this one ended as the
	// volume's writer, as the storage backend has it on record. It is written once,
	// together with promotedEpoch. If it is absent, that is not known.
	Handover *VolumeHandover
	// HostBinding is the host that the grant is bound to. The cell controller manager
	// writes it. It is only ever replaced by one with a higher revision.
	HostBinding *HostBinding
	// Authorization is the provider's permission for that host. The host does not touch
	// the volume without it. The condition Authorized says why there is none.
	Authorization *VolumeAuthorization
	// Conditions are Ready, Authorized once there is a hostBinding, Delegated on a grant
	// of an assignment, and ProviderAvailable while no provider serves the pool.
	Conditions []metav1.Condition
}

// +genclient
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// VolumeAttachment allows an instance to use one volume. It is a grant: the storage
// provider admits one writer by it, and refuses every earlier epoch.
//
// An assignment has one for each volume. It delegates epochs, and no host uses it. In the
// cell each execution gets its own.
type VolumeAttachment struct {
	metav1.TypeMeta
	metav1.ObjectMeta

	Spec   VolumeAttachmentSpec
	Status VolumeAttachmentStatus
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// VolumeAttachmentList is a list of VolumeAttachment objects.
type VolumeAttachmentList struct {
	metav1.TypeMeta
	metav1.ListMeta

	Items []VolumeAttachment
}
