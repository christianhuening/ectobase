// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

// Package backoff bounds how long a controller waits before it repeats a failed pass.
package backoff

import (
	"time"

	"k8s.io/client-go/util/workqueue"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// AtMost is the rate limiter of a controller that calls something outside its own API server: a
// failed pass is repeated after 5 ms, then after twice as long each time, and at the latest
// after most. Controller-runtime's own doubles up to a quarter of an hour, and an
// item gets there after 19 failures: soon, if events add tries of their own during the outage.
// Nothing else may bring it back: the process keeps its Lease and does not restart, and a watch
// that was refused goes on where it was, without an event.
func AtMost(most time.Duration) workqueue.TypedRateLimiter[reconcile.Request] {
	return workqueue.NewTypedItemExponentialFailureRateLimiter[reconcile.Request](5*time.Millisecond, most)
}
