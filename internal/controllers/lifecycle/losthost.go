// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"context"
	"fmt"
	"slices"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

// onLostHost reports whether the host that runs the assignment a is lost, as far as central
// knows: its cell says so of a (HostLost), or it recovers the Machine itself and lists the
// host no more as one that is alive. cell is a's ComputeCell, nil if that is gone.
func onLostHost(a *runtimev1alpha1.MachineInstance, cell *computev1alpha1.ComputeCell) bool {
	return HostLost(a) || !listedAlive(a, cell)
}

// listedAlive reports whether cell lists the host that the assignment a runs on under the
// generation bound, and not as lost. That is so too if a runs on none, or cell is nil.
//
// The list is a report, and may be old. A host that is lost after its Fence was made is
// taken into account then (grow). A cell that is away reports nothing: it is declared
// Lost, and the operator's word for the cell stands for its hosts (exclusionHold).
func listedAlive(a *runtimev1alpha1.MachineInstance, cell *computev1alpha1.ComputeCell) bool {
	if a.Status.Execution == nil || a.Status.Execution.HostRef == nil || cell == nil {
		return true
	}
	ref := a.Status.Execution.HostRef
	return slices.ContainsFunc(cell.Status.Hosts, func(h computev1alpha1.CellHost) bool {
		return h.Name == ref.Name && h.UID == ref.UID && h.Generation == ref.Generation && !h.Lost
	})
}

// saysTooLittle reports whether the cache shows a loss that the open Fence f, which ends the
// delegation of the assignment a, does not tell its enforcers: of the host, or of the whole
// cell, once the operator confirmed the exclusion. Whoever fences then derives what f says
// again, past the cache, and has it grow.
func (r *Reconciler) saysTooLittle(ctx context.Context, a *runtimev1alpha1.MachineInstance, f *runtimev1alpha1.Fence) (bool, error) {
	if f.Spec.CellLost {
		return false, nil
	}
	cell, err := r.cellOf(ctx, a)
	if err != nil {
		return false, err
	}
	if cell == nil || !meta.IsStatusConditionTrue(cell.Status.Conditions, computev1alpha1.ConditionLost) {
		return onLostHost(a, cell) && mayRequire(f) && !f.Spec.HostExclusionRequired, nil
	}
	return computev1alpha1.ExclusionConfirmed(cell), nil
}

// mayRequire: the operator confirmed the exclusion for the Fence of a lost cell before
// that was made, so it never asks for it (its validation).
func mayRequire(f *runtimev1alpha1.Fence) bool {
	return f.Spec.Reason != runtimev1alpha1.FenceReasonCellLost
}

// grow has the open Fence f say what was lost after it was made: a provider waits for a
// lost host's exclusion only if the Fence requires it. cut is what the Fence would say of
// its hosts if it were made now. A Fence takes the requirement and the loss of the whole
// cell, and nothing else (its validation). It reports whether f changed.
func (r *Reconciler) grow(ctx context.Context, f *runtimev1alpha1.Fence, cut HostCut) (bool, error) {
	next := f.DeepCopy()
	next.Spec.CellLost = f.Spec.CellLost || cut.CellLost
	next.Spec.HostExclusionRequired = f.Spec.HostExclusionRequired || cut.Required && mayRequire(f)
	if apiequality.Semantic.DeepEqual(next.Spec, f.Spec) {
		return false, nil
	}
	if err := r.Update(ctx, next, client.FieldOwner(FieldManager)); err != nil && !stale(err) {
		return false, fmt.Errorf("telling the fence %s what was lost since: %w", f.Name, err)
	}
	return true, nil
}
