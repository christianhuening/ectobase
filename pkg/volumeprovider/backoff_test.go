// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package volumeprovider

import (
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// However often a call failed, it is made again after the resync interval at the latest, in
// central as in a cell.
func TestAFailedCallIsRepeatedSoon(t *testing.T) {
	for name, options := range map[string]controller.Options{
		"a Volume":          (&volumeReconciler{resync: DefaultResyncInterval}).options(),
		"a grant":           (&grantReconciler{resync: DefaultResyncInterval}).options(),
		"a grant in a cell": (&grantReconciler{resync: DefaultResyncInterval, inCell: true}).options(),
		"a Fence":           (&fenceReconciler{resync: DefaultResyncInterval}).options(),
		"a Fence in a cell": (&fenceReconciler{resync: DefaultResyncInterval, inCell: true}).options(),
	} {
		if options.RateLimiter == nil {
			t.Errorf("%s: controller-runtime's own backoff, which reaches a quarter of an hour", name)
			continue
		}
		for i := range 40 {
			if wait := options.RateLimiter.When(reconcile.Request{}); wait > DefaultResyncInterval {
				t.Errorf("%s: failure %d is followed by a wait of %v, want %v at most", name, i+1, wait, DefaultResyncInterval)
				break
			}
		}
	}
}
