// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"k8s.io/apimachinery/pkg/util/validation/field"

	"github.com/ectobase/ectobase/api/compute"
)

const (
	// ConditionMigration reports, on a Machine, the last migration that central led: a
	// move to another cell, or one that was asked for. A move that the cell makes by
	// itself shows on the assignment.
	ConditionMigration = "Migration"
	// ReasonPreparing: a place at the target is looked for. For a live move its grants are
	// made ready too.
	ReasonPreparing = "Preparing"
	// ReasonMigrating: the source sends the guest to the target.
	ReasonMigrating = "Migrating"
	// ReasonSwitchingOver: the Machine moves on to its next epoch.
	ReasonSwitchingOver = "SwitchingOver"
	// ReasonRollingBack: the attempt is given up, and what it reserved is let go.
	ReasonRollingBack = "RollingBack"
	// ReasonStopping: an offline move stops the guest, and then waits until its host has
	// let go of it.
	ReasonStopping = "Stopping"
	// ReasonSucceeded (True): the Machine runs at the epoch that it migrated to.
	ReasonSucceeded = "Succeeded"
	// ReasonRolledBack: the attempt ended without moving the Machine, or a live one ended
	// without the guest's memory. The message says why.
	ReasonRolledBack = "RolledBack"
	// ReasonBlocked: the Machine is asked to migrate but cannot. The message names what
	// refuses it.
	ReasonBlocked = "Blocked"
	// ReasonQueued: the Machine waits, and goes on by itself. Either other Machines of its
	// cell leave a draining host first, or a live move waits until the cell is Connected
	// and Trusted.
	ReasonQueued = "Queued"

	// AnnotationMigrate, on a Machine, asks for a migration away from the epoch that its
	// value names. That is the Machine's status.epoch, without leading zeros.
	//
	// It does nothing once status.epoch is past that epoch. To remove it before the
	// switchover cancels the migration. The API server rejects a malformed value.
	AnnotationMigrate = compute.AnnotationMigrate
	// AnnotationMigrateMode, on a Machine, says how it migrates: Live, Offline or Auto
	// (the default). The API server rejects any other value.
	AnnotationMigrateMode = compute.AnnotationMigrateMode
)

// MigrationActive reports whether st is an attempt in progress: its phase is
// set.
func MigrationActive(st *MachineMigrationStatus) bool {
	return st != nil && st.Phase != ""
}

// InvalidAnnotations returns what the apiserver's validation finds wrong
// with the lifecycle annotations among annotations (migrate, migrate-mode,
// reschedule and recover), or nil. The apiserver rejects a
// Machine carrying them; a controller that meets one anyway treats it as a
// refusal, never as no request.
func InvalidAnnotations(annotations map[string]string) error {
	return compute.ValidateMachineAnnotations(annotations, field.NewPath("metadata", "annotations")).ToAggregate()
}
