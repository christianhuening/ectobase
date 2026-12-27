// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The word for an epoch holds for that and the earlier ones, whether it still stands or
// somebody acknowledged it, and never for a later one.
func TestTellsMissingWrites(t *testing.T) {
	says := func(epoch int64) *Volume {
		return &Volume{Status: VolumeStatus{Conditions: []metav1.Condition{LastWritesMissing(epoch, "m", "h")}}}
	}
	acknowledged := func(v *Volume, epoch string) *Volume {
		v.Annotations = map[string]string{AnnotationMissingWritesAcknowledged: epoch}
		return v
	}
	for name, tc := range map[string]struct {
		v    *Volume
		want bool // of epoch 3
	}{
		"nothing":                       {v: &Volume{}},
		"of an earlier epoch":           {v: says(2)},
		"of this epoch":                 {v: says(3), want: true},
		"of a later epoch":              {v: says(12), want: true},
		"acknowledged":                  {v: acknowledged(&Volume{}, "3"), want: true},
		"an earlier epoch acknowledged": {v: acknowledged(&Volume{}, "2")},
		"no number":                     {v: acknowledged(&Volume{}, "yes")},
	} {
		if got := TellsMissingWrites(tc.v, 3); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
	if got := MissingWritesEpoch(&Volume{Status: VolumeStatus{Conditions: []metav1.Condition{LastWritesMissing(7, "m", "")}}}); got != 7 {
		t.Errorf("an unknown host: epoch %d, want 7", got)
	}
}
