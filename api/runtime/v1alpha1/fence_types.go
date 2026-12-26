// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// FenceReason is why an epoch is fenced. An epoch whose host is alive is
// released by that host, and gets no Fence unless that host cannot say that every write
// arrived, or what became of its guest (ReleaseUnsure), or an operator asks for one.
type FenceReason string

const (
	// FenceReasonHostLost: the instance's host is lost (its cell asked).
	FenceReasonHostLost FenceReason = "HostLost"
	// FenceReasonCellLost: the instance's cell is lost.
	FenceReasonCellLost FenceReason = "CellLost"
	// FenceReasonManual: an operator asked, by annotation.
	FenceReasonManual FenceReason = "Manual"
	// FenceReasonReleaseUnsure: the epoch was given up, and its host let go of a volume
	// without knowing whether every write arrived, or did not let go in time. Or a live
	// migration to another cell was given up, and nobody can say whether its guest left, or
	// it has no target to go on in. That host is alive: only the epoch is cut off, not the host.
	FenceReasonReleaseUnsure FenceReason = "ReleaseUnsure"
)

// FenceEnforcerPhase is how far one enforcer got with a Fence.
type FenceEnforcerPhase string

const (
	// FenceEnforcerEnforced: every backend call the enforcer owed succeeded.
	FenceEnforcerEnforced FenceEnforcerPhase = "Enforced"
	// FenceEnforcerFailed: a backend refused; the enforcer retries.
	FenceEnforcerFailed FenceEnforcerPhase = "Failed"
)

// FenceBlock is what an enforcer's backend still keeps against the clients that a Fence
// cut off (ERI FenceBlock). The highest fenced epoch is no part of it: the backend never
// forgets that, and an old run stays refused.
type FenceBlock string

const (
	// FenceBlockStands: something stands, a block of the host's addresses, say, and the
	// enforcer needs the Fence to know when to lift it.
	FenceBlockStands FenceBlock = "Stands"
	// FenceBlockEndsByItself: something stands, and the backend, which has it on its own
	// record, lifts it by itself once no client is left.
	FenceBlockEndsByItself FenceBlock = "EndsByItself"
	// FenceBlockLifted: nothing stands.
	FenceBlockLifted FenceBlock = "Lifted"
)

// FenceSpec lists what to cut off at the shared backends for one epoch of
// one Machine: one Fence per instance epoch, each entry mapping onto an ERI
// fence verb (subject, up_to_epoch). It never fences beyond what the epoch's own
// grants held, and is immutable, but that HostExclusionRequired and CellLost may be
// set later.
type FenceSpec struct {
	MachineRef MachineReference `json:"machineRef"`
	// Epoch is the fenced machine epoch.
	Epoch  int64       `json:"epoch"`
	Reason FenceReason `json:"reason"`
	// BurnedUpToEpoch, when set, is above Epoch: the highest epoch a
	// migration attempt of the Machine took (its status.migration.
	// lastAttemptEpoch when the Fence was made), never handed out again. The
	// Fence covers the grants of those burned epochs too, a migration target
	// a recovery cut short above all, and fences no network above it. With
	// DelegatedUpToEpoch it is the end of the range that a live migration prepared for
	// another cell, which an operator's recovery ends too.
	// +optional
	BurnedUpToEpoch int64 `json:"burnedUpToEpoch,omitempty"`
	// DelegatedUpToEpoch, when set, is the end of the range delegated after
	// Epoch: central's Fence of an assignment covers the whole range, for the
	// network and for each volume, and ends the delegation at every backend.
	// +optional
	DelegatedUpToEpoch int64 `json:"delegatedUpToEpoch,omitempty"`
	// AssignmentRef is set on every Fence of a delegated Machine. With
	// DelegatedUpToEpoch the Fence is central's, of that assignment: every
	// backend records its delegation as ended, also one that never knew it.
	// Without, it is a cell's, of one execution of the assignment, and never
	// ends the delegation.
	// +optional
	AssignmentRef *AssignmentReference `json:"assignmentRef,omitempty"`
	// Network fences the Machine's interfaces up to Epoch, or up to the
	// epoch of a burned migration target above it that the epoch's recovery
	// cuts off too, at most BurnedUpToEpoch.
	// +optional
	Network *FenceNetwork `json:"network,omitempty"`
	// Volumes fences each volume the epoch held, up to the volume epoch of
	// the epoch's attachment of it: one entry per volume and pool, as a
	// volume moved between pools may have an attachment in each.
	// +optional
	// +listType=atomic
	Volumes []FenceVolume `json:"volumes,omitempty"`
	// Enforcers must each report Enforced before the Fence is Complete: a
	// network grant's provider label, and volumepool/<pool> per volume pool.
	// +optional
	// +listType=set
	Enforcers []string `json:"enforcers,omitempty"`
	// HostAddresses are the storage-network addresses (plain IPs, never CIDRs)
	// of the host the epoch ran on, copied from its central instance's
	// status.hostAddresses. They are set when that host is lost as a whole:
	// reason is HostLost or CellLost, or it is Manual and the instance showed
	// its host's loss, or was on a Lost cell whose exclusion is confirmed, when
	// the Fence was made. A volume's enforcer passes them
	// on (the ERI FenceRequest's host_addresses), so a backend that can cuts
	// off every client at them, not only the fenced holders. A network's does not:
	// no network fences by address. They
	// are never set for a live host (any other Manual Fence): fencing its
	// addresses would cut off healthy workloads on it. Nor are they added for a
	// host that is lost after the Fence was made: a VolumeRuntime that fences by
	// address alone then waits for an operator (HostExclusionRequired).
	// +optional
	// +listType=atomic
	HostAddresses []string `json:"hostAddresses,omitempty"`
	// HostExclusionRequired is set when the host the epoch ran on is lost and
	// nobody vouched for its exclusion (HostLost, and Manual for a lost host),
	// whether or not an address of it is known. It is also set if the host is alive and did
	// not let go in time (ReleaseUnsure); the wait then ends too once that host lets go
	// (HostHealthy). An enforcer that cannot tell
	// that the host is cut off then does not report Enforced, until an operator
	// confirms the exclusion on the Fence (AnnotationHostExclusionConfirmed) or, with
	// CellLost, did so for the cell. It is also set, and never taken back, once the
	// host is lost after the Fence was made, and for Manual whatever is known of the host
	// if an interface requires host fencing and its network does not cut off the
	// interface itself: only the operator can tell then that the VM ended there.
	// +optional
	HostExclusionRequired bool `json:"hostExclusionRequired,omitempty"`
	// CellLost is set by central when every cell that the fenced epochs ran in is
	// Lost and an operator confirmed the exclusion of each. No enforcer waits
	// for the exclusion of the host then.
	// +optional
	CellLost bool `json:"cellLost,omitempty"`
}

// FenceNetwork is the network part of a Fence: subjects {machineUID,
// interface}, fenced up to UpToEpoch.
type FenceNetwork struct {
	MachineUID types.UID `json:"machineUID"`
	UpToEpoch  int64     `json:"upToEpoch"`
	// +optional
	// +listType=set
	Interfaces []string `json:"interfaces,omitempty"`
	// Plugins says, per network plugin (an enforcer of the Fence: a network
	// provider's enforcer is its plugin name), which of Interfaces its
	// networkprovider fences: each interface belongs to every plugin with a
	// grant on it, at least one. Unset, every network enforcer fences every
	// interface.
	// +optional
	// +listType=map
	// +listMapKey=plugin
	Plugins []FenceNetworkPlugin `json:"plugins,omitempty"`
}

// FenceNetworkPlugin is the interfaces of a Fence one network plugin's
// networkprovider fences.
type FenceNetworkPlugin struct {
	Plugin string `json:"plugin"`
	// +listType=set
	Interfaces []string `json:"interfaces"`
}

// FenceVolume is one volume of a Fence.
type FenceVolume struct {
	VolumeUID types.UID `json:"volumeUID"`
	UpToEpoch int64     `json:"upToEpoch"`
	// Pool is the VolumePool whose volumeprovider enforces it.
	Pool string `json:"pool"`
}

// FenceStatus is reported by the enforcers and the lifecycle controller.
type FenceStatus struct {
	// Enforcers holds one entry per enforcer; each enforcer applies only its
	// own, under its own field manager (FenceEnforcerFieldManager).
	// +optional
	// +listType=map
	// +listMapKey=name
	Enforcers []FenceEnforcerStatus `json:"enforcers,omitempty"`
	// Conditions holds Complete, once every enforcer in spec.enforcers reported
	// Enforced, HostHealthy, and Lifted, which says what the Fence still waits for. Whoever
	// made the Fence writes them: central's lifecycle controller, or the cell's.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// Cells holds, on central's Fence, one entry for each cell that has nothing left of
	// what the Fence is about: no execution, no grant, and nothing that a host has not
	// let go of. That cell's broker writes it, and no other writes there. There is none
	// from a cell in which the Host object of such a host was deleted: nobody can say
	// then that it let go.
	// +optional
	// +listType=map
	// +listMapKey=name
	Cells []FenceCellStatus `json:"cells,omitempty"`
}

// FenceCellStatus is a cell's word that nothing of what a Fence is about is left there.
type FenceCellStatus struct {
	// Name and UID are the ComputeCell's.
	Name string    `json:"name"`
	UID  types.UID `json:"uid"`
	// ObservedGeneration is the metadata.generation of the Fence that the broker read.
	ObservedGeneration int64 `json:"observedGeneration"`
}

// FenceEnforcerStatus is one enforcer's report.
type FenceEnforcerStatus struct {
	Name  string             `json:"name"`
	Phase FenceEnforcerPhase `json:"phase"`
	// +optional
	Message string `json:"message,omitempty"`
	// Block says what still stands at the backend once the Fence is Enforced. The Fence
	// goes once that is Lifted for every enforcer, or, after its Machine is gone,
	// EndsByItself. Lifted is for good: no enforcer blocks anybody for the Fence again.
	// Empty: the enforcer did not say yet.
	// +optional
	Block FenceBlock `json:"block,omitempty"`
	// ObservedGeneration is the metadata.generation of the Fence that the enforcer
	// read and made its calls from: the number of the Fence's spec, not the
	// generation of a host. A Fence that takes a further lost host gets another
	// number, and an entry with an older one no longer counts: the enforcer acts
	// again. An entry never goes back to an older number.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// +genclient
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// Fence cuts one epoch of one Machine off at the shared backends. It is named
// <machine>.e<epoch>.<beginning of the Machine's UID> (FenceName). Central makes one for
// an assignment, and a cell its own for an execution of a delegated Machine. Neither is
// copied to the other side.
//
// It goes once its epoch is over and no enforcer needs it any more (FenceBlock), and may
// outlive its Machine until then. Whoever made it deletes it, never a provider. An
// operator may delete it before: the enforcers then lift what stands if HostHealthy is
// True, or if the operator confirmed that the host is off
// (AnnotationHostExclusionConfirmed), or ordered it whatever the host does
// (AnnotationForceLift). Else it waits.
type Fence struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   FenceSpec   `json:"spec,omitempty"`
	Status FenceStatus `json:"status,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// FenceList is a list of Fence objects.
type FenceList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []Fence `json:"items"`
}
