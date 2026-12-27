// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// VolumeAttachmentSpec says which volume of which instance it is for, and which provider
// serves it.
type VolumeAttachmentSpec struct {
	// VolumeRef is the Volume.
	VolumeRef LocalObjectReference `json:"volumeRef"`
	// InstanceName is the instance that has the grant. It never changes.
	InstanceName string `json:"instanceName"`
	// InstanceUID is the UID of that instance. In a cell, on the copy of an assignment's
	// grant, it is still the UID that the assignment has in central. It never changes.
	InstanceUID types.UID `json:"instanceUID"`
	// Volume is the name of the volume in the Machine.
	Volume string `json:"volume"`
	// CellRef is the cell that the instance was placed on.
	// +optional
	CellRef *CellObjectReference `json:"cellRef,omitempty"`
	// Epoch is the Volume's epoch that the grant is for. Each Volume counts its own, so it
	// is not the Machine's epoch.
	Epoch int64 `json:"epoch"`
	// Mode is Active or MigrationTarget.
	Mode GrantMode `json:"mode"`
	// StorageProviderRef is the VolumePool that serves the grant. It is set once the
	// Volume has its place, and never changes. No host takes a grant without one.
	// +optional
	StorageProviderRef *StorageProviderReference `json:"storageProviderRef,omitempty"`
	// Delegation is, on a grant of an assignment, the range of the Volume's epochs that
	// the cell may use. It is set on no other grant.
	// +optional
	Delegation *EpochDelegation `json:"delegation,omitempty"`
	// AssignmentRef is, on a grant of an execution, the assignment and the grant there
	// that this one comes from. It is set on no other grant and never changes.
	// +optional
	AssignmentRef *GrantAssignmentReference `json:"assignmentRef,omitempty"`
}

// VolumeAttachmentStatus is how far the grant is. The volume provider writes it, except
// for hostBinding. hostBinding and authorization are only on the grant of an execution, in
// the cell.
type VolumeAttachmentStatus struct {
	// Phase is Pending, Constrained or Ready. Empty means Pending.
	// +optional
	Phase GrantPhase `json:"phase,omitempty"`
	// AllowedTopology are the cells in which the provider can serve the grant, as
	// selectors over the labels of the ComputeCells. One of them has to match. Empty means
	// any cell, once the phase is Constrained.
	// +optional
	// +listType=atomic
	AllowedTopology []metav1.LabelSelector `json:"allowedTopology,omitempty"`
	// Context is how the host reaches the volume: an encoded VolumeConnection message of
	// the ERI. It is written before the grant becomes Ready.
	// +optional
	Context []byte `json:"context,omitempty"`
	// LiveMigration: the volume allows a live migration. Its VolumeClass permits it, and
	// the provider can pass the volume from one host to another while the VM runs.
	// +optional
	LiveMigration bool `json:"liveMigration,omitempty"`
	// LiveMigrationRefusal says why liveMigration is not true.
	// +optional
	LiveMigrationRefusal LiveMigrationRefusal `json:"liveMigrationRefusal,omitempty"`
	// PromotedEpoch is the epoch at which the provider made this host the writer after a
	// live migration.
	// +optional
	PromotedEpoch int64 `json:"promotedEpoch,omitempty"`
	// Handover is, after a live migration, how the host before this one ended as the
	// volume's writer, as the storage backend has it on record. It is written once,
	// together with promotedEpoch. If it is absent, that is not known.
	// +optional
	Handover *VolumeHandover `json:"handover,omitempty"`
	// HostBinding is the host that the grant is bound to. The cell controller manager
	// writes it. It is only ever replaced by one with a higher revision.
	// +optional
	HostBinding *HostBinding `json:"hostBinding,omitempty"`
	// Authorization is the provider's permission for that host. The host does not touch
	// the volume without it. The condition Authorized says why there is none.
	// +optional
	Authorization *VolumeAuthorization `json:"authorization,omitempty"`
	// Conditions are Ready, Authorized once there is a hostBinding, Delegated on a grant
	// of an assignment, and ProviderAvailable while no provider serves the pool.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +genclient
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// VolumeAttachment allows an instance to use one volume. It is a grant: the storage
// provider admits one writer by it, and refuses every earlier epoch.
//
// An assignment has one for each volume. It delegates epochs, and no host uses it. In the
// cell each execution gets its own.
type VolumeAttachment struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   VolumeAttachmentSpec   `json:"spec,omitempty"`
	Status VolumeAttachmentStatus `json:"status,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// VolumeAttachmentList is a list of VolumeAttachment objects.
type VolumeAttachmentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []VolumeAttachment `json:"items"`
}
