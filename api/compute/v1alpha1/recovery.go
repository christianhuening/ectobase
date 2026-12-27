// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import "github.com/ectobase/ectobase/api/compute"

const (
	// ConditionRecovery reports, on a Machine, how central ends its current epoch and gets
	// it to the next: after the loss of a cell, on an operator's order, or because the
	// Machine is deleted. What the cell recovers by itself, after the loss of a host for
	// example, shows as LocalRecovery on the assignment.
	ConditionRecovery = "Recovery"
	// ReasonFencing: the epoch is being cut off by a Fence, and not every enforcer has
	// reported yet.
	ReasonFencing = "Fencing"
	// ReasonFenceFailed: an enforcer of the Fence reported Failed. It tries again, and the
	// Machine waits for it.
	ReasonFenceFailed = "FenceFailed"
	// ReasonAwaitingOperator: nothing goes on by itself. The Machine needs the annotation
	// compute.ectobase.dev/recover, or what the message names.
	ReasonAwaitingOperator = "AwaitingOperator"
	// ReasonHostsLost: the Machine's host is lost, and with it more than half of the
	// cell's hosts. That looks more like a fault of the network, so the cell recovers
	// nothing. It goes on by itself when hosts come back. The message says what an
	// operator can do.
	ReasonHostsLost = "HostsLost"
	// ReasonReleasing: the epoch has ended for good, and the Machine waits until its hosts
	// have let go of its volumes and interfaces. A Machine that is being deleted shows
	// this too.
	ReasonReleasing = "Releasing"
	// ReasonAdvancing: the epoch was fenced or released, and the Machine has moved on to
	// the next one.
	ReasonAdvancing = "Advancing"
	// ReasonBackingOff: the epoch has ended, but the Machine was recovered a moment ago
	// already. It waits before it moves to the next epoch, and longer each time that its
	// epochs keep getting lost.
	ReasonBackingOff = "BackingOff"
	// ReasonRecovered (True): the Machine runs at the epoch it moved to.
	ReasonRecovered = "Recovered"

	// ReasonAwaitingExclusion: the Machine's cell is Lost. Nothing is fenced or recovered
	// until an operator confirms that nothing runs in the cell any more, with the
	// annotation compute.ectobase.dev/exclusion-confirmed on the ComputeCell.
	ReasonAwaitingExclusion = "AwaitingExclusion"

	// ConditionLost, on a ComputeCell, is True once central declared the cell lost,
	// because its heartbeat Lease stayed expired for longer than the grace period. The
	// message begins with the ID of the loss ("loss <ID>: ...").
	//
	// It does not go by itself, also if the cell comes back. An operator readmits the cell
	// with the annotation compute.ectobase.dev/readmit.
	ConditionLost = "Lost"
	// ReasonLeaseExpired is not used: a ComputeCell is Lost with the reason HeartbeatLost,
	// and a Host has a constant of its own.
	ReasonLeaseExpired = "LeaseExpired"

	// AnnotationCellLost, on a cell's heartbeat Lease, marks the cell as lost. Its value
	// is the ID of the loss, a UUID. Central writes it only if the Lease was not renewed
	// in between.
	AnnotationCellLost = "compute.ectobase.dev/lost"
	// AnnotationCellLostAt, on a cell's heartbeat Lease, is when central declared the cell
	// lost (RFC 3339).
	AnnotationCellLostAt = "compute.ectobase.dev/lost-at"
	// AnnotationExclusionConfirmed, on a ComputeCell, is an operator's word that nothing
	// runs in the lost cell any more. Its value is the ID of the loss that it is about,
	// from the message of Lost.
	//
	// Central recovers no Machine of the cell before it names the present loss. To set,
	// change or remove it takes the RBAC verb confirm-exclusion on the ComputeCell.
	AnnotationExclusionConfirmed = "compute.ectobase.dev/exclusion-confirmed"
	// AnnotationReadmit, on a ComputeCell, takes a cell back after a loss. Its value is
	// the ID of that loss. An ID of an earlier loss does nothing.
	//
	// Central then clears Lost, once no Machine on the cell has a Fence in progress. It
	// takes the same RBAC verb as the annotation compute.ectobase.dev/exclusion-confirmed.
	AnnotationReadmit = "compute.ectobase.dev/readmit"

	// AnnotationRecover, on a Machine, is an operator's order to end the epoch that its
	// value names, and to start the Machine at the next one. The value is the Machine's
	// status.epoch, without leading zeros. It does nothing once status.epoch is past it.
	//
	// To set or change it takes the RBAC verb recover on the Machine.
	AnnotationRecover = compute.AnnotationRecover
	// AnnotationReschedule, on a Machine, asks for a new place for it. The value is any
	// text of at most 253 characters. Each value asks once (status.reschedule), and
	// another one asks again.
	//
	// From a host that works the Machine migrates, live if it can. That host is never cut
	// off.
	//
	// If the host is lost and the cell holds every recovery back (HostsLost), it is the
	// operator's order to go on: the host is cut off, and every Machine on it is
	// recovered.
	//
	// To set or change it takes the RBAC verb recover on the Machine.
	AnnotationReschedule = compute.AnnotationReschedule
)
