// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

// An assignment's host is lost if the cell says so of the assignment, or does not list the
// generation bound as alive.
func TestOnLostHost(t *testing.T) {
	held := metav1.Condition{Type: runtimev1alpha1.ConditionLocalRecovery, Status: metav1.ConditionFalse, Reason: runtimev1alpha1.ReasonHostsLost}
	listed := func(generation string, lost bool) *computev1alpha1.ComputeCell {
		return &computev1alpha1.ComputeCell{Status: computev1alpha1.ComputeCellStatus{
			Hosts: []computev1alpha1.CellHost{{Name: "h", UID: "u", Generation: generation, Lost: lost}}}}
	}
	for name, tt := range map[string]struct {
		cell       *computev1alpha1.ComputeCell
		conditions []metav1.Condition
		unbound    bool
		want       bool
	}{
		"listed as alive":                   {cell: listed("g", false)},
		"listed as lost":                    {cell: listed("g", true), want: true},
		"listed under another generation":   {cell: listed("later", false), want: true},
		"not listed":                        {cell: &computev1alpha1.ComputeCell{}, want: true},
		"alive, and its recovery is held":   {cell: listed("g", false), conditions: []metav1.Condition{held}, want: true},
		"on no host":                        {cell: &computev1alpha1.ComputeCell{}, unbound: true},
		"its cell is gone":                  {},
		"its cell is gone, and it was held": {conditions: []metav1.Condition{held}, want: true},
	} {
		a := &runtimev1alpha1.MachineInstance{Spec: runtimev1alpha1.MachineInstanceSpec{Role: runtimev1alpha1.RoleAssignment}}
		a.Status.Conditions = tt.conditions
		if a.Status.Execution = (&runtimev1alpha1.InstanceExecution{}); !tt.unbound {
			a.Status.Execution.HostRef = &runtimev1alpha1.HostReference{Name: "h", UID: "u", Generation: "g"}
		}
		if got := onLostHost(a, tt.cell); got != tt.want {
			t.Errorf("%s: %t, want %t", name, got, tt.want)
		}
	}
}
