// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

const (
	// ConditionScheduled reports whether the Volume has a VolumePool.
	ConditionScheduled = "Scheduled"
	// ReasonScheduled: the Volume was placed on a VolumePool.
	ReasonScheduled = "Scheduled"
	// ReasonNoFit: no VolumePool takes the Volume. One has to be Ready, serve the
	// VolumeClass, match the selector, and have room for the size.
	ReasonNoFit = "NoFit"

	// ConditionReady reports, on a Volume, whether it exists at the storage backend and
	// can be attached. On a VolumePool it reports whether its provider can reach the
	// backend and passed its check.
	ConditionReady = "Ready"
	// ReasonReady: the Volume can be attached, or the VolumePool can be used.
	ReasonReady = "Ready"
	// ReasonProvisioning: the backend is creating the volume.
	ReasonProvisioning = "Provisioning"
	// ReasonConflict: the backend already has a volume that contradicts this one.
	ReasonConflict = "Conflict"
	// ReasonInUse: the Volume is being deleted, and a Machine still has it, or the backend
	// still has a user of it. The message names it. The volume is deleted once it is free.
	ReasonInUse = "InUse"
	// ReasonInvalid: the request is invalid or not supported, or the VolumeClass does not
	// allow the Volume to grow.
	ReasonInvalid = "Invalid"
	// ReasonClassNotFound: the VolumeClass does not exist.
	ReasonClassNotFound = "ClassNotFound"
	// ReasonEndpointsUnavailable: the backend of the VolumePool does not answer, or failed
	// its check.
	ReasonEndpointsUnavailable = "EndpointsUnavailable"
	// ReasonImporting: the volume is being filled from its source.
	ReasonImporting = "Importing"
	// ReasonSourceTooLarge: the disk in the source is larger than the Volume. The phase is
	// Failed. Delete the Volume and create it again with a larger size.
	ReasonSourceTooLarge = "SourceTooLarge"
	// ReasonSourceInvalid: the VolumePool cannot import this kind of source. The phase
	// stays as it is, and the provider tries again.
	ReasonSourceInvalid = "SourceInvalid"
	// ReasonSourceRejected: the backend pulled the source and does not accept it as a
	// disk. It is damaged, does not match its annotations, or is unsafe, for example
	// because it refers to other files. The phase is Failed. Delete the Volume and create
	// it again from another source.
	ReasonSourceRejected = "SourceRejected"
	// ReasonSourcePullFailed: the source could not be pulled. If the phase is Failed, the
	// backend has given up. If not, the pull Secret does not have the credentials, and the
	// provider tries again.
	ReasonSourcePullFailed = "SourcePullFailed"
)

// ConditionFenceIntegrity is False while an integrity incident of the storage provider
// names the Volume: the provider found that something it had cut off may still have
// access. The message has the IDs of the incidents. Meanwhile central gives the Volume no
// new epoch. The provider sets the condition, and takes it back once the incident is
// resolved.
const (
	ConditionFenceIntegrity = "FenceIntegrity"
	// ReasonIncident: an open integrity incident names the Volume.
	ReasonIncident = "Incident"
)
