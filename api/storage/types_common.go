// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package storage

// LocalObjectReference names an object. A Secret is in the namespace of the Volume. A
// VolumeClass and a VolumePool have no namespace.
type LocalObjectReference struct {
	Name string
}

// AccessMode is how a Volume may be attached.
type AccessMode string

const (
	// AccessModeSingleWriter: one Machine at a time can have the Volume. It is the only
	// mode, and an empty access mode means it too.
	AccessModeSingleWriter AccessMode = "SingleWriter"
)

// EffectiveAccessMode is m, or SingleWriter when m is empty.
func EffectiveAccessMode(m AccessMode) AccessMode {
	if m == "" {
		return AccessModeSingleWriter
	}
	return m
}

// VolumePhase is how far the provider is with a Volume. Empty means Pending.
type VolumePhase string

const (
	VolumePhasePending      VolumePhase = "Pending"
	VolumePhaseProvisioning VolumePhase = "Provisioning"
	VolumePhaseAvailable    VolumePhase = "Available"
	VolumePhaseFailed       VolumePhase = "Failed"
)
