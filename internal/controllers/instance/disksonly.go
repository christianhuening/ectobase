// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package instance

import (
	"slices"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/predicate"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

// NotOnlyDisks leaves out an update of a Machine or a MachineInstance in which nothing but
// status.volumes changed. It is for who decides nothing by that: each disk that comes or goes
// changes it, and a pass asks the API a good deal.
func NotOnlyDisks() builder.Predicates {
	return builder.WithPredicates(predicate.Funcs{UpdateFunc: notOnlyDisks})
}

func notOnlyDisks(e event.UpdateEvent) bool {
	switch was := e.ObjectOld.(type) {
	case *computev1alpha1.Machine:
		now, ok := e.ObjectNew.(*computev1alpha1.Machine)
		if !ok || slices.Equal(was.Status.Volumes, now.Status.Volumes) {
			return true
		}
		before := *was
		before.ResourceVersion, before.ManagedFields, before.Status.Volumes = now.ResourceVersion, now.ManagedFields, now.Status.Volumes
		return !apiequality.Semantic.DeepEqual(&before, now)
	case *runtimev1alpha1.MachineInstance:
		now, ok := e.ObjectNew.(*runtimev1alpha1.MachineInstance)
		if !ok || slices.Equal(was.Status.Volumes, now.Status.Volumes) {
			return true
		}
		before := *was
		before.ResourceVersion, before.ManagedFields, before.Status.Volumes = now.ResourceVersion, now.ManagedFields, now.Status.Volumes
		return !apiequality.Semantic.DeepEqual(&before, now)
	}
	return true
}
