// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/ectobase/ectobase/internal/controllers/instance"
)

// A Machine that is made again under its old name while a pass cleans up after the one before
// keeps its assignment and its Fence: the pass read of the Machine before that it is gone, or
// is the earlier one.
func TestTheNextMachineOfTheNameIsNoStray(t *testing.T) {
	for name, before := range map[string]func(w atRest) []client.Object{
		"the Machine was gone": func(w atRest) []client.Object { return []client.Object{w.a, w.cell, w.fence()} },
		"it was the earlier one": func(w atRest) []client.Object {
			earlier := w.m.DeepCopy()
			earlier.UID, earlier.Status.Epoch = "m0", 0
			return []client.Object{earlier, w.a, w.cell, w.fence()}
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newAtRest()
			server := theApiserver(w.objects(w.fence())...)
			if _, err := passOn(t, server, before(w)...); err != nil {
				t.Fatal(err)
			}
			a := w.a.DeepCopy()
			if err := server.Get(t.Context(), client.ObjectKeyFromObject(a), a); err != nil {
				t.Fatal(err)
			}
			if !a.DeletionTimestamp.IsZero() || instance.DelegationEnding(a) {
				t.Errorf("the pass ends the assignment of the Machine that is there: deleted %v, delegation %+v", a.DeletionTimestamp, a.Status.Delegation)
			}
			f := w.fence()
			if err := server.Get(t.Context(), client.ObjectKeyFromObject(f), f); apierrors.IsNotFound(err) || !f.DeletionTimestamp.IsZero() {
				t.Errorf("the pass ends the Fence of the Machine that is there: %v", err)
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// What is left of a Machine that is gone is ended.
func TestTheAssignmentOfAMachineThatIsGoneIsEnded(t *testing.T) {
	w := newAtRest()
	server := theApiserver(w.a, w.cell)
	if _, err := passOn(t, server, w.a, w.cell); err != nil {
		t.Fatal(err)
	}
	a := w.a.DeepCopy()
	if err := server.Get(t.Context(), client.ObjectKeyFromObject(a), a); client.IgnoreNotFound(err) != nil {
		t.Fatal(err)
	} else if err == nil && (a.DeletionTimestamp.IsZero() || !instance.DelegationEnding(a)) {
		t.Errorf("the assignment stays: deleted %v, delegation %+v", a.DeletionTimestamp, a.Status.Delegation)
	}
}
