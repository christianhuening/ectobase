// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

// LocalObjectReference names an object. A Secret is in the namespace of the Volume. A
// VolumeClass and a VolumePool have no namespace.
type LocalObjectReference struct {
	// Name of the object.
	Name string `json:"name"`
}

// AccessMode is how a Volume may be attached.
type AccessMode string

const (
	// AccessModeSingleWriter: one Machine at a time can have the Volume. It is the only
	// mode, and an empty access mode means it too.
	AccessModeSingleWriter AccessMode = "SingleWriter"
)

// VolumePhase is how far the provider is with a Volume. Empty means Pending.
type VolumePhase string

const (
	// VolumePhasePending: the volume does not exist at the backend yet.
	VolumePhasePending VolumePhase = "Pending"
	// VolumePhaseProvisioning: the backend is creating the volume, or filling it from its
	// source.
	VolumePhaseProvisioning VolumePhase = "Provisioning"
	// VolumePhaseAvailable: the volume exists and can be attached.
	VolumePhaseAvailable VolumePhase = "Available"
	// VolumePhaseFailed: the backend refused the volume for good. The condition Ready says
	// why.
	VolumePhaseFailed VolumePhase = "Failed"
)

// VolumePoolCapabilityOCIDisk: the backend can fill a Volume from a disk image in an OCI
// registry. A Volume with a source is placed only on a VolumePool with this capability.
const VolumePoolCapabilityOCIDisk = "oci-disk"

// VolumePoolCapabilityWriterHandoff: the backend can pass a volume from one host to
// another while the VM runs. A live migration needs it, for each Volume of the Machine.
// The VolumeClass has to allow it too.
const VolumePoolCapabilityWriterHandoff = "writer-handoff"
