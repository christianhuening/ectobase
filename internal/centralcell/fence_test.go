// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package centralcell

import (
	"context"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metainternalversion "k8s.io/apimachinery/pkg/apis/meta/internalversion"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime/schema"
	genericregistry "k8s.io/apiserver/pkg/registry/generic/registry"

	runtimeapi "github.com/ectobase/ectobase/api/runtime"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

// TestFencesOfACell: a cell sees the Fences that name it with its UID, and writes their
// status alone. One that names an earlier cell of its name is not its own.
func TestFencesOfACell(t *testing.T) {
	s := &Store{Store: &genericregistry.Store{DefaultQualifiedResource: schema.GroupResource{Resource: "fences"}}, kind: kindFence, resource: "fences"}
	scope := Scope{Cell: "cell-a", CellUID: "uid-cell-a", Registered: true}
	naming := func(cells map[string]string) *runtimeapi.Fence {
		f := &runtimeapi.Fence{ObjectMeta: metav1.ObjectMeta{Namespace: "t", Name: "web.e1.m", Labels: map[string]string{}}}
		for name, uid := range cells {
			f.Labels[runtimev1alpha1.FenceCellLabel(name)] = uid
		}
		return f
	}
	for name, tc := range map[string]struct {
		cells map[string]string
		own   bool
	}{
		"its own":                       {map[string]string{"cell-a": "uid-cell-a"}, true},
		"its own and another's":         {map[string]string{"cell-a": "uid-cell-a", "cell-b": "uid-cell-b"}, true},
		"another's":                     {map[string]string{"cell-b": "uid-cell-b"}, false},
		"an earlier cell's of the name": {map[string]string{"cell-a": "uid-before"}, false},
		"nobody's":                      {nil, false},
	} {
		if v, _ := s.judge(context.Background(), scope, naming(tc.cells), nil); (v == InScope) != tc.own {
			t.Errorf("%s: %v, want own %v", name, v, tc.own)
		}
	}

	for selector, ok := range map[string]bool{
		"": false, runtimev1alpha1.FenceCellLabel("cell-a"): true, runtimev1alpha1.FenceCellLabel("cell-b"): false,
		"!" + runtimev1alpha1.FenceCellLabel("cell-a"): false,
	} {
		sel, err := labels.Parse(selector)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.requireSelector("cell-a", scope, &metainternalversion.ListOptions{LabelSelector: sel}); ok != (err == nil) || err != nil && !apierrors.IsForbidden(err) {
			t.Errorf("a list with %q: %v", selector, err)
		}
	}
	for sub, ok := range map[string]bool{"": false, "status": true} {
		s.sub = sub
		if s.writable() != ok {
			t.Errorf("may write %q: %v", sub, !ok)
		}
	}
}
