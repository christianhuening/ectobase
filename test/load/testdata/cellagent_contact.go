// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellagent

import "github.com/prometheus/client_golang/prometheus"

// LoadContact counts the requests of every Contact that central answered. Central's own
// counters do not tell them from the cell agent's other reads of ComputeCells.
var LoadContact = prometheus.NewCounter(prometheus.CounterOpts{Name: "load_contact_requests_total"})

func countContact(err error) error {
	if err == nil {
		LoadContact.Inc()
	}
	return err
}
