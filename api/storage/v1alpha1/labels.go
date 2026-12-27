// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

const (
	// LabelVolumePool, on a Volume and on its VolumeAttachments, has the VolumePool that
	// the Volume is placed on. The volume provider selects by it.
	LabelVolumePool = "storage.ectobase.dev/volume-pool"
	// LabelVolumeUID, on a VolumeAttachment, has the UID of the Volume. The storage
	// backend knows the volume by it (volume_id in the ERI).
	LabelVolumeUID = "storage.ectobase.dev/volume-uid"
)

// FinalizerVolumeProvider keeps a Volume until its provider has deleted it at the backend,
// and a VolumeAttachment until its provider has withdrawn it there.
const FinalizerVolumeProvider = "storage.ectobase.dev/volumeprovider"
