// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package volumeprovider

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/util/wait"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	runtimeac "github.com/ectobase/ectobase/client-go/applyconfigurations/runtime/v1alpha1"
	"github.com/ectobase/ectobase/eri/eristatus"
	volumeruntimev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/volumeruntime/v1alpha1"
	"github.com/ectobase/ectobase/internal/applyutil"
	"github.com/ectobase/ectobase/internal/backoff"
	"github.com/ectobase/ectobase/internal/cellconn"
	"github.com/ectobase/ectobase/pkg/computelet"
)

// fenceWorkers is how many Fences are enforced at once, as in the
// networkprovider: one that takes long holds back no other Machine's recovery.
const fenceWorkers = 4

// askAgain is after how many resync intervals a backend is asked again what still stands
// of a Fence, 5 minutes by default. After a big loss that may be hundreds of Fences for hours.
// What lets the backend lift, a condition, a deletion or an annotation, is an event.
const askAgain = 30

// fenceReconciler enforces the Fences that name its pool's enforcer
// (volumepool/<pool>) (recovery spec §6): it fences each volume of the Fence
// on its pool at the backend, up to the volume epoch the Fence gives, then
// applies its own entry of the Fence's status under its own field manager.
// After Fence(up_to=N), any backend call at a volume epoch ≤ N is FENCED;
// the next holder's epochs are above it. Then it has the backend say what still stands
// of the Fence, and lift that once it may (unfence).
//
// In a cell it enforces the Fences of the cell's own executions
// (cellconn.OursToFence), through a cellconn.Conn.
type fenceReconciler struct {
	client.Client
	inCell      bool
	pool        string
	resync      time.Duration
	callTimeout time.Duration
	eps         *endpoints
	volumes     volumeruntimev1alpha1.VolumeRuntimeClient
}

// Reconcile enforces one Fence. Its entry only moves forward: once it is
// Enforced for the Fence's present spec, the Fence is left alone until it is
// Complete, and from then on it is never enforced again (unfence). Nor is it once an
// operator forces its end. Every call is bounded by the call
// timeout; NotFound counts as done (a volume the backend does not have has
// no holder to cut off). A transient error retries with backoff and reports
// nothing; any other refusal reports Failed with the error, and retries
// after the resync interval. In a cell, an answer that the delegation is over
// is done too (cellconn.Over).
//
// A backend that cannot tell that the host stopped writing has fenced the
// volume and says HOST_ADDRESSES_REQUIRED. The Fence's other volumes are fenced
// all the same, and the entry is Failed until an operator vouches for the host, or a living
// one let go (cellconn.ExclusionOpen): no later epoch gets the volumes before.
func (r *fenceReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	f := &runtimev1alpha1.Fence{}
	if err := r.Get(ctx, req.NamespacedName, f); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	name := runtimev1alpha1.VolumePoolEnforcer(r.pool)
	if !slices.Contains(f.Spec.Enforcers, name) || !cellconn.OursToFence(f, r.inCell) {
		return ctrl.Result{}, nil
	}
	complete, forced := meta.IsStatusConditionTrue(f.Status.Conditions, runtimev1alpha1.ConditionComplete), runtimev1alpha1.ForceLift(f)
	lift := complete || forced
	if runtimev1alpha1.BlockOf(f, name) == runtimev1alpha1.FenceBlockLifted || !lift && runtimev1alpha1.Enforced(f, name) {
		return ctrl.Result{}, nil
	}
	if !r.eps.Ready() {
		return ctrl.Result{RequeueAfter: min(endpointsRetry, r.resync)}, nil
	}
	failed := func(msg string) (ctrl.Result, error) {
		return ctrl.Result{RequeueAfter: r.resync}, r.report(ctx, f, name, runtimev1alpha1.FenceEnforcerFailed, "", msg)
	}
	if r.inCell {
		if msg := cellconn.WholeInCell(f); msg != "" {
			return failed(msg)
		}
		ctx = cellconn.WithAssignment(ctx, f.Spec.AssignmentRef.UID)
	}
	if lift {
		block, answered, msg, err := r.unfence(ctx, f)
		if err != nil {
			return ctrl.Result{}, err
		}
		if !complete && !answered {
			return failed(msg) // the epoch may not be on the backend's record yet
		}
		var again time.Duration
		switch {
		case !answered:
			again = r.resync
		case block != runtimev1alpha1.FenceBlockLifted:
			again = wait.Jitter(askAgain*r.resync, 0.2) // nothing here tells when the backend is done
		}
		return ctrl.Result{RequeueAfter: again}, r.report(ctx, f, name, runtimev1alpha1.FenceEnforcerEnforced, block, msg)
	}
	reqs := FenceRequests(f, r.pool)
	var open []string
	for _, fr := range reqs {
		_, err := eriCall(ctx, r.callTimeout, r.volumes.Fence, fr)
		if err = ignoreERINotFound(err); err == nil || r.inCell && cellconn.Over(err) {
			continue
		}
		if eristatus.Reason(err) == eristatus.ReasonHostAddressesRequired {
			open = append(open, fmt.Sprintf("volume %s: %v", fr.GetVolumeId(), err))
			continue
		}
		what := fmt.Sprintf("fencing volume %s up to epoch %d", fr.GetVolumeId(), fr.GetUpToEpoch())
		if msg := cellconn.FenceRefusal(f, what, err); msg != "" {
			return failed(msg)
		}
		if computelet.Classify(err) == computelet.Transient {
			return ctrl.Result{}, fmt.Errorf("fencing volume %s: %w", fr.GetVolumeId(), err)
		}
		return failed(fmt.Sprintf("%s: %v", what, err))
	}
	if len(open) > 0 {
		host := "the lost host"
		if f.Spec.Reason == runtimev1alpha1.FenceReasonReleaseUnsure {
			host = "the host, which is alive,"
		}
		return failed(fmt.Sprintf("fenced %d volume(s) of pool %s, but %s may still write: %s. %s",
			len(reqs), r.pool, host, strings.Join(open, "; "), cellconn.ConfirmExclusion(f)))
	}
	return ctrl.Result{}, r.report(ctx, f, name, runtimev1alpha1.FenceEnforcerEnforced, "",
		fmt.Sprintf("fenced %d volume(s) of pool %s", len(reqs), r.pool))
}

// unfence asks the backend what still stands of f, for each of its volumes, and tells it
// what it may lift (UnfenceRequests). The answer is that of the volume of which most
// stands, and message names each of which something does. A volume that the backend does
// not have has nothing. A backend that refuses, or answers nothing it knows, may have
// something, so that Stands, and answered is false. A transient error is err.
func (r *fenceReconciler) unfence(ctx context.Context, f *runtimev1alpha1.Fence) (block runtimev1alpha1.FenceBlock, answered bool, message string, err error) {
	block, answered = runtimev1alpha1.FenceBlockLifted, true
	reqs := UnfenceRequests(f, r.pool)
	var left []string
	for _, req := range reqs {
		resp, err := eriCall(ctx, r.callTimeout, r.volumes.Unfence, req)
		if status.Code(err) == codes.NotFound {
			continue
		}
		said, what := resp.GetMessage(), fmt.Sprintf("ending its fence up to epoch %d", req.GetUpToEpoch())
		switch b := resp.GetBlock(); {
		case err != nil:
			if said = cellconn.FenceRefusal(f, what, err); said == "" && computelet.Classify(err) == computelet.Transient {
				return "", false, "", fmt.Errorf("volume %s: %s: %w", req.GetVolumeId(), what, err)
			}
			block, answered, said = runtimev1alpha1.FenceBlockStands, false, cmp.Or(said, what+": "+err.Error())
		case b == volumeruntimev1alpha1.FenceBlock_FENCE_BLOCK_LIFTED:
			continue
		case b == volumeruntimev1alpha1.FenceBlock_FENCE_BLOCK_ENDS_BY_ITSELF:
			if block == runtimev1alpha1.FenceBlockLifted {
				block = runtimev1alpha1.FenceBlockEndsByItself
			}
		case b == volumeruntimev1alpha1.FenceBlock_FENCE_BLOCK_STANDS:
			block = runtimev1alpha1.FenceBlockStands
		default:
			block, answered, said = runtimev1alpha1.FenceBlockStands, false, "the backend did not say what stands"
		}
		left = append(left, fmt.Sprintf("volume %s: %s", req.GetVolumeId(), said))
	}
	message = fmt.Sprintf("fenced %d volume(s) of pool %s", len(reqs), r.pool)
	if runtimev1alpha1.ForceLift(f) {
		message += "; an operator forced the end, so what is not listed here keeps no client on the old host from writing"
	}
	if len(left) > 0 {
		message += "; " + strings.Join(left, "; ")
	}
	return block, answered, message, nil
}

// report applies the volumeprovider's own entry of f's status, guarded by f's
// UID, under its own field manager: an apply removes what its manager owned
// and left out, and every volumeprovider shares FieldManager. It writes
// nothing when f already shows the entry; a Fence gone is done. The entry is
// about f as it was read, which its number says: an entry about an older spec
// counts for nobody, and the Fence's validation lets it replace no newer one. For
// a delegated Machine an entry other than Enforced is also conditional on f as it
// was read, because a later answer may be about a later delegation (M5 contracts,
// section 6). So is one that says that something stands, of any Machine: only Lifted is
// for good.
func (r *fenceReconciler) report(ctx context.Context, f *runtimev1alpha1.Fence, name string, phase runtimev1alpha1.FenceEnforcerPhase, block runtimev1alpha1.FenceBlock, message string) error {
	if e := runtimev1alpha1.EnforcerStatus(f, name); e != nil && e.Phase == phase && e.Block == block && e.Message == message && e.ObservedGeneration == f.Generation {
		return nil
	}
	entry := runtimeac.FenceEnforcerStatus().WithName(name).WithPhase(phase).WithMessage(message).WithObservedGeneration(f.Generation)
	if block != "" {
		entry.WithBlock(block)
	}
	obj := runtimeac.Fence(f.Name, f.Namespace).
		WithUID(f.UID).
		WithStatus(runtimeac.FenceStatus().WithEnforcers(entry))
	if f.Spec.AssignmentRef != nil && phase != runtimev1alpha1.FenceEnforcerEnforced ||
		block == runtimev1alpha1.FenceBlockStands || block == runtimev1alpha1.FenceBlockEndsByItself {
		obj.WithResourceVersion(f.ResourceVersion)
	}
	if err := r.Status().Apply(ctx, obj, client.FieldOwner(runtimev1alpha1.FenceEnforcerFieldManager(name)), client.ForceOwnership); err != nil {
		if applyutil.IsGone(err) {
			return nil
		}
		return fmt.Errorf("reporting the fence %s: %w", f.Name, err)
	}
	return nil
}

// options cap the wait after a failed call at the resync interval: what the Fence covers starts
// nowhere else before it is enforced, however long the backend was away.
func (r *fenceReconciler) options() controller.Options {
	return controller.Options{MaxConcurrentReconciles: fenceWorkers, RateLimiter: backoff.AtMost(r.resync)}
}

// SetupWithManager registers the reconciler. Fences are few; the cache holds
// them all, and Fences that do not name the pool are left alone.
func (r *fenceReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("volumeprovider-fence").
		For(&runtimev1alpha1.Fence{}).
		WithOptions(r.options()).
		Complete(r)
}
