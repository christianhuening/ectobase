// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package networkprovider

import (
	"context"
	"fmt"
	"slices"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	runtimeac "github.com/ectobase/ectobase/client-go/applyconfigurations/runtime/v1alpha1"
	networkruntimev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/networkruntime/v1alpha1"
	"github.com/ectobase/ectobase/internal/applyutil"
	"github.com/ectobase/ectobase/internal/backoff"
	"github.com/ectobase/ectobase/internal/cellconn"
	"github.com/ectobase/ectobase/internal/controllers/lifecycle"
	"github.com/ectobase/ectobase/pkg/computelet"
)

// fenceWorkers is how many Fences are enforced at once: Fences are
// independent, and one call that waits for its timeout must not hold back
// another Machine's recovery.
const fenceWorkers = 4

// fenceReconciler enforces the Fences that name its plugin (network-provider
// spec §5): it fences each interface subject the Fence gives the plugin at
// the backend, up to its epoch, then applies its own entry of the Fence's
// status under its own field manager. What it fenced stays fenced for good, also
// once the Fence is deleted: the subject's next epoch is above it. A NetworkRuntime sets
// no other block, so what is Enforced here is Lifted too.
//
// In a cell it enforces the Fences of the cell's own executions
// (cellconn.OursToFence), through a cellconn.Conn.
type fenceReconciler struct {
	client.Client
	inCell      bool
	reader      client.Reader // past the cache
	plugin      string
	resync      time.Duration
	callTimeout time.Duration
	eps         *endpoint
	network     networkruntimev1alpha1.NetworkRuntimeClient
}

// Reconcile enforces one Fence naming the plugin. Its entry only moves forward: once
// it is Enforced for the Fence's present spec, or the Fence is Complete, the Fence is
// left alone. Every call is bounded by the call timeout; NotFound counts as done, but
// not for a delegated Machine (see done). A transient error retries with backoff and reports
// nothing; any other refusal reports Failed with the error, and retries after
// the resync interval. So does a Fence that covers a grant another
// registration of the plugin may still hold (see unconfirmed): this
// provider's backend cannot fence it.
//
// OK cuts the interfaces off from the network on whatever host they are, a lost one too:
// every NetworkRuntime can (checkEndpoint). So no Fence waits here for the exclusion of
// a host (hostExclusionRequired). It is a cut in the network: guests on the old host itself,
// and a host that no longer follows the network's control plane, may still see the old
// holder. The host's other Machines keep the network until a Fence of their own.
func (r *fenceReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	f := &runtimev1alpha1.Fence{}
	err := r.Get(ctx, req.NamespacedName, f)
	if err != nil && !apierrors.IsNotFound(err) {
		return ctrl.Result{}, err
	}
	if err != nil || !slices.Contains(f.Spec.Enforcers, r.plugin) || !cellconn.OursToFence(f, r.inCell) {
		return ctrl.Result{}, nil
	}
	if !r.eps.Ready() {
		return ctrl.Result{RequeueAfter: min(endpointsRetry, r.resync)}, nil
	}
	// A Complete Fence is never enforced again, whatever number the entry has.
	if lifecycle.Complete(f) || runtimev1alpha1.Enforced(f, r.plugin) {
		return ctrl.Result{}, nil
	}
	if msg := cellconn.WholeInCell(f); r.inCell && msg != "" {
		return ctrl.Result{RequeueAfter: r.resync}, r.report(ctx, f, runtimev1alpha1.FenceEnforcerFailed, msg)
	}
	// A cell knows no registration: its grants are made from the assignment's,
	// which central checked.
	if !r.inCell {
		held, err := r.unconfirmed(ctx, f)
		if err != nil {
			return ctrl.Result{}, err
		}
		if held != "" {
			return ctrl.Result{RequeueAfter: r.resync}, r.report(ctx, f, runtimev1alpha1.FenceEnforcerFailed, held)
		}
	}
	if err := r.fence(ctx, f); err != nil {
		if msg := cellconn.FenceRefusal(f, "machine "+f.Spec.MachineRef.Name, err); msg != "" {
			return ctrl.Result{RequeueAfter: r.resync}, r.report(ctx, f, runtimev1alpha1.FenceEnforcerFailed, msg)
		}
		if computelet.Classify(err) == computelet.Transient {
			return ctrl.Result{}, err
		}
		return ctrl.Result{RequeueAfter: r.resync}, r.report(ctx, f, runtimev1alpha1.FenceEnforcerFailed, err.Error())
	}
	message := fmt.Sprintf("fenced %d interface(s) of machine %s; its interfaces were cut off from the network, on whatever host", len(Interfaces(f, r.plugin)), f.Spec.MachineRef.Name)
	return ctrl.Result{}, r.report(ctx, f, runtimev1alpha1.FenceEnforcerEnforced, message)
}

// fence makes the plugin's Fence calls of f. The endpoint is checked for the Fence itself:
// OK of a backend that lost the ability to cut off a lost host since the last check would
// say too much.
func (r *fenceReconciler) fence(ctx context.Context, f *runtimev1alpha1.Fence) error {
	cctx, cancel := context.WithTimeout(ctx, r.callTimeout)
	defer cancel()
	if err := checkEndpoint(cctx, r.eps.conn); err != nil {
		return fmt.Errorf("checking the NetworkRuntime endpoint: %w", err)
	}
	if r.inCell {
		ctx = cellconn.WithAssignment(ctx, f.Spec.AssignmentRef.UID)
	}
	for _, fr := range FenceRequests(f, r.plugin) {
		_, err := eriCall(ctx, r.callTimeout, r.network.Fence, fr)
		if err = r.done(f, err); err != nil {
			return fmt.Errorf("fencing interface %s up to epoch %d: %w", fr.GetSubject().GetInterface(), fr.GetUpToEpoch(), err)
		}
	}
	return nil
}

// done returns err, the answer to a call for f, unless it says that nothing is
// left to do: NotFound for a Fence that names no assignment, and in a cell that the
// delegation is over (cellconn.Over). For one that names an assignment NotFound says
// nothing, as the NetworkRuntime creates the record it does not have (M5
// contracts, 1.2).
func (r *fenceReconciler) done(f *runtimev1alpha1.Fence, err error) error {
	switch {
	case f.Spec.AssignmentRef == nil:
		return ignoreERINotFound(err)
	case r.inCell && cellconn.Over(err):
		return nil
	}
	return err
}

// report applies the plugin's own entry of f's status, guarded by f's UID,
// under the plugin's enforcer field manager. It writes nothing when f
// already shows the entry; a Fence gone is done. The entry is about f as it was
// read, which its number says: an entry about an older spec counts for nobody,
// and the Fence's validation lets it replace no newer one. For a delegated Machine
// an entry other than Enforced is also conditional on f as it was read, because a
// later answer may be about a later delegation (M5 contracts, section 6).
func (r *fenceReconciler) report(ctx context.Context, f *runtimev1alpha1.Fence, phase runtimev1alpha1.FenceEnforcerPhase, message string) error {
	if e := runtimev1alpha1.EnforcerStatus(f, r.plugin); e != nil && e.Phase == phase && e.Message == message && e.ObservedGeneration == f.Generation {
		return nil
	}
	entry := runtimeac.FenceEnforcerStatus().WithName(r.plugin).WithPhase(phase).WithMessage(message).WithObservedGeneration(f.Generation)
	if phase == runtimev1alpha1.FenceEnforcerEnforced {
		entry.WithBlock(runtimev1alpha1.FenceBlockLifted)
	}
	obj := runtimeac.Fence(f.Name, f.Namespace).
		WithUID(f.UID).
		WithStatus(runtimeac.FenceStatus().WithEnforcers(entry))
	if f.Spec.AssignmentRef != nil && phase != runtimev1alpha1.FenceEnforcerEnforced {
		obj.WithResourceVersion(f.ResourceVersion)
	}
	if err := r.Status().Apply(ctx, obj, client.FieldOwner(runtimev1alpha1.FenceEnforcerFieldManager(r.plugin)), client.ForceOwnership); err != nil {
		if err := applyutil.IgnoreGone(err); err != nil {
			return fmt.Errorf("reporting the fence %s: %w", f.Name, err)
		}
	}
	return nil
}

// options cap the wait after a failed call at the resync interval: what the Fence covers starts
// nowhere else before it is enforced, however long the backend was away.
func (r *fenceReconciler) options() controller.Options {
	return controller.Options{MaxConcurrentReconciles: fenceWorkers, RateLimiter: backoff.AtMost(r.resync)}
}

// SetupWithManager registers the reconciler. Fences are few; the cache holds
// them all, and Fences that do not name the plugin are left alone.
func (r *fenceReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("networkprovider-fence").
		For(&runtimev1alpha1.Fence{}).
		WithOptions(r.options()).
		Complete(r)
}
