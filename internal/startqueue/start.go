// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

// Package startqueue gives VMs waiting to start a turn before disk changes on running VMs.
package startqueue

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/binding"
)

func instances(opts controller.Options, cache client.Reader, eligible func(*runtimev1alpha1.MachineInstance) bool) controller.Options {
	return prefer(opts, func(k client.ObjectKey) bool {
		i := &runtimev1alpha1.MachineInstance{}
		return cache.Get(context.Background(), k, i) == nil && wantsToRun(i) && eligible(i)
	})
}

func wantsToRun(i *runtimev1alpha1.MachineInstance) bool {
	return i.DeletionTimestamp.IsZero() && i.Spec.Power == runtimev1alpha1.PowerOn &&
		i.Spec.Reservation == nil && i.Spec.Migration == nil
}

func pending(e *runtimev1alpha1.MachineInstance) bool {
	return e.Spec.Role == runtimev1alpha1.RoleExecution && !binding.Of(e, false).Leaving() &&
		(e.Status.State == "" || e.Status.State == runtimev1alpha1.InstanceStatePending)
}

// HostPlacements includes the pending execution before the host is chosen.
func HostPlacements(opts controller.Options, cache client.Reader) controller.Options {
	return instances(opts, cache, pending)
}

// Executions gives the computelet a turn for a bound, pending execution.
func Executions(opts controller.Options, cache client.Reader) controller.Options {
	return instances(opts, cache, func(e *runtimev1alpha1.MachineInstance) bool {
		return e.Spec.HostRef != nil && pending(e)
	})
}

// CellPlacements includes assignments still preparing. The grants need
// their cell before the delegation can become Active.
func CellPlacements(opts controller.Options, cache client.Reader) controller.Options {
	return instances(opts, cache, func(a *runtimev1alpha1.MachineInstance) bool {
		d := a.Status.Delegation
		return a.Spec.Role == runtimev1alpha1.RoleAssignment && a.Status.Execution == nil &&
			(d == nil || d.Phase == "" || d.Phase == runtimev1alpha1.DelegationPhasePreparing || d.Phase == runtimev1alpha1.DelegationPhaseActive)
	})
}

func active(a *runtimev1alpha1.MachineInstance) bool {
	return a.Spec.Role == runtimev1alpha1.RoleAssignment &&
		a.Status.Delegation != nil && a.Status.Delegation.Phase == runtimev1alpha1.DelegationPhaseActive
}

// Assignments gives the cell agent an early turn to deliver an active assignment.
func Assignments(opts controller.Options, cache client.Reader) controller.Options {
	return instances(opts, cache, func(a *runtimev1alpha1.MachineInstance) bool {
		return active(a) && a.Status.Execution == nil
	})
}

// FirstExecutions follows the first start in the cell. Recording an
// epoch precedes creation of the execution. Even once placed, it still
// needs the lifecycle controller to bind its boot disk to the host.
func FirstExecutions(opts controller.Options, cache client.Reader) controller.Options {
	return instances(opts, cache, func(a *runtimev1alpha1.MachineInstance) bool {
		if !active(a) {
			return false
		}
		e := a.Status.Execution
		if e == nil {
			return true
		}
		if e.Epoch != a.Spec.Epoch+1 || e.Release != nil || e.FenceReason != "" || e.Migration != nil || e.Handover != nil {
			return false
		}
		k := client.ObjectKey{Namespace: a.Namespace, Name: fmt.Sprintf("%s.e%d", a.Spec.MachineRef.Name, e.Epoch)}
		x := &runtimev1alpha1.MachineInstance{}
		if err := cache.Get(context.Background(), k, x); err != nil {
			return apierrors.IsNotFound(err) && e.HostRef == nil
		}
		ref := x.Spec.AssignmentRef
		return ref != nil && ref.Name == a.Name && ref.UID != "" && string(ref.UID) == a.Labels[runtimev1alpha1.LabelCentralUID] &&
			x.Spec.MachineRef == a.Spec.MachineRef && x.Spec.Epoch == e.Epoch && wantsToRun(x) && pending(x)
	})
}

// Machines gives starts priority in central's instance controller.
func Machines(opts controller.Options, cache client.Reader) controller.Options {
	return prefer(opts, func(k client.ObjectKey) bool {
		m := &computev1alpha1.Machine{}
		return cache.Get(context.Background(), k, m) == nil && m.DeletionTimestamp.IsZero() &&
			m.Spec.Power != computev1alpha1.PowerOff && m.Status.ExecutionEpoch == 0 &&
			(m.Status.State == "" || m.Status.State == computev1alpha1.MachineStatePending)
	})
}
