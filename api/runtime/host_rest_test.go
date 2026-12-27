// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"context"
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The finalizer comes and goes with the order to delete this very Host by force, until it is
// being deleted.
func TestAForcedHostIsHeld(t *testing.T) {
	now := metav1.Now()
	for _, tt := range []struct {
		order string
		has   []string
		going *metav1.Time
		want  []string
	}{
		{order: "u", has: []string{"other"}, want: []string{"other", FinalizerHost}},
		{order: "u", has: []string{FinalizerHost}, want: []string{FinalizerHost}},
		{order: "another"},
		{has: []string{FinalizerHost, "other"}, want: []string{"other"}},
		{has: []string{FinalizerHost}, going: &now, want: []string{FinalizerHost}},
		{order: "u", going: &now},
	} {
		h := &Host{ObjectMeta: metav1.ObjectMeta{UID: "u", Annotations: map[string]string{AnnotationForceDelete: tt.order}, Finalizers: slices.Clone(tt.has), DeletionTimestamp: tt.going}}
		h.PrepareForUpdate(context.Background(), h.DeepCopy())
		if !slices.Equal(h.Finalizers, tt.want) {
			t.Errorf("%+v: got %v", tt, h.Finalizers)
		}
	}
}
