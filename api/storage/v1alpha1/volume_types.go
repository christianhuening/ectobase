// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// VolumeSpec is what the user asks for.
type VolumeSpec struct {
	// VolumeClassRef names the VolumeClass. It never changes.
	VolumeClassRef LocalObjectReference `json:"volumeClassRef"`
	// Size of the disk. It can only grow, and only if the VolumeClass allows it.
	Size resource.Quantity `json:"size"`
	// VolumePoolSelector restricts the VolumePools that the Volume can be placed on, by
	// their labels.
	// +optional
	VolumePoolSelector *metav1.LabelSelector `json:"volumePoolSelector,omitempty"`
	// AccessMode is SingleWriter, also if it is empty. It never changes.
	// +optional
	AccessMode AccessMode `json:"accessMode,omitempty"`
	// Source is what the volume is filled with when it is created. Without one the volume
	// is empty. A source cannot be added or removed later. Its image reference never
	// changes, but its pull Secret may.
	//
	// While the volume is being filled, the phase is Provisioning, and Ready is False with
	// Importing.
	// +optional
	Source *VolumeSource `json:"source,omitempty"`
}

// VolumeStatus is how far the Volume is. The volume provider and central's controllers
// write it, each their own fields.
type VolumeStatus struct {
	// VolumePoolRef is the VolumePool that the Volume was placed on. It never changes.
	// +optional
	VolumePoolRef *LocalObjectReference `json:"volumePoolRef,omitempty"`
	// Phase is Pending, Provisioning, Available or Failed. Empty means Pending.
	// +optional
	Phase VolumePhase `json:"phase,omitempty"`
	// Capacity is the size that the backend reports. While the volume is being created, it
	// is the size that was asked for.
	// +optional
	Capacity *resource.Quantity `json:"capacity,omitempty"`
	// Handle is what the backend calls the volume.
	// +optional
	Handle string `json:"handle,omitempty"`
	// Holder is the Machine that has the Volume. No other Machine gets it meanwhile. It is
	// empty once the Machine no longer names the Volume, or is deleted, and everything
	// that it had of the Volume is released.
	// +optional
	Holder *VolumeHolder `json:"holder,omitempty"`
	// AttachmentEpoch is the last epoch of the Volume that was given out. It only rises.
	// Each writer of the Volume has its own epoch, and the backend refuses every earlier
	// one.
	// +optional
	AttachmentEpoch int64 `json:"attachmentEpoch,omitempty"`
	// Conditions are Scheduled, Ready, FenceIntegrity while there is an integrity
	// incident, and LastWritesMissing if writes may be missing.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// VolumeHolder names a Machine in the namespace of the Volume.
type VolumeHolder struct {
	// Name of the Machine.
	Name string `json:"name"`
	// UID of the Machine.
	UID types.UID `json:"uid"`
}

// +genclient
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// Volume is a disk that a user asks for. One Machine at a time can use it. It exists on
// its own and keeps its contents when the Machine is deleted.
type Volume struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   VolumeSpec   `json:"spec,omitempty"`
	Status VolumeStatus `json:"status,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// VolumeList is a list of Volume objects.
type VolumeList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []Volume `json:"items"`
}

// VolumeSource is what a Volume is filled with. An image is the only kind.
type VolumeSource struct {
	// Image is a disk image in an OCI registry. Only a VolumePool with the capability
	// oci-disk can import it. The format is described at
	// https://ectobase.dev/providers/disk-artifact/.
	// +optional
	Image *OCIImageSource `json:"image,omitempty"`
}

// OCIImageSource is a disk image in an OCI registry, and how to pull it.
type OCIImageSource struct {
	// Reference to the image with a tag, a digest or both, such as
	// registry.example.com/disks/ubuntu:24.04. A name without a registry is taken from
	// docker.io, as Docker does it.
	//
	// It never changes. Another spelling of the same reference counts as a change too, and
	// is refused.
	Reference string `json:"reference"`
	// PullSecretRef names a Secret of the type kubernetes.io/dockerconfigjson in the
	// namespace of the Volume, with the credentials for the registry. Without one, or if
	// it has no entry for this registry, the image is pulled anonymously.
	//
	// It can be changed, so that a wrong name can be corrected: the Secret is read each
	// time the import is tried. A Volume that is already Failed stays so.
	// +optional
	PullSecretRef *LocalObjectReference `json:"pullSecretRef,omitempty"`
}
