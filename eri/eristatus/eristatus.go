// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

// Package eristatus builds and inspects ERI errors: gRPC statuses carrying a
// google.rpc.ErrorInfo in the ERI domain. Callers branch on Reason, never on
// message text.
package eristatus

import (
	"fmt"
	"strconv"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Domain is the ErrorInfo domain of ERI errors.
const Domain = "eri.ectobase.dev"

// ERI error reasons.
const (
	// ReasonStaleEpoch: the subject has an active holder at a higher epoch.
	ReasonStaleEpoch = "STALE_EPOCH"
	// ReasonFenced: the subject is fenced up to the epoch of the request, or
	// further.
	ReasonFenced = "FENCED"
	// ReasonConflict: the request contradicts what is on record. Another holder
	// has the epoch, the same holder has something else in the request, or it was
	// released before.
	ReasonConflict = "CONFLICT"
	// ReasonModeConflict: the grant mode is not possible now. A migration target
	// has nothing to follow, or was released at this epoch before; or Promote
	// finds no target at its epoch.
	ReasonModeConflict = "MODE_CONFLICT"
	// ReasonInUse: something still holds the object: DeleteVolume of a published
	// volume; or a cell's Publish, AuthorizeHost or Commit while a holder at a
	// lower epoch is neither released nor fenced (core.Delegation).
	ReasonInUse = "IN_USE"
	// ReasonUnsupported: the server can do nothing that the request accepts:
	// NetworkPlugin.Attach without a kind of device that it can make, or
	// CreateVolume from a kind of source that the VolumeRuntime cannot import.
	ReasonUnsupported = "UNSUPPORTED"
	// ReasonSourceTooLarge: a volume's source is larger than the volume,
	// with code InvalidArgument from CreateVolume, or as the reason of a
	// FAILED volume when the import found it out.
	ReasonSourceTooLarge = "SOURCE_TOO_LARGE"
	// ReasonSourceInvalid: a volume's source is not an acceptable disk
	// artifact: malformed, unsafe (e.g. it references files outside
	// itself), or inconsistent with its annotations. It is the reason of a
	// FAILED volume, as the backend finds it out by reading the pulled
	// source; a source the backend cannot read at all is a pull failure,
	// not SOURCE_INVALID.
	ReasonSourceInvalid = "SOURCE_INVALID"
	// ReasonInsufficientCapacity: the host cannot fit the machine, or the
	// device, now: a full scratch filesystem, memory it cannot reserve. Its
	// code is ResourceExhausted, and nothing was created, staged or attached.
	// Answered by CreateMachine, or by Stage for a machine the host does not
	// have, the manager places the machine on another host; by AttachInterface
	// or AttachVolume, it reports it and retries.
	ReasonInsufficientCapacity = "INSUFFICIENT_CAPACITY"
	// ReasonCancelled: MachineRuntime.Migrate of an attempt that
	// CancelMigration cancelled (its tombstone). Its code is
	// FailedPrecondition; the attempt never transfers the machine.
	ReasonCancelled = "CANCELLED"
	// ReasonExecutionStateLost: MachineRuntime.Promote of a machine whose
	// execution state is definitively gone (its VMM ended or holds no VM).
	// Its code is FailedPrecondition; the promotion never succeeds.
	ReasonExecutionStateLost = "EXECUTION_STATE_LOST"
	// ReasonPromotionRequired: MachineRuntime.UpdatePower, either value, of a
	// received migration target (receive state RECEIVED_PAUSED or PROMOTING).
	// Its code is FailedPrecondition; only Promote (resume) or DeleteMachine
	// (discard) leaves the received state.
	ReasonPromotionRequired = "PROMOTION_REQUIRED"
	// ReasonConsoleTakenOver: MachineRuntime.Console: another session of the
	// machine's console opened, and this one ended for it. Its code is
	// FailedPrecondition. The caller does not open it again by itself, as that
	// would end the other one.
	ReasonConsoleTakenOver = "CONSOLE_TAKEN_OVER"
	// ReasonHostNotAuthorized: the attachment is bound to another host, or to
	// none (core.HostIncarnation). Its code is FailedPrecondition, and the
	// request is not repeated.
	ReasonHostNotAuthorized = "HOST_NOT_AUTHORIZED"
	// ReasonStaleHostIncarnation: the attachment is bound to a host of this name
	// with another UID, or with another generation; or the generation belongs to
	// an earlier boot of the host (core.HostIncarnation). Its code is
	// FailedPrecondition, and the request is not repeated.
	ReasonStaleHostIncarnation = "STALE_HOST_INCARNATION"
	// ReasonProviderNotReady: the provider is not ready for the host
	// (core.HostIncarnation). Its code is FailedPrecondition, and the request is
	// not repeated.
	ReasonProviderNotReady = "PROVIDER_NOT_READY"
	// ReasonIntegrityIncident: an open integrity incident covers the volume, the
	// host or the whole provider (core.HostIncarnation). Its code is
	// FailedPrecondition, and the request is not repeated.
	ReasonIntegrityIncident = "INTEGRITY_INCIDENT"
	// ReasonHostAddressesRequired: VolumeRuntime.Fence of a host that may still
	// write (host_exclusion_required), and the backend cannot cut it off without
	// an address of it. Its code is FailedPrecondition. The holders are fenced;
	// only the confirmation that the host is off is missing.
	ReasonHostAddressesRequired = "HOST_ADDRESSES_REQUIRED"
	// ReasonStaleBindingRevision: VolumeRuntime.AuthorizeHost or Promote with an
	// older binding of the attachment than the one on record. Its code is
	// FailedPrecondition. The authorization on record stays, and the request is
	// never repeated.
	ReasonStaleBindingRevision = "STALE_BINDING_REVISION"
	// ReasonBindingRevisionConflict: VolumeRuntime.AuthorizeHost with a revision
	// that is on record for another host or another intent. A correct caller never
	// sends that. Its code is FailedPrecondition. The authorization on record
	// stays, and the request is never repeated.
	ReasonBindingRevisionConflict = "BINDING_REVISION_CONFLICT"
	// ReasonPreviousBindingNotRevoked: VolumeRuntime.AuthorizeHost with a newer
	// revision, while the credential of the binding before is not revoked yet, or
	// its sessions are not cut off. Its code is FailedPrecondition. The
	// newer binding is on record already, and the caller tries again.
	ReasonPreviousBindingNotRevoked = "PREVIOUS_BINDING_NOT_REVOKED"
	// ReasonReleaseRequired: a holder of the volume is neither released by its
	// host nor fenced. It refuses Unpublish of that holder without a valid
	// statement, and Promote, AuthorizeHost and the end of a delegation while it
	// is there. Its code is FailedPrecondition, and nothing changed. The call is
	// repeated with the statement, or after a Fence.
	ReasonReleaseRequired = "RELEASE_REQUIRED"
	// ReasonReleaseUnsure: the host let go of the volume and does not know
	// whether every write arrived. No better statement follows: only a Fence ends
	// the holder. A backend may keep that doubt on record and refuse
	// AuthorizeHost and Promote of the next holder with it. Its code is
	// FailedPrecondition, and nothing changed.
	ReasonReleaseUnsure = "RELEASE_UNSURE"
	// ReasonDelegationEnded: the delegation of the call is over (core.Delegation):
	// it was revoked, or its grant was released. It never becomes active again, so
	// the call is never repeated. Its code is FailedPrecondition, and nothing
	// changed.
	ReasonDelegationEnded = "DELEGATION_ENDED"
	// ReasonNotDelegated: a cell's call on a subject without a delegation
	// (core.Delegation), which is repeated only once Delegate was answered; or a
	// call that needs a delegation and names none. Its code is
	// FailedPrecondition, and nothing changed.
	ReasonNotDelegated = "NOT_DELEGATED"
	// ReasonDelegatedToAnother: the subject has an active delegation, and the call
	// is not made under it (core.Delegation): it names that of another cell or
	// assignment, or none. The answer does not say whose the active one is. Its
	// code is FailedPrecondition, and nothing changed.
	ReasonDelegatedToAnother = "DELEGATED_TO_ANOTHER"
	// ReasonDelegatedRangeNotCovered: central's Fence ends inside the active
	// delegation, at its base_epoch or above but before its end
	// (core.Delegation). Its code is FailedPrecondition, and nothing was fenced.
	// The error's metadata has the epoch that a Fence must reach, as up_to_epoch.
	// A Fence that ends below base_epoch is answered as without a delegation.
	ReasonDelegatedRangeNotCovered = "DELEGATED_RANGE_NOT_COVERED"
	// ReasonDelegatedRangeExceeded: a cell's call above the epochs that its
	// delegation has for it (core.Delegation). The range is used up, and only a
	// new delegation has more. Its code is FailedPrecondition, and nothing
	// changed. The error's metadata has the last epoch of the range, as
	// up_to_epoch.
	ReasonDelegatedRangeExceeded = "DELEGATED_RANGE_EXCEEDED"
	// ReasonDelegationTakenOver: central takes back a delegation that it had only
	// prepared (only_prepared), but that is the active one by now: its cell has
	// the Machine (core.Delegation). Central goes on from there, and never repeats
	// the call so. Its code is FailedPrecondition, and nothing changed.
	ReasonDelegationTakenOver = "DELEGATION_TAKEN_OVER"
)

// metadataUpToEpoch is the ErrorInfo metadata key of DelegatedUpToEpoch.
const metadataUpToEpoch = "up_to_epoch"

// New returns a gRPC error with code and an ERI ErrorInfo carrying reason.
func New(code codes.Code, reason, format string, args ...any) error {
	return newWith(code, reason, nil, format, args...)
}

func newWith(code codes.Code, reason string, metadata map[string]string, format string, args ...any) error {
	st := status.New(code, fmt.Sprintf(format, args...))
	if withInfo, err := st.WithDetails(&errdetails.ErrorInfo{Domain: Domain, Reason: reason, Metadata: metadata}); err == nil {
		st = withInfo
	}
	return st.Err()
}

// StaleEpoch rejects a request whose epoch is below the subject's active epoch.
func StaleEpoch(format string, args ...any) error {
	return New(codes.FailedPrecondition, ReasonStaleEpoch, format, args...)
}

// Fenced rejects a request whose epoch is at or below the subject's fence.
func Fenced(format string, args ...any) error {
	return New(codes.FailedPrecondition, ReasonFenced, format, args...)
}

// Conflict rejects a request that contradicts an existing holder.
func Conflict(format string, args ...any) error {
	return New(codes.AlreadyExists, ReasonConflict, format, args...)
}

// ModeConflict rejects a request whose grant mode is not allowed in the subject's state.
func ModeConflict(format string, args ...any) error {
	return New(codes.FailedPrecondition, ReasonModeConflict, format, args...)
}

// InUse rejects a request because the object still has holders.
func InUse(format string, args ...any) error {
	return New(codes.FailedPrecondition, ReasonInUse, format, args...)
}

// Unsupported rejects a request none of whose acceptable options the server supports.
func Unsupported(format string, args ...any) error {
	return New(codes.FailedPrecondition, ReasonUnsupported, format, args...)
}

// SourceTooLarge rejects a CreateVolume whose source does not fit the volume.
func SourceTooLarge(format string, args ...any) error {
	return New(codes.InvalidArgument, ReasonSourceTooLarge, format, args...)
}

// InsufficientCapacity rejects a request the host cannot fit now.
func InsufficientCapacity(format string, args ...any) error {
	return New(codes.ResourceExhausted, ReasonInsufficientCapacity, format, args...)
}

// Cancelled refuses a Migrate of an attempt that was cancelled.
func Cancelled(format string, args ...any) error {
	return New(codes.FailedPrecondition, ReasonCancelled, format, args...)
}

// ExecutionStateLost refuses a Promote of a machine whose execution state
// is gone.
func ExecutionStateLost(format string, args ...any) error {
	return New(codes.FailedPrecondition, ReasonExecutionStateLost, format, args...)
}

// PromotionRequired refuses an UpdatePower of a received migration target.
func PromotionRequired(format string, args ...any) error {
	return New(codes.FailedPrecondition, ReasonPromotionRequired, format, args...)
}

// ConsoleTakenOver ends a console session for a newer one of the machine.
func ConsoleTakenOver(format string, args ...any) error {
	return New(codes.FailedPrecondition, ReasonConsoleTakenOver, format, args...)
}

// ReleaseRequired refuses a call while a holder is neither released nor
// fenced.
func ReleaseRequired(format string, args ...any) error {
	return New(codes.FailedPrecondition, ReasonReleaseRequired, format, args...)
}

// ReleaseUnsure refuses a release whose statement is UNSURE.
func ReleaseUnsure(format string, args ...any) error {
	return New(codes.FailedPrecondition, ReasonReleaseUnsure, format, args...)
}

// DelegationEnded refuses a call under a delegation that is over.
func DelegationEnded(format string, args ...any) error {
	return New(codes.FailedPrecondition, ReasonDelegationEnded, format, args...)
}

// NotDelegated refuses a call that needs a delegation on a subject without one.
func NotDelegated(format string, args ...any) error {
	return New(codes.FailedPrecondition, ReasonNotDelegated, format, args...)
}

// DelegatedToAnother refuses a call not made under the subject's active
// delegation. A cell may read the message: it names no cell or assignment.
func DelegatedToAnother(format string, args ...any) error {
	return New(codes.FailedPrecondition, ReasonDelegatedToAnother, format, args...)
}

// DelegatedRangeNotCovered refuses central's Fence that ends within the
// active delegation, short of its last epoch, upTo.
func DelegatedRangeNotCovered(upTo int64, format string, args ...any) error {
	return newWith(codes.FailedPrecondition, ReasonDelegatedRangeNotCovered, upToEpoch(upTo), format, args...)
}

// DelegatedRangeExceeded refuses a cell's call above its delegation's
// epochs, whose last is upTo.
func DelegatedRangeExceeded(upTo int64, format string, args ...any) error {
	return newWith(codes.FailedPrecondition, ReasonDelegatedRangeExceeded, upToEpoch(upTo), format, args...)
}

// DelegationTakenOver refuses to take back a prepared delegation that became the
// active one.
func DelegationTakenOver(format string, args ...any) error {
	return New(codes.FailedPrecondition, ReasonDelegationTakenOver, format, args...)
}

func upToEpoch(n int64) map[string]string {
	return map[string]string{metadataUpToEpoch: strconv.FormatInt(n, 10)}
}

// Reason returns the ERI reason err carries, or "" if it carries none.
func Reason(err error) string {
	return info(err).GetReason()
}

// DelegatedUpToEpoch returns the last epoch of the delegation a
// DELEGATED_RANGE_NOT_COVERED or DELEGATED_RANGE_EXCEEDED names, and false if
// err names none.
func DelegatedUpToEpoch(err error) (int64, bool) {
	n, perr := strconv.ParseInt(info(err).GetMetadata()[metadataUpToEpoch], 10, 64)
	return n, perr == nil
}

// info returns the ERI ErrorInfo err carries, nil if it carries none.
func info(err error) *errdetails.ErrorInfo {
	st, ok := status.FromError(err)
	if !ok {
		return nil
	}
	for _, d := range st.Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok && info.Domain == Domain {
			return info
		}
	}
	return nil
}
