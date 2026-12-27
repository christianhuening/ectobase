// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/ectobase/ectobase/internal/charttest"
)

const chart = "../../deploy/helm/ectobase"

// The flags the template sets per host and from the cell.
var templateSet = []string{"host-name", "storage-address", "cell-kubeconfig", "console-address"}

// With computelet.consolePort the consoles are served at the node's address, and without it nowhere.
func TestChartConsole(t *testing.T) {
	for port, want := range map[string]string{"0": "", "9444": "--console-address=$(HOST_IP):9444"} {
		objs := charttest.Render(t, chart, "-f", chart+"/ci/cell-values.yaml", "--set", "computelet.consolePort="+port, "--set-json",
			`cell.hosts=[{"name":"host-1","node":"n1","storageAddresses":["10.0.0.1"]}]`)
		args := charttest.ContainerArgs(t, charttest.Find(t, objs, "Deployment", charttest.Release+"-computelet-host-1"), "computelet")
		args = slices.DeleteFunc(args, func(a string) bool { return !strings.HasPrefix(a, "--console-address") })
		if got := strings.Join(args, " "); got != want {
			t.Errorf("port %s: %q, want %q", port, got, want)
		}
	}
}

// The chart renders the binary's flags at their defaults (the required
// ones aside, and those the template fills in per host), and has a value
// for each of them.
func TestChartFlags(t *testing.T) {
	objs := charttest.Render(t, chart, "-f", chart+"/ci/cell-values.yaml", "--set-json",
		`cell.hosts=[{"name":"host-1","node":"n1","storageAddresses":["10.0.0.1"]}]`)
	d := charttest.Find(t, objs, "Deployment", charttest.Release+"-computelet-host-1")
	charttest.FlagsAreTheDefaults(t, charttest.ContainerArgs(t, d, "computelet"), parseFlags,
		append(templateSet, "cpu", "memory",
			// ci/cell-values.yaml's endpoint
			"machine-runtime-endpoint")...)
	fs, _ := newFlagSet()
	charttest.EveryFlagIsAValue(t, fs, charttest.Flags(t, chart+"/values.yaml", "computelet"), templateSet...)
}
