// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellagent

import (
	"context"
	"fmt"
	"strconv"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/cluster"
	"sigs.k8s.io/controller-runtime/pkg/event"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	runtimeac "github.com/ectobase/ectobase/client-go/applyconfigurations/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/index"
)

// FenceReporter says on central's Fences that the cell has nothing left of what they are about
// (FenceStatus.Cells). From that central knows that the hosts let go (HostHealthy), and the
// providers that they may lift their blocks. A cell that comes back needs time to get there.
//
// It speaks once the Fence is Complete. From then on no backend serves these epochs, so that
// nothing that reaches the cell late can make its word untrue.
type FenceReporter struct {
	// Central reads central's cache of the Fences that name the cell, and writes to central.
	Central client.Client
	// Pool reads the cell's cache, PoolReader past it.
	Pool, PoolReader client.Reader
	CellName         string
	// Config is Reconciler.Config: until every record is behind the restore barrier, that the
	// cell has none says nothing.
	Config func(context.Context) (runtimev1alpha1.CellConfigurationSpec, error)
}

func (r *FenceReporter) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	f, err := getOrNil(ctx, r.Central, req.NamespacedName, &runtimev1alpha1.Fence{})
	if err != nil || f == nil {
		return ctrl.Result{}, err
	}
	cell := runtimev1alpha1.CellObjectReference{Name: r.CellName, UID: types.UID(f.Labels[runtimev1alpha1.FenceCellLabel(r.CellName)])}
	if cell.UID == "" || runtimev1alpha1.CellLetGo(f, cell) || !meta.IsStatusConditionTrue(f.Status.Conditions, runtimev1alpha1.ConditionComplete) {
		return ctrl.Result{}, nil
	}
	if wait, err := restoring(ctx, r.Config); err != nil || wait > 0 {
		return ctrl.Result{RequeueAfter: wait}, err
	}
	// The cache first: it mostly shows what is left, and the event of its end comes from there.
	machine := string(f.Spec.MachineRef.UID)
	for _, from := range []struct {
		client.Reader
		ofMachine client.ListOption
	}{{r.Pool, index.MachineUID.Is(machine)}, {r.PoolReader, client.MatchingLabels{runtimev1alpha1.LabelMachineUID: machine}}} {
		if left, err := leftOf(ctx, from.Reader, from.ofMachine, f, r.CellName); err != nil || left != "" {
			log.FromContext(ctx).V(1).Info("the cell has something left of a fence", "left", left)
			return ctrl.Result{}, err
		}
	}
	// Each cell needs a manager of its own: an apply removes what its manager owned and left
	// out, and a Fence can have the word of two cells.
	err = r.Central.Status().Apply(ctx, runtimeac.Fence(f.Name, f.Namespace).WithUID(f.UID).WithStatus(runtimeac.FenceStatus().WithCells(
		runtimeac.FenceCellStatus().WithName(cell.Name).WithUID(cell.UID).WithObservedGeneration(f.Generation))),
		client.FieldOwner(FieldManager+"/"+r.CellName), client.ForceOwnership)
	if err = ignoreGone(err); err != nil {
		return ctrl.Result{}, fmt.Errorf("saying that nothing is left of the fence %s: %w", f.Name, err)
	}
	return ctrl.Result{}, nil
}

// leftOf names something that the cell has of what f is about, "" for nothing: an instance or a
// grant of its Machine, up to the last epoch that f is about. The hold of a host keeps those
// (FinalizerComputelet). It is taken off in the host's place only if its Host was deleted. Then
// a Fence of the cell's own, which it made before, stays and says so. So those are read last, and
// each has to say that its host let go. The host of cell that central's Fence names has to be there too.
// ofMachine selects in reader what is of the Machine.
func leftOf(ctx context.Context, reader client.Reader, ofMachine client.ListOption, f *runtimev1alpha1.Fence, cell string) (string, error) {
	upTo, last := runtimev1alpha1.FencedUpTo(f), &runtimev1alpha1.FenceList{}
	for _, l := range []client.ObjectList{&runtimev1alpha1.MachineInstanceList{}, &runtimev1alpha1.VolumeAttachmentList{}, &runtimev1alpha1.NetworkAttachmentList{}, last} {
		if err := reader.List(ctx, l, client.InNamespace(f.Namespace), ofMachine); err != nil {
			return "", fmt.Errorf("listing what the cell has of %s: %w", f.Spec.MachineRef.Name, err)
		}
		left := ""
		err := meta.EachListItem(l, func(o runtime.Object) error {
			obj := o.(client.Object)
			own, ok := obj.(*runtimev1alpha1.Fence)
			if ok && runtimev1alpha1.HostLetGo(own) {
				return nil
			}
			if epoch, err := strconv.ParseInt(obj.GetLabels()[runtimev1alpha1.LabelEpoch], 10, 64); err != nil || epoch <= upTo {
				left = fmt.Sprintf("%T %s", o, obj.GetName())
			}
			return nil
		})
		if err != nil || left != "" {
			return left, err
		}
	}
	name, uid := runtimev1alpha1.FenceHost(f, cell)
	if name == "" {
		return "", nil
	}
	h := &runtimev1alpha1.Host{}
	switch err := reader.Get(ctx, client.ObjectKey{Name: name}, h); {
	case apierrors.IsNotFound(err), err == nil && h.UID != uid:
		return "the word of host " + name + ", which was deleted", nil
	case err != nil:
		return "", fmt.Errorf("reading the host %s of the fence %s: %w", name, f.Name, err)
	}
	return "", nil
}

// SetupWithManager registers the reporter in the cell's manager. What the cell has less of, and
// what its own Fences say, may be what central's Fences of that Machine wait for.
func (r *FenceReporter) SetupWithManager(mgr ctrl.Manager, centralCluster cluster.Cluster) error {
	if err := index.MachineUID.Add(centralCluster.GetFieldIndexer(), &runtimev1alpha1.Fence{}); err != nil {
		return err
	}
	if err := index.MachineUID.Add(mgr.GetFieldIndexer(), &runtimev1alpha1.MachineInstance{}, &runtimev1alpha1.VolumeAttachment{}, &runtimev1alpha1.NetworkAttachment{}, &runtimev1alpha1.Fence{}); err != nil {
		return err
	}
	ofMachine := func(ctx context.Context, obj client.Object) []reconcile.Request {
		fences := &runtimev1alpha1.FenceList{}
		if err := r.Central.List(ctx, fences, client.InNamespace(obj.GetNamespace()), index.MachineUID.Is(obj.GetLabels()[runtimev1alpha1.LabelMachineUID])); err != nil {
			log.FromContext(ctx).Error(err, "listing central's fences of a machine")
			return nil
		}
		reqs := make([]reconcile.Request, 0, len(fences.Items))
		for i := range fences.Items {
			reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&fences.Items[i])})
		}
		return reqs
	}
	b := ctrl.NewControllerManagedBy(mgr).Named("fence-reporter").
		WatchesRawSource(source.Kind[client.Object](centralCluster.GetCache(), &runtimev1alpha1.Fence{}, &handler.EnqueueRequestForObject{})).
		WatchesRawSource(source.Kind[client.Object](mgr.GetCache(), &runtimev1alpha1.Fence{}, handler.EnqueueRequestsFromMapFunc(ofMachine)))
	deleted := predicate.Funcs{CreateFunc: func(event.CreateEvent) bool { return false }, UpdateFunc: func(event.UpdateEvent) bool { return false },
		GenericFunc: func(event.GenericEvent) bool { return false }}
	for _, o := range []client.Object{&runtimev1alpha1.MachineInstance{}, &runtimev1alpha1.VolumeAttachment{}, &runtimev1alpha1.NetworkAttachment{}} {
		b = b.WatchesRawSource(source.Kind[client.Object](mgr.GetCache(), o, handler.EnqueueRequestsFromMapFunc(ofMachine), deleted))
	}
	return b.WithOptions(centralOptions()).Complete(r)
}
