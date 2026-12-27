// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellagent

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

// TestWhenACellHasNothingLeftOfAFence: the cell says so on central's Complete Fence once it has
// no instance and no grant of the fenced epochs, and each of its own Fences of them says that
// its host let go. The providers lift a block on that word, so each doubt keeps it back.
func TestWhenACellHasNothingLeftOfAFence(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := runtimev1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	of := func(name, machine, epoch string) metav1.ObjectMeta {
		return metav1.ObjectMeta{Namespace: "t", Name: name, Labels: map[string]string{runtimev1alpha1.LabelMachineUID: machine, runtimev1alpha1.LabelEpoch: epoch}}
	}
	execution := func(name, machine, epoch string) client.Object {
		return &runtimev1alpha1.MachineInstance{ObjectMeta: of(name, machine, epoch)}
	}
	own := func(letGo metav1.ConditionStatus) client.Object {
		f := &runtimev1alpha1.Fence{ObjectMeta: of("web.e6.m", "m", "6")}
		f.Generation = 1
		f.Status.Conditions = []metav1.Condition{{Type: runtimev1alpha1.ConditionHostHealthy, Status: letGo, ObservedGeneration: 1}}
		return f
	}
	alsoCellB := func(host string) func(*runtimev1alpha1.Fence) {
		return func(f *runtimev1alpha1.Fence) {
			f.Labels[runtimev1alpha1.FenceCellLabel("cell-b")] = "c2"
			f.Annotations[runtimev1alpha1.FenceHostAnnotationPrefix+"cell-b"] = host + "/uid-of-b"
		}
	}
	for name, tc := range map[string]struct {
		has     []client.Object // in the cell, but for the Host
		late    []client.Object // that the cell's cache does not show
		gone    bool            // the Host that central's Fence names
		change  func(f *runtimev1alpha1.Fence)
		restore bool
		says    bool
	}{
		"nothing is left":                                                {says: true},
		"an execution":                                                   {has: []client.Object{execution("web.e6", "m", "6")}},
		"an execution of the last epoch":                                 {has: []client.Object{execution("web.e1002", "m", "1002")}},
		"an execution of a later range":                                  {has: []client.Object{execution("web.e1003", "m", "1003")}, says: true},
		"an execution of another Machine":                                {has: []client.Object{execution("web.e6", "n", "6")}, says: true},
		"one of an epoch that nobody can read":                           {has: []client.Object{execution("web.e6", "m", "x")}},
		"a volume":                                                       {has: []client.Object{&runtimev1alpha1.VolumeAttachment{ObjectMeta: of("v", "m", "6")}}},
		"an interface":                                                   {has: []client.Object{&runtimev1alpha1.NetworkAttachment{ObjectMeta: of("n", "m", "6")}}},
		"one that the cache does not show":                               {late: []client.Object{execution("web.e6", "m", "6")}},
		"its own Fence, whose host let go":                               {has: []client.Object{own(metav1.ConditionTrue)}, says: true},
		"its own Fence, whose host did not":                              {has: []client.Object{own(metav1.ConditionFalse)}},
		"the Host that the Fence names is gone":                          {gone: true},
		"it names another cell too, whose host is not here":              {change: alsoCellB("h9"), says: true},
		"that cell has a host of the same name":                          {change: alsoCellB("h"), says: true},
		"that cell has a host of the same name, and the own one is gone": {gone: true, change: alsoCellB("h")},
		"it names the host of the other cell alone": {gone: true, change: func(f *runtimev1alpha1.Fence) {
			alsoCellB("h")(f)
			delete(f.Annotations, runtimev1alpha1.FenceHostAnnotationPrefix+"cell-a")
		}, says: true},
		"no host was ever named":       {gone: true, change: func(f *runtimev1alpha1.Fence) { f.Annotations = nil }, says: true},
		"the Fence is not Complete":    {change: func(f *runtimev1alpha1.Fence) { f.Status.Conditions = nil }},
		"the Fence names another cell": {change: func(f *runtimev1alpha1.Fence) { delete(f.Labels, runtimev1alpha1.FenceCellLabel("cell-a")) }},
		"the cell is being restored":   {restore: true},
		"it said so before the Fence was deleted": {change: func(f *runtimev1alpha1.Fence) {
			f.Status.Cells = []runtimev1alpha1.FenceCellStatus{{Name: "cell-a", UID: "c1", ObservedGeneration: 1}}
		}, says: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := &runtimev1alpha1.Fence{ObjectMeta: of("web.e1.m", "m", "1"), Spec: runtimev1alpha1.FenceSpec{
				MachineRef: runtimev1alpha1.MachineReference{Name: "web", UID: "m"}, Epoch: 1, DelegatedUpToEpoch: 1002}}
			f.UID, f.Generation = "f1", 2
			f.Labels[runtimev1alpha1.FenceCellLabel("cell-a")] = "c1"
			f.Annotations = map[string]string{runtimev1alpha1.FenceHostAnnotationPrefix + "cell-a": "h/uid-h"}
			f.Status.Conditions = []metav1.Condition{{Type: runtimev1alpha1.ConditionComplete, Status: metav1.ConditionTrue}}
			if tc.change != nil {
				tc.change(f)
			}
			if !tc.gone {
				tc.has = append(tc.has, &runtimev1alpha1.Host{ObjectMeta: metav1.ObjectMeta{Name: "h", UID: "uid-h"}})
			}
			central := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(f).WithStatusSubresource(f).Build()
			r := &FenceReporter{Central: Indexed(central), CellName: "cell-a",
				Pool:       Indexed(crfake.NewClientBuilder().WithScheme(scheme).WithObjects(tc.has...).Build()),
				PoolReader: crfake.NewClientBuilder().WithScheme(scheme).WithObjects(append(tc.has, tc.late...)...).Build(),
				Config: func(context.Context) (runtimev1alpha1.CellConfigurationSpec, error) {
					if tc.restore {
						return runtimev1alpha1.CellConfigurationSpec{Restore: &runtimev1alpha1.CellRestore{Phase: runtimev1alpha1.CellRestoreEstablishing}}, nil
					}
					return runtimev1alpha1.CellConfigurationSpec{}, nil
				}}
			res, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(f)})
			if err != nil || tc.restore != (res.RequeueAfter > 0) {
				t.Fatalf("%v, %v", res, err)
			}
			if err := central.Get(t.Context(), client.ObjectKeyFromObject(f), f); err != nil {
				t.Fatal(err)
			}
			if got := runtimev1alpha1.CellLetGo(f, runtimev1alpha1.CellObjectReference{Name: "cell-a", UID: "c1"}); got != tc.says {
				t.Errorf("says that nothing is left: %v, want %v (%+v)", got, tc.says, f.Status.Cells)
			}
		})
	}
}
