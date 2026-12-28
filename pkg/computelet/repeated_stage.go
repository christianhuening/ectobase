// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package computelet

import (
	"maps"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/types"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	corev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/core/v1alpha1"
	machinev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/machine/v1alpha1"
)

// A stageWindow starts with a full pass. Other passes before the next one
// may leave a running guest's unchanged disks alone. A partial repeat
// never moves the start of the window: all disks come due together, so
// the pass can reach CreateMachine again (authorizeStart).
type stageWindow struct {
	at       time.Time
	versions map[types.UID]stageVersion
}

// stageVersion names the live grant version under which Stage succeeded
// and the volume plugins observed then. It holds no credential or device.
type stageVersion struct {
	grant   string
	plugins uint64
}

func (s volumeStage) checked() stageVersion {
	return stageVersion{grant: s.version, plugins: s.via.revision}
}

// settledExecution excludes both ends of a live move. A promoted target
// keeps its receive attempt for life. Once promoted it can remember
// a Stage in ACTIVE mode, never one it made while receiving the guest.
func settledExecution(inst *runtimev1alpha1.MachineInstance) bool {
	if !isExecution(inst) || Migrating(inst) {
		return false
	}
	m := inst.Spec.Migration
	return m == nil || m.ReceiveAttemptID != "" && Promoted(inst) && m.TargetEndpoint == "" && m.AttemptID == "" && !m.Withdrawn
}

// previousStages takes the earlier pass out of the record. A failed
// Stage leaves no success to reuse on the retry. Only a running execution
// can skip a repeat, and never during migration or recovery.
func (r *instanceReconciler) previousStages(g *gate, ref *machinev1alpha1.MachineRef, disks *onTheWay) stageWindow {
	inst := g.inst
	now := r.clock()
	if r.recent == nil {
		r.recent = make(map[types.UID]stageWindow)
	}
	expired := func(at time.Time) bool {
		return now.Before(at) || now.Sub(at) >= r.restage
	}
	// A forced removal can take an instance out of the cache without a release.
	if expired(r.swept) {
		maps.DeleteFunc(r.recent, func(_ types.UID, w stageWindow) bool { return expired(w.at) })
		r.swept = now
	}
	previous, found := r.recent[inst.UID]
	delete(r.recent, inst.UID)
	fresh := stageWindow{at: now}
	if !found || expired(previous.at) || disks == nil || !settledExecution(inst) {
		return fresh
	}
	m := disks.machine // disksOnTheWay checked the execution, epoch and power.
	if m.GetState() != machinev1alpha1.MachineState_MACHINE_STATE_RUNNING ||
		m.GetMode() != corev1alpha1.GrantMode_GRANT_MODE_ACTIVE || m.GetRef().GetId() != ref.GetId() ||
		MigrationHolds(inst, m) || r.journal.needsRetry(vmCalls{machine: machineCallKey(ref), attachments: g.attachments}) {
		return fresh
	}
	return previous
}

// keeps requires a current authorization and the exact attachment on
// the machine. A disk known only by name still needs the repeat.
func (w stageWindow) keeps(s volumeStage, disks *onTheWay) bool {
	if disks == nil || !s.held || s.version == "" || s.version != s.grant.ResourceVersion || w.versions[s.grant.UID] != s.checked() {
		return false
	}
	return slices.ContainsFunc(disks.machine.GetVolumes(), func(v *machinev1alpha1.Volume) bool {
		return v.GetName() == s.name && v.GetAttachmentId() != "" && v.GetAttachmentId() == s.req.GetAttachmentId()
	})
}
