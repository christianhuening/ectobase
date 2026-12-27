// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package simtest_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	"github.com/ectobase/ectobase/pkg/sim"
	"github.com/ectobase/ectobase/pkg/sim/scenarios"
	"github.com/ectobase/ectobase/pkg/simtest"
)

// TestRun runs every scenario in one environment. Each has to run, except those that need
// other timings, a third cell (TestRunWithThreeCells), four hosts in a cell
// (TestRunWithFourHosts) or a storage that blocks by address (TestRunBlockedByAddress).
func TestRun(t *testing.T) {
	env := simtest.Start(t, sim.Options{Binary: build(t)})
	t.Run("fixtures", func(t *testing.T) { fixtures(t, env) })
	simtest.Run(t, env, scenarios.Options{Mandatory: named(func(needs []scenarios.Need) bool {
		return !slices.Contains(needs, scenarios.DefaultTimings) && !slices.Contains(needs, scenarios.ThreeCells) && !slices.Contains(needs, scenarios.FourHosts) && !slices.Contains(needs, scenarios.BlockByAddress)
	})})
}

// TestRunWithThreeCells runs the scenarios that need a third cell. The others know only two.
func TestRunWithThreeCells(t *testing.T) {
	env := simtest.Start(t, sim.Options{Cells: 3, HostsPerCell: 1, Binary: build(t)})
	three := named(func(needs []scenarios.Need) bool { return slices.Contains(needs, scenarios.ThreeCells) })
	if len(three) == 0 {
		t.Fatal("no scenario needs a third cell: this test would run all of them")
	}
	simtest.Run(t, env, scenarios.Options{Scenarios: three, Mandatory: three})
}

// TestRunWithFourHosts runs the scenarios that need four hosts in a cell.
func TestRunWithFourHosts(t *testing.T) {
	env := simtest.Start(t, sim.Options{Cells: 1, HostsPerCell: 4, Binary: build(t)})
	four := named(func(needs []scenarios.Need) bool { return slices.Contains(needs, scenarios.FourHosts) })
	if len(four) == 0 {
		t.Fatal("no scenario needs four hosts: this test would run all of them")
	}
	simtest.Run(t, env, scenarios.Options{Scenarios: four, Mandatory: four})
}

// TestRunBlockedByAddress runs the scenarios that need a storage that cuts a lost host off by
// its addresses, and some that lose a host or a cell: whatever Fence they make, no address
// stays blocked once the host is back.
func TestRunBlockedByAddress(t *testing.T) {
	env := simtest.Start(t, sim.Options{BlockByAddress: true, Binary: build(t)})
	blocked := named(func(needs []scenarios.Need) bool { return slices.Contains(needs, scenarios.BlockByAddress) })
	if len(blocked) == 0 {
		t.Fatal("no scenario needs a storage that blocks by address")
	}
	blocked = append(blocked, "host-loss", "source-cell-lost", "new-host-lost", "cell-loss")
	simtest.Run(t, env, scenarios.Options{Scenarios: blocked, Mandatory: blocked})
}

// named are the names of the scenarios whose needs are as wanted.
func named(wanted func([]scenarios.Need) bool) []string {
	var names []string
	for _, s := range scenarios.All() {
		if wanted(s.Needs) {
			names = append(names, s.Name)
		}
	}
	return names
}

// fixtures: what a scenario makes of a fixture that it cannot use.
func fixtures(t *testing.T, env *sim.Env) {
	// Not among those of a test that fails: what a FAIL below keeps is of no use.
	t.Setenv("ECTOBASE_SIM_LOGS", t.TempDir())
	network := func(class string, err error) scenarios.Fixture {
		return scenarios.Fixture{Network: func(context.Context, *sim.Env, string) (computev1alpha1.NetworkAttachmentSource, error) {
			return computev1alpha1.NetworkAttachmentSource{ClassName: class}, err
		}}
	}
	for name, f := range map[string]struct {
		fixture scenarios.Fixture
		want    scenarios.Outcome
		reason  string
	}{
		"a server that is missing": {network("", scenarios.ErrUnavailable), scenarios.Skipped, "the fixture's network: unavailable"},
		"a fixture that fails": {scenarios.Fixture{Volume: func(context.Context, *sim.Env, string) (string, error) {
			return "", errors.New("no pool")
		}}, scenarios.Fail, "the fixture's volume class: no pool"},
	} {
		report, err := scenarios.Run(t.Context(), env, scenarios.Options{Scenarios: []string{"host-loss"}, Fixture: f.fixture}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if r := report.Results[0]; r.Outcome != f.want || !strings.Contains(r.Reason, f.reason) {
			t.Errorf("%s: %s, %s", name, r.Outcome, r.Reason)
		}
	}
}
