// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellagent_test

import (
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/cellagent"
)

// The volumes that may lack their last writes are in central before the copy of a deleted
// assignment, which alone says so, is let go; and not while its record may still name more.
func TestCentralKnowsOfMissingWritesBeforeTheCopyGoes(t *testing.T) {
	missing := []runtimev1alpha1.MissingWrites{{VolumeUID: "v1", Epoch: 8, Host: "h"}}
	now := metav1.Now()
	for name, tt := range map[string]struct {
		change   func(copied *runtimev1alpha1.MachineInstance)
		gone     bool // in central
		reported bool
	}{
		"nothing is on record any more": {change: func(*runtimev1alpha1.MachineInstance) {}, reported: true},
		"central has it no more":        {change: func(*runtimev1alpha1.MachineInstance) {}, gone: true, reported: true},
		"a volume is on record": {change: func(a *runtimev1alpha1.MachineInstance) {
			a.Status.Execution.Subjects = &runtimev1alpha1.DelegatedSubjects{Volumes: []runtimev1alpha1.FenceVolume{{VolumeUID: "v1", Pool: "ssd", UpToEpoch: 8}}}
		}},
		"nothing is missing": {change: func(a *runtimev1alpha1.MachineInstance) { a.Status.Execution.MissingWrites = nil }},
	} {
		t.Run(name, func(t *testing.T) {
			original := assignmentCopy(func(a *runtimev1alpha1.MachineInstance) {
				a.UID, a.Labels = "c-asg", map[string]string{runtimev1alpha1.LabelCell: "cell-a"}
				a.Spec.CellRef = &runtimev1alpha1.CellObjectReference{Name: "cell-a", UID: "u-cell"}
				a.DeletionTimestamp, a.Finalizers, a.Status.Execution = &now, []string{runtimev1alpha1.FinalizerDelegation}, nil
			})
			copied := assignmentCopy(func(a *runtimev1alpha1.MachineInstance) {
				a.DeletionTimestamp, a.Finalizers = &now, []string{runtimev1alpha1.FinalizerDelegation}
				a.Status.Execution = &runtimev1alpha1.InstanceExecution{Epoch: 6, MissingWrites: missing}
				tt.change(a)
			})
			central, cell := fakeCell(original), fakeCell(copied)
			if tt.gone {
				central = fakeCell()
			}
			r := &cellagent.Reconciler{Central: cellagent.Indexed(central), CentralReader: central, Pool: cellagent.Indexed(cell), PoolReader: cell, CellName: "cell-a"}
			if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(original)}); err != nil {
				t.Fatal(err)
			}
			if err := cell.Get(t.Context(), client.ObjectKeyFromObject(copied), copied); err != nil {
				t.Fatal(err)
			}
			if got := copied.Annotations[runtimev1alpha1.AnnotationMissingWritesReported] != ""; got != tt.reported {
				t.Errorf("reported: %t, want %t", got, tt.reported)
			}
			if tt.gone {
				return
			}
			if err := central.Get(t.Context(), client.ObjectKeyFromObject(original), original); err != nil {
				t.Fatal(err)
			}
			if got := original.Status.Execution.MissingWrites; !slices.Equal(got, copied.Status.Execution.MissingWrites) {
				t.Errorf("central has %+v, want what the copy says: %+v", got, copied.Status.Execution.MissingWrites)
			}
		})
	}
}
