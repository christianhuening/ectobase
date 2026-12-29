// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package celllifecycle

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

// After two failed transfers, even a class that lists only Live moves
// offline. Keep the host's explanation while the cell looks for room.
func TestOfflineReservationHasTheAnswerOfItsHost(t *testing.T) {
	const answer = "the VM was started with another CPU than the target has"
	r, _ := inCell(other(false))
	r.note(readStateOf(t, r), func(l *lives) { l.failed = 1 })
	x := &runtimev1alpha1.MachineInstance{}
	if err := r.Get(t.Context(), client.ObjectKey{Namespace: "ns", Name: "web.e6"}, x); err != nil {
		t.Fatal(err)
	}
	meta.SetStatusCondition(&x.Status.Conditions, metav1.Condition{Type: runtimev1alpha1.ConditionMigrationRequested, Status: metav1.ConditionTrue, Reason: runtimev1alpha1.ReasonDrain})
	m := x.Status.Migration
	m.Phase, m.Durable, m.TransferStarted, m.Message = runtimev1alpha1.InstanceMigrationFailed, true, false, answer
	if err := r.Status().Update(t.Context(), x); err != nil {
		t.Fatal(err)
	}
	pass(t, r)
	l := r.note(readStateOf(t, r), nil)
	if l.failed != 2 || !strings.Contains(l.answer, answer) {
		t.Fatalf("after the second refusal: %+v, want the answer of the host", l)
	}

	r = withEth0(t, true, func(x *runtimev1alpha1.MachineInstance, _ *runtimev1alpha1.NetworkAttachment) {
		x.Spec.Class.Migration = &runtimev1alpha1.InstanceClassMigration{Modes: []runtimev1alpha1.MigrationMode{runtimev1alpha1.MigrationModeLive}}
	})
	s := readStateOf(t, r)
	r.note(s, func(to *lives) { to.failed, to.answer = l.failed, l.answer })
	pass(t, r)
	next := readStateOf(t, r).target()
	if why := offlineReservation(t, next).OfflineReason; !strings.Contains(why, answer) {
		t.Errorf("offline reason %q, want the answer of the host", why)
	}
}
