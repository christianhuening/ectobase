// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"context"
	"slices"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/index"
	"github.com/ectobase/ectobase/internal/index/indextest"
)

// indexed is c, which has no cache, with the indexes that the controller lists by.
func indexed(c client.Client) client.Client {
	return indextest.Client(c, index.Machine, index.MachineUID, index.Provider, index.VolumeHolder, byCell)
}

// The Fence of a lost cell reads the instances of that cell, one that lost its label too,
// and none that says it is in another cell.
func TestTheFenceOfALostCellReadsItsInstances(t *testing.T) {
	cellOf := func(name string) *computev1alpha1.ComputeCell {
		return &computev1alpha1.ComputeCell{ObjectMeta: metav1.ObjectMeta{Name: name, UID: types.UID("uid-" + name)},
			Spec: computev1alpha1.ComputeCellSpec{HostRanges: []string{map[string]string{"cell-a": "2001:db8:a::/64", "cell-b": "2001:db8:b::/64"}[name]}}}
	}
	inst := func(name, cell, address string, labelled bool) *runtimev1alpha1.MachineInstance {
		i := &runtimev1alpha1.MachineInstance{ObjectMeta: metav1.ObjectMeta{Namespace: "ns", Name: name},
			Status: runtimev1alpha1.MachineInstanceStatus{HostAddresses: []string{address}}}
		if cell != "" {
			i.Spec.CellRef = &runtimev1alpha1.CellObjectReference{Name: cell, UID: types.UID("uid-" + cell)}
		}
		if labelled {
			i.Labels = map[string]string{runtimev1alpha1.LabelCell: cell}
		}
		return i
	}
	server := theApiserver(cellOf("cell-a"), cellOf("cell-b"),
		inst("here", "cell-a", "2001:db8:a::1", true), inst("lost-its-label", "cell-a", "2001:db8:a::2", false),
		inst("elsewhere", "cell-b", "2001:db8:b::1", true), inst("elsewhere-too", "cell-b", "2001:db8:b::2", true))
	read := 0
	past := interceptor.NewClient(server, interceptor.Funcs{
		List: func(ctx context.Context, c client.WithWatch, list client.ObjectList, opts ...client.ListOption) error {
			err := c.List(ctx, list, opts...)
			if _, ok := list.(*runtimev1alpha1.MachineInstanceList); ok {
				read += meta.LenList(list)
			}
			return err
		},
	})
	cut, err := (&Reconciler{APIReader: past}).cellCut(t.Context(), &runtimev1alpha1.CellObjectReference{Name: "cell-a", UID: "uid-cell-a"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"2001:db8:a::1", "2001:db8:a::2"}; !slices.Equal(cut.Addresses, want) {
		t.Errorf("the Fence names %v, want %v", cut.Addresses, want)
	}
	if read != 2 {
		t.Errorf("%d instances were read, want the two of the cell", read)
	}
}

// Without another cell there is nothing to leave out.
func TestTheOnlyCellsInstancesAreAll(t *testing.T) {
	opt, err := notElsewhere(&runtimev1alpha1.CellObjectReference{Name: "cell-a"}, []computev1alpha1.ComputeCell{{ObjectMeta: metav1.ObjectMeta{Name: "cell-a"}}})
	if err != nil {
		t.Fatal(err)
	}
	o := (&client.ListOptions{}).ApplyOptions([]client.ListOption{opt})
	if !o.LabelSelector.Empty() {
		t.Errorf("the selector is %s, want none", o.LabelSelector)
	}
}
