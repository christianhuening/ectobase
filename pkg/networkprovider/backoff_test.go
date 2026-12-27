// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package networkprovider

import (
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// However often its backend did not answer, a Fence is tried again after the resync interval
// at the latest, in central as in a cell.
func TestAFenceIsTriedAgainWithinTheResync(t *testing.T) {
	for _, inCell := range []bool{false, true} {
		limiter := (&fenceReconciler{inCell: inCell, resync: DefaultResyncInterval}).options().RateLimiter
		if limiter == nil {
			t.Fatalf("in a cell: %t: controller-runtime's own backoff, which reaches a quarter of an hour", inCell)
		}
		for i := range 40 {
			if wait := limiter.When(reconcile.Request{}); wait > DefaultResyncInterval {
				t.Fatalf("in a cell: %t: failure %d is followed by a wait of %v, want %v at most", inCell, i+1, wait, DefaultResyncInterval)
			}
		}
	}
}
