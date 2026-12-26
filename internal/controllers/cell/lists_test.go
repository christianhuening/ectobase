// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cell

import (
	"context"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

// objects is a server that has objs.
func objects(t *testing.T, objs ...client.Object) client.WithWatch {
	t.Helper()
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{computev1alpha1.AddToScheme, runtimev1alpha1.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
}

// A cell's readmission waits for the Fences of the Machines whose current epoch is on it, and
// reads no other cell's.
func TestReadmissionReadsTheCellsFences(t *testing.T) {
	const fenced = 1
	on := func(name, cell string, epoch int64) []client.Object {
		m := runtimev1alpha1.MachineReference{Name: name, UID: types.UID("uid-" + name)}
		ref := &runtimev1alpha1.CellObjectReference{Name: cell, UID: types.UID("uid-" + cell)}
		return []client.Object{
			&computev1alpha1.Machine{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: name, UID: m.UID}, Status: computev1alpha1.MachineStatus{Epoch: epoch}},
			&runtimev1alpha1.MachineInstance{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: name + ".e1"},
				Spec: runtimev1alpha1.MachineInstanceSpec{MachineRef: m, Epoch: fenced, CellRef: ref}},
			&runtimev1alpha1.Fence{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: runtimev1alpha1.FenceName(m, fenced),
				Labels: map[string]string{runtimev1alpha1.FenceCellLabel(cell): string(ref.UID)}}, Spec: runtimev1alpha1.FenceSpec{MachineRef: m, Epoch: fenced}},
		}
	}
	for name, tc := range map[string]struct {
		cell string
		want string
		read int
	}{
		"a Machine's current epoch is fenced":             {"cell-a", "ns/here", 2},
		"the Machine of the only Fence moved past it":     {"cell-b", "", 1},
		"no Fence names the cell":                         {"cell-c", "", 0},
		"a cell of the name that was there before is not": {"cell-d", "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			read := 0
			objs := slices.Concat(on("here", "cell-a", fenced), on("gone-on", "cell-a", fenced+1), on("elsewhere", "cell-b", fenced+1), on("earlier", "cell-d", fenced))
			r := &Reconciler{APIReader: interceptor.NewClient(objects(t, objs...), interceptor.Funcs{
				List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
					err := c.List(ctx, list, opts...)
					read += meta.LenList(list)
					return err
				},
			})}
			cc := &computev1alpha1.ComputeCell{ObjectMeta: metav1.ObjectMeta{Name: tc.cell, UID: types.UID("uid-" + tc.cell)}}
			if tc.cell == "cell-d" {
				cc.UID = "made-anew"
			}
			why, err := r.readmissionBlocked(t.Context(), cc)
			if err != nil {
				t.Fatal(err)
			}
			if (why == "") != (tc.want == "") || !strings.Contains(why, tc.want) {
				t.Errorf("the readmission waits for %q, want %q", why, tc.want)
			}
			if read != tc.read {
				t.Errorf("%d fences were read, want %d", read, tc.read)
			}
		})
	}
}

// What leaves a cell brings a pass of that cell if it is Retired, and of no other.
func TestWorkloadOfARetiredCell(t *testing.T) {
	cellOf := func(name string, l computev1alpha1.CellLifecycle) *computev1alpha1.ComputeCell {
		return &computev1alpha1.ComputeCell{ObjectMeta: metav1.ObjectMeta{Name: name}, Spec: computev1alpha1.ComputeCellSpec{Lifecycle: l}}
	}
	r := &Reconciler{Client: objects(t, cellOf("retired", computev1alpha1.CellRetired), cellOf("retired-too", computev1alpha1.CellRetired), cellOf("active", computev1alpha1.CellActive))}
	for cell, want := range map[string]int{"retired": 1, "active": 0, "gone": 0} {
		inst := &runtimev1alpha1.MachineInstance{Spec: runtimev1alpha1.MachineInstanceSpec{CellRef: &runtimev1alpha1.CellObjectReference{Name: cell, UID: "c"}}}
		if reqs := r.cellsOfWorkload(t.Context(), inst); len(reqs) != want || want == 1 && reqs[0].Name != cell {
			t.Errorf("an instance of %s brings %v", cell, reqs)
		}
	}
}
