// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package load_test

import (
	"testing"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
)

// The requests that a change of a disk costs hardly depend on the machine that this runs on.
// More than these for each are a mistake, or a decision to be made here. They have room of a
// quarter and more.
var mostRequests = map[diskChange]map[string]float64{
	attach: {"central": 140, "cells": 180},
	detach: {"central": 150, "cells": 195},
}

// TestDiskRequestsBound holds the requests of an attach and a detach under a bound. It is no
// measurement and runs without -load.out.
func TestDiskRequestsBound(t *testing.T) {
	w := start(t, "disk requests", 1, 2)
	w.grow(2)
	ms, d := w.running(), w.watchDisks(t.Context())
	on := []*computev1alpha1.Machine{&ms[0], &ms[1]}
	all := d.newDisks(6, on, on)
	for _, action := range []diskChange{attach, detach} {
		r := d.changes(string(action), action, 1, all).Disks
		for where, most := range mostRequests[action] {
			if n := r.Requests[where+" read"] + r.Requests[where+" write"]; n > most || n < 1 {
				t.Errorf("one %s takes %.1f requests at %s, and at most %.0f are allowed", action, n, where, most)
			}
		}
	}
}
