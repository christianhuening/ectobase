// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"context"
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/util/sets"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
	"github.com/ectobase/ectobase/internal/index"
)

// ReasonLastWritesMissing is the reason of the Warning event on a Machine whose host did not
// confirm that every write arrived. There is one for each time that this happens, whatever
// follows: it goes with the condition that its Volumes then have.
const ReasonLastWritesMissing = storagev1alpha1.ConditionLastWritesMissing

// showMissingWrites puts what the cell of m's assignment a says of writes that may be
// missing on the Volumes that m still holds. Nobody gets such a Volume before
// (instance.Reconciler.missingWritesTold), and a does not go before. ends: a is about to go.
//
// If the guest left a's cell for another one, the cell that took over says whether it lacks
// writes, and a's own word counts only if none did. That is certain once a goes.
func (r *Reconciler) showMissingWrites(ctx context.Context, m *computev1alpha1.Machine, a *runtimev1alpha1.MachineInstance, ends bool) error {
	e := a.Status.Execution
	if e == nil || len(e.MissingWrites) == 0 {
		return nil
	}
	if h := e.Handover; h != nil && (h.State == runtimev1alpha1.HandoverLeft || h.State == runtimev1alpha1.HandoverLost) {
		if !ends {
			return nil
		}
		if took, err := r.guestArrived(ctx, m, a); err != nil || took {
			return err
		}
	}
	vols := &storagev1alpha1.VolumeList{}
	if err := r.List(ctx, vols, client.InNamespace(m.Namespace), index.VolumeHolder.Is(m.Name)); err != nil {
		return fmt.Errorf("listing the volumes of %s: %w", m.Name, err)
	}
	hosts, fresh := map[string][]string{}, sets.New[string]() // the Volumes of each host, and those that nobody was told of
	for i := range vols.Items {
		v := &vols.Items[i]
		n := slices.IndexFunc(e.MissingWrites, func(w runtimev1alpha1.MissingWrites) bool { return w.VolumeUID == v.UID })
		if n < 0 {
			continue
		}
		w := e.MissingWrites[n]
		if w.Host == "" && m.Status.Migration != nil {
			w.Host = m.Status.Migration.SourceHost // the guest came from another cell
		}
		hosts[w.Host] = append(hosts[w.Host], v.Name)
		if storagev1alpha1.TellsMissingWrites(v, w.Epoch) {
			continue
		}
		live := &storagev1alpha1.Volume{}
		if err := r.APIReader.Get(ctx, client.ObjectKeyFromObject(v), live); client.IgnoreNotFound(err) != nil {
			return fmt.Errorf("reading volume %s: %w", v.Name, err)
		}
		if live.UID != w.VolumeUID || live.Status.Holder == nil || live.Status.Holder.UID != m.UID || storagev1alpha1.TellsMissingWrites(live, w.Epoch) {
			continue
		}
		if err := r.patchVolume(ctx, live, func(v *storagev1alpha1.Volume) {
			c := storagev1alpha1.LastWritesMissing(w.Epoch, m.Name, w.Host)
			meta.RemoveStatusCondition(&v.Status.Conditions, c.Type) // the time is that of this epoch
			meta.SetStatusCondition(&v.Status.Conditions, c)
		}); err != nil {
			return err
		}
		fresh.Insert(w.Host)
	}
	// One for all of them: a pass that failed before the last one was told warns of nothing.
	for host := range fresh {
		r.warnOfMissingWrites(m, a, host, hosts[host])
	}
	return nil
}

// guestArrived reports whether another cell took over the guest that left a's.
func (r *Reconciler) guestArrived(ctx context.Context, m *computev1alpha1.Machine, a *runtimev1alpha1.MachineInstance) (bool, error) {
	insts := &runtimev1alpha1.MachineInstanceList{}
	if err := r.List(ctx, insts, client.InNamespace(m.Namespace), index.MachineUID.Is(string(m.UID))); err != nil {
		return false, fmt.Errorf("listing the assignments of %s: %w", m.Name, err)
	}
	return slices.ContainsFunc(insts.Items, func(p runtimev1alpha1.MachineInstance) bool {
		return p.Spec.Delegation != nil && p.Spec.Delegation.From != nil && p.Spec.Delegation.From.AssignmentUID == a.UID &&
			p.Status.Execution != nil && p.Status.Execution.Handover != nil && p.Status.Execution.Handover.State == runtimev1alpha1.HandoverTookOver
	}), nil
}

func (r *Reconciler) warnOfMissingWrites(m *computev1alpha1.Machine, a *runtimev1alpha1.MachineInstance, host string, volumes []string) {
	if r.Recorder == nil {
		return
	}
	r.Recorder.Eventf(m, a, corev1.EventTypeWarning, ReasonLastWritesMissing, "Recover",
		"in cell %s: %sThe last writes that its guest was told are done may be missing in: %s. Each of these Volumes says so until somebody acknowledges it",
		cellName(a), cutOff(host), strings.Join(volumes, ", "))
}

// patchVolume changes the status of v as it was read.
func (r *Reconciler) patchVolume(ctx context.Context, v *storagev1alpha1.Volume, change func(*storagev1alpha1.Volume)) error {
	next := v.DeepCopy()
	change(next)
	if err := r.Status().Patch(ctx, next, client.MergeFromWithOptions(v, client.MergeFromWithOptimisticLock{}), client.FieldOwner(FieldManager)); err != nil {
		return fmt.Errorf("writing what volume %s may lack: %w", v.Name, err)
	}
	return nil
}

// acknowledged reports whether v still says that writes may be missing, and somebody
// acknowledged that.
func acknowledged(v *storagev1alpha1.Volume) bool {
	return meta.FindStatusCondition(v.Status.Conditions, storagev1alpha1.ConditionLastWritesMissing) != nil &&
		storagev1alpha1.MissingWritesAcknowledged(v) >= storagev1alpha1.MissingWritesEpoch(v)
}

// clearAcknowledged takes ConditionLastWritesMissing from the Volume of req once it is
// acknowledged.
func (r *Reconciler) clearAcknowledged(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	v := &storagev1alpha1.Volume{}
	if err := r.Get(ctx, req.NamespacedName, v); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !acknowledged(v) {
		return ctrl.Result{}, nil
	}
	err := r.patchVolume(ctx, v, func(v *storagev1alpha1.Volume) {
		meta.RemoveStatusCondition(&v.Status.Conditions, storagev1alpha1.ConditionLastWritesMissing)
	})
	if apierrors.IsConflict(err) || apierrors.IsNotFound(err) {
		return ctrl.Result{}, nil // its change brings the next pass
	}
	return ctrl.Result{}, err
}

// setupAcknowledged adds the controller of clearAcknowledged: a Volume that says so may be
// no Machine's any more.
func (r *Reconciler) setupAcknowledged(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("missing-writes").
		For(&storagev1alpha1.Volume{}, builder.WithPredicates(predicate.NewPredicateFuncs(func(o client.Object) bool {
			v, ok := o.(*storagev1alpha1.Volume)
			return ok && acknowledged(v)
		}))).
		Complete(reconcile.Func(r.clearAcknowledged))
}
