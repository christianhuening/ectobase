// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package instance

import (
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
)

// TestNotOnlyDisks: an update passes unless status.volumes is all that changed. One without any
// change passes too, as a resync is one.
func TestNotOnlyDisks(t *testing.T) {
	machine := func(change func(*computev1alpha1.Machine)) client.Object {
		m := testMachine()
		m.ResourceVersion, m.Status.State = "1", computev1alpha1.MachineStateRunning
		change(m)
		return m
	}
	inst := func(change func(*runtimev1alpha1.MachineInstance)) client.Object {
		i := &runtimev1alpha1.MachineInstance{ObjectMeta: metav1.ObjectMeta{Name: "web-0.e1", ResourceVersion: "1"}}
		change(i)
		return i
	}
	disk := func(m *computev1alpha1.Machine) {
		m.ResourceVersion, m.ManagedFields = "2", []metav1.ManagedFieldsEntry{{Manager: "x"}}
		m.Status.Volumes = []computev1alpha1.MachineVolumeStatus{{Name: "data", Attached: true}}
	}
	reported := func(i *runtimev1alpha1.MachineInstance) {
		i.ResourceVersion, i.Status.Volumes = "2", []runtimev1alpha1.InstanceVolumeStatus{{Name: "data", Attached: true}}
	}
	vol := &storagev1alpha1.Volume{}
	for name, tc := range map[string]struct {
		was, now client.Object
		passes   bool
	}{
		"a Machine's disks":               {machine(func(*computev1alpha1.Machine) {}), machine(disk), false},
		"its disks and its state":         {machine(func(*computev1alpha1.Machine) {}), machine(func(m *computev1alpha1.Machine) { disk(m); m.Status.State = "Stopped" }), true},
		"its disks and its spec":          {machine(func(*computev1alpha1.Machine) {}), machine(func(m *computev1alpha1.Machine) { disk(m); m.Spec.Volumes = nil }), true},
		"its disks and an annotation":     {machine(func(*computev1alpha1.Machine) {}), machine(func(m *computev1alpha1.Machine) { disk(m); m.Annotations = map[string]string{"a": "b"} }), true},
		"nothing of a Machine":            {machine(disk), machine(disk), true},
		"an instance's disks":             {inst(func(*runtimev1alpha1.MachineInstance) {}), inst(reported), false},
		"its disks and its host":          {inst(func(*runtimev1alpha1.MachineInstance) {}), inst(func(i *runtimev1alpha1.MachineInstance) { reported(i); i.Status.Host = "h" }), true},
		"its state":                       {inst(func(*runtimev1alpha1.MachineInstance) {}), inst(func(i *runtimev1alpha1.MachineInstance) { i.Status.State = "Running" }), true},
		"an object that has no such list": {vol, vol, true},
	} {
		if got := notOnlyDisks(event.UpdateEvent{ObjectOld: tc.was, ObjectNew: tc.now}); got != tc.passes {
			t.Errorf("%s: %t, want %t", name, got, tc.passes)
		}
	}
}
