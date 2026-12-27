// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package storage

import (
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// VolumeSpec is what the user asks for.
type VolumeSpec struct {
	// VolumeClassRef names the VolumeClass. It never changes.
	VolumeClassRef LocalObjectReference
	// Size of the disk. It can only grow, and only if the VolumeClass allows it.
	Size resource.Quantity
	// VolumePoolSelector restricts the VolumePools that the Volume can be placed on, by
	// their labels.
	VolumePoolSelector *metav1.LabelSelector
	// AccessMode is SingleWriter, also if it is empty. It never changes.
	AccessMode AccessMode
	// Source is what the volume is filled with when it is created. Without one the volume
	// is empty. A source cannot be added or removed later. Its image reference never
	// changes, but its pull Secret may.
	//
	// While the volume is being filled, the phase is Provisioning, and Ready is False with
	// Importing.
	Source *VolumeSource
}

// VolumeStatus is how far the Volume is. The volume provider and central's controllers
// write it, each their own fields.
type VolumeStatus struct {
	// VolumePoolRef is the VolumePool that the Volume was placed on. It never changes.
	VolumePoolRef *LocalObjectReference
	// Phase is Pending, Provisioning, Available or Failed. Empty means Pending.
	Phase VolumePhase
	// Capacity is the size that the backend reports. While the volume is being created, it
	// is the size that was asked for.
	Capacity *resource.Quantity
	// Handle is what the backend calls the volume.
	Handle string
	// Holder is the Machine that has the Volume. No other Machine gets it meanwhile. It is
	// empty once the Machine no longer names the Volume, or is deleted, and everything
	// that it had of the Volume is released.
	Holder *VolumeHolder
	// AttachmentEpoch is the last epoch of the Volume that was given out. It only rises.
	// Each writer of the Volume has its own epoch, and the backend refuses every earlier
	// one.
	AttachmentEpoch int64
	Conditions      []metav1.Condition
}

// VolumeHolder names a Machine in the namespace of the Volume.
type VolumeHolder struct {
	Name string
	UID  types.UID
}

// +genclient
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// Volume is a disk that a user asks for. One Machine at a time can use it. It exists on
// its own and keeps its contents when the Machine is deleted.
type Volume struct {
	metav1.TypeMeta
	metav1.ObjectMeta

	Spec   VolumeSpec
	Status VolumeStatus
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// VolumeList is a list of Volume objects.
type VolumeList struct {
	metav1.TypeMeta
	metav1.ListMeta

	Items []Volume
}

// VolumeSource is what a Volume is filled with. An image is the only kind.
type VolumeSource struct {
	// Image is a disk image in an OCI registry. Only a VolumePool with the capability
	// oci-disk can import it. The format is described at
	// https://ectobase.dev/providers/disk-artifact/.
	Image *OCIImageSource
}

// OCIImageSource is a disk image in an OCI registry, and how to pull it.
type OCIImageSource struct {
	// Reference to the image with a tag, a digest or both, such as
	// registry.example.com/disks/ubuntu:24.04. A name without a registry is taken from
	// docker.io, as Docker does it.
	//
	// It never changes. Another spelling of the same reference counts as a change too, and
	// is refused.
	Reference string
	// PullSecretRef names a Secret of the type kubernetes.io/dockerconfigjson in the
	// namespace of the Volume, with the credentials for the registry. Without one, or if
	// it has no entry for this registry, the image is pulled anonymously.
	//
	// It can be changed, so that a wrong name can be corrected: the Secret is read each
	// time the import is tried. A Volume that is already Failed stays so.
	PullSecretRef *LocalObjectReference
}
