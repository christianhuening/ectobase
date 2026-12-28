// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package volumeprovider

import (
	"context"
	"slices"

	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
	"github.com/ectobase/ectobase/internal/index"
)

// afterRecovery wakes this cell's grants when the backend answers again,
// even while central cannot be reached. The initial list covers a manager
// that just started.
func (r *grantReconciler) afterRecovery(ctx context.Context, q workqueue.TypedRateLimitingInterface[reconcile.Request]) error {
	next := r.eps.nextRecovery()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-next:
				next = r.eps.nextRecovery()
			}
			// A failed list must not cost a whole refresh interval.
			err := wait.PollUntilContextCancel(ctx, min(endpointsRetry, r.resync), true, func(ctx context.Context) (bool, error) {
				return r.wakeGrants(ctx, q, nil), nil
			})
			if err != nil {
				return
			}
		}
	}()
	return nil
}

// changedAddresses wakes a host's grants when a report comes or gives
// different addresses for AuthorizeHost. A new assessment alone changes
// nothing of the request.
func (r *grantReconciler) changedAddresses() handler.TypedFuncs[*runtimev1alpha1.HostProviderStatus, reconcile.Request] {
	return handler.TypedFuncs[*runtimev1alpha1.HostProviderStatus, reconcile.Request]{
		CreateFunc: func(ctx context.Context, e event.TypedCreateEvent[*runtimev1alpha1.HostProviderStatus], q workqueue.TypedRateLimitingInterface[reconcile.Request]) {
			if !e.IsInInitialList {
				r.wakeGrants(ctx, q, e.Object)
			}
		},
		UpdateFunc: func(ctx context.Context, e event.TypedUpdateEvent[*runtimev1alpha1.HostProviderStatus], q workqueue.TypedRateLimitingInterface[reconcile.Request]) {
			if !slices.Equal(e.ObjectOld.Spec.Addresses, e.ObjectNew.Spec.Addresses) {
				r.wakeGrants(ctx, q, e.ObjectNew)
			}
		},
	}
}

// wakeGrants queues the executions' grants that use report, all of the
// pool's if nil. The reconciler checks the current grant again as usual.
func (r *grantReconciler) wakeGrants(ctx context.Context, q workqueue.TypedRateLimitingInterface[reconcile.Request], report *runtimev1alpha1.HostProviderStatus) bool {
	var opts []client.ListOption
	if report != nil {
		if p := report.Spec.ProviderRef; p.Kind != runtimev1alpha1.ProviderVolumePool || p.Name != r.pool {
			return true
		}
		opts = append(opts, index.Host.Is(report.Spec.HostRef.Name))
	}
	grants := &runtimev1alpha1.VolumeAttachmentList{}
	if err := r.List(ctx, grants, opts...); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "listing the grants to refresh")
		return false
	}
	for i := range grants.Items {
		va := &grants.Items[i]
		if va.Labels[storagev1alpha1.LabelVolumePool] != r.pool || !r.ours(va) {
			continue
		}
		if report == nil || hostReportName(va) == report.Name {
			q.Add(reconcile.Request{NamespacedName: client.ObjectKeyFromObject(va)})
		}
	}
	return true
}
