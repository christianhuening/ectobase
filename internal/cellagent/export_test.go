// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellagent

import (
	"context"

	"github.com/prometheus/client_golang/prometheus"
	coordinationv1 "k8s.io/api/coordination/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	runtimeac "github.com/ectobase/ectobase/client-go/applyconfigurations/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/index/indextest"
)

// DeliveryRefusedCounter is ectobase_cell_agent_delivery_refused_total.
func DeliveryRefusedCounter() prometheus.Counter { return deliveryRefused }

// Indexed is c, which has no cache, for a controller that lists by an index.
func Indexed(c client.Client) client.Client { return indextest.Client(c, indexes...) }

// CellLetGo reports whether the cell holds nothing any more of the base grant
// whose copy is copied.
func (r *Reconciler) CellLetGo(ctx context.Context, copied client.Object) (bool, error) {
	return r.cellLetGo(ctx, copied)
}

// DeliverPhase delivers the phase of inst's delegation after checking copied.
func (r *Reconciler) DeliverPhase(ctx context.Context, inst, copied *runtimev1alpha1.MachineInstance) error {
	applied := runtimeac.MachineInstance(copied.Name, copied.Namespace).WithUID(copied.UID).WithGeneration(copied.Generation)
	_, err := r.deliverPhase(ctx, inst, applied)
	return err
}

// MarkLost marks every reflected report lost, as each failing probe does.
func (r *ReportReflector) MarkLost(ctx context.Context) error {
	r.lost.Store(true)
	return r.markLost(ctx)
}

// LeaseChanged notes an event of a provider Lease, as its watch does.
func (r *ReportReflector) LeaseChanged(lease *coordinationv1.Lease, gone bool) bool {
	return r.leaseChanged(lease, gone)
}
