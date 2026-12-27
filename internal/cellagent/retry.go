// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellagent

import (
	"time"

	"sigs.k8s.io/controller-runtime/pkg/controller"

	"github.com/ectobase/ectobase/internal/backoff"
)

// centralRetry is the longest wait of the cell agent's controllers between two tries to write to
// central. It is longer than a provider's, as here every VM of the cell may have something to say
// after an outage. The rate limit of the client (clientrate.Controllers, 50 requests a second)
// bounds one cell alone: at 10 s, 500 such VMs would use all of it for as long as central is away
// or struggles, in every cell. At a minute they send 8.
const centralRetry = time.Minute

// centralOptions are those of the controllers that write to central.
func centralOptions() controller.Options {
	return controller.Options{RateLimiter: backoff.AtMost(centralRetry)}
}
