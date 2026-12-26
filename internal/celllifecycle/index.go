// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package celllifecycle

import (
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/index"
)

// byRole finds the instances of a role: the assignments among all that the cell has.
var byRole = index.Index{Name: "celllifecycle/role", Of: func(obj client.Object) []string {
	if inst, ok := obj.(*runtimev1alpha1.MachineInstance); ok {
		return []string{string(inst.Spec.Role)}
	}
	return nil
}}

// Indexes are what the controller lists by in its cache. A test that gives it a client
// without a cache needs them (indextest.Client).
var Indexes = []index.Index{byRole, index.Host}

func addIndexes(cache client.FieldIndexer) error {
	if err := byRole.Add(cache, &runtimev1alpha1.MachineInstance{}); err != nil {
		return err
	}
	return index.Host.Add(cache, &runtimev1alpha1.Fence{})
}
