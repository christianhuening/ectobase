// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import runtimeapi "github.com/ectobase/ectobase/api/runtime"

// How large a delegated range of epochs is.
const (
	// DelegatedEpochs is the length of every range: an assignment at epoch N gives its
	// cell the epochs N+1 to N+1000. Each of its grants gives as many epochs of its own
	// volume or interface.
	DelegatedEpochs = runtimeapi.DelegatedEpochs
	// DelegatedEpochsLow is how many epochs of a range have to be used until it counts as
	// low.
	DelegatedEpochsLow = runtimeapi.DelegatedEpochsLow
	// MaxDelegatedMachineEpoch is the highest epoch at which a range of a Machine and its
	// interfaces may end (2^32-1).
	MaxDelegatedMachineEpoch = runtimeapi.MaxDelegatedMachineEpoch
	// MaxDelegatedVolumeEpoch is the highest epoch at which a range of a Volume may end
	// (2^63-1).
	MaxDelegatedVolumeEpoch = runtimeapi.MaxDelegatedVolumeEpoch
)

// DelegatedRangeEnd is the last epoch of the range that is delegated after base. It is an
// error if that is above limit: the Machine is then not delegated.
func DelegatedRangeEnd(base, limit int64) (int64, error) {
	return runtimeapi.DelegatedRangeEnd(base, limit)
}

// Executes reports whether an instance of role r runs its Machine on a host:
// every role but Assignment.
func (r Role) Executes() bool { return r != RoleAssignment }

// BackendAttachmentID is a's attachment_id in every ERI call
// (runtimeapi.BackendAttachmentID).
func (a *VolumeAttachment) BackendAttachmentID() string {
	return runtimeapi.BackendAttachmentID(a.Labels, a.UID, (*runtimeapi.GrantAssignmentReference)(a.Spec.AssignmentRef), a.Spec.Epoch)
}

// BackendAttachmentID is a's attachment_id in every ERI call
// (runtimeapi.BackendAttachmentID).
func (a *NetworkAttachment) BackendAttachmentID() string {
	return runtimeapi.BackendAttachmentID(a.Labels, a.UID, (*runtimeapi.GrantAssignmentReference)(a.Spec.AssignmentRef), a.Spec.Epoch)
}
