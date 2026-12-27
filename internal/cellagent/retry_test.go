// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellagent

import (
	"testing"

	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// However often central refused or was away, the cell agent tries again within a minute.
func TestAFailedCallIsRepeatedSoon(t *testing.T) {
	for name, options := range map[string]controller.Options{
		"every controller that writes to central": centralOptions(),
	} {
		if options.RateLimiter == nil {
			t.Errorf("%s: controller-runtime's own backoff, which reaches a quarter of an hour", name)
			continue
		}
		for i := range 40 {
			if wait := options.RateLimiter.When(reconcile.Request{}); wait > centralRetry {
				t.Errorf("%s: failure %d is followed by a wait of %v, want %v at most", name, i+1, wait, centralRetry)
				break
			}
		}
	}
}
