// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellcontrollers

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	runtimeapi "github.com/ectobase/ectobase/api/runtime"
)

func report(kind runtimeapi.ProviderKind, name string) *runtimeapi.HostProviderStatus {
	providerUID := "provider-uid"
	if kind == runtimeapi.ProviderMachineRuntime {
		providerUID = "hu-a"
	}
	return &runtimeapi.HostProviderStatus{
		ObjectMeta: metav1.ObjectMeta{Name: runtimeapi.HostProviderStatusName("cell-uid", "hu-a", kind, types.UID(providerUID))},
		Spec: runtimeapi.HostProviderStatusSpec{
			HostRef:     runtimeapi.HostReference{Name: "a", UID: "hu-a", Generation: "x"},
			ProviderRef: runtimeapi.ProviderReference{Kind: kind, Name: name, UID: types.UID(providerUID)},
		},
		Status: runtimeapi.HostProviderStatusStatus{ObservedHostUID: "hu-a", Conditions: []metav1.Condition{
			cond(runtimeapi.ConditionProviderReady, metav1.ConditionTrue, "Ready")}},
	}
}

// TestCellAgentProviderReports (plan B PR.2; design §4.26): in the cell the
// cell agent reflects the central reports, of VolumePools and network plugins,
// spec and status, and deletes reports of a replaced incarnation; a
// MachineRuntime report is its host's, which the cell agent never writes. The
// scheduler and the controller manager write none.
func TestCellAgentProviderReports(t *testing.T) {
	p := testPlugin(nil)
	pool, plugin, runtime := report(runtimeapi.ProviderVolumePool, "ceph-a"), report(runtimeapi.ProviderNetworkPlugin, "evpn"),
		report(runtimeapi.ProviderMachineRuntime, "ch")
	check(t, p, []row{
		{"reflect a pool's report", create(agent, pool), true},
		{"reflect a plugin's report", create(agent, plugin), true},
		{"reflect a pool's status", update(agent, "status", pool, pool), true},
		{"refresh a plugin's report", update(agent, "", plugin, plugin), true},
		{"delete a replaced incarnation's report", del(agent, runtime), true},
		{"create a machine runtime's report", create(agent, runtime), false},
		{"write a machine runtime's status", update(agent, "status", runtime, runtime), false},
		{"the scheduler writes a report", update(scheduler, "status", pool, pool), false},
		{"the controller manager writes a report", update(controllerManager, "status", pool, pool), false},
	})
}
