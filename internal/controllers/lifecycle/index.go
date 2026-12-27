// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"fmt"

	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/selection"
	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
	"github.com/ectobase/ectobase/internal/index"
)

// byCell finds what a cell's event is for, by the cell's UID: the instances placed there,
// and the Fences that name the cell.
var byCell = index.Index{Name: "lifecycle/cell", Of: func(obj client.Object) []string {
	var uids []string
	switch o := obj.(type) {
	case *runtimev1alpha1.MachineInstance:
		if o.Spec.CellRef != nil {
			uids = append(uids, string(o.Spec.CellRef.UID))
		}
	case *runtimev1alpha1.Fence:
		for _, ref := range runtimev1alpha1.FenceCells(o) {
			uids = append(uids, string(ref.UID))
		}
	}
	return uids
}}

// addIndexes adds what the controller lists by to its cache.
func addIndexes(cache client.FieldIndexer) error {
	inst, fence := &runtimev1alpha1.MachineInstance{}, &runtimev1alpha1.Fence{}
	for _, x := range []index.Index{index.Machine, index.MachineUID} {
		if err := x.Add(cache, inst, fence, &runtimev1alpha1.NetworkAttachment{}, &runtimev1alpha1.VolumeAttachment{}); err != nil {
			return err
		}
	}
	if err := byCell.Add(cache, inst, fence); err != nil {
		return err
	}
	if err := index.VolumeHolder.Add(cache, &storagev1alpha1.Volume{}); err != nil {
		return err
	}
	// Ineligible is the instance controller's, and lists by it.
	return index.Provider.Add(cache, &runtimev1alpha1.HostProviderStatus{})
}

// notElsewhere selects, past the cache, the instances of the cell ref: it leaves out those
// that say by their label that they are in another one of cells. An instance of ref may
// have lost its label until the scheduler puts it back, so it is not asked for ref's.
// What comes is still to be checked by spec.cellRef.
func notElsewhere(ref *runtimev1alpha1.CellObjectReference, cells []computev1alpha1.ComputeCell) (client.ListOption, error) {
	var others []string
	for i := range cells {
		if cells[i].Name != ref.Name {
			others = append(others, cells[i].Name)
		}
	}
	sel := labels.Everything()
	if len(others) > 0 {
		elsewhere, err := labels.NewRequirement(runtimev1alpha1.LabelCell, selection.NotIn, others)
		if err != nil {
			return nil, fmt.Errorf("selecting the instances of the cell %s: %w", ref.Name, err)
		}
		sel = sel.Add(*elsewhere)
	}
	return client.MatchingLabelsSelector{Selector: sel}, nil
}
