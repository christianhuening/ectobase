// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"cmp"
	"fmt"
	"strings"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

// How a Fence ends, by the same rule in central and in a cell. It is completed first. From
// then on its enforcers say what still stands of it (FenceEnforcerStatus.Block), and lift that
// once they may. Its maker tells them that the host let go (HostHealthy), says for people what
// the Fence waits for (Lifted), and lets it go once nothing stands and nobody needs it.
// The epoch stays fenced: that is on record at each backend, not here.

// lifted is the condition Lifted of f, and says whether f may go as far as its enforcers are
// concerned: nothing of it stands. Once its Machine is gone (over), it is enough that what
// stands ends by itself, as nobody has to call for that: no deletion waits for a
// backend's clean-up.
func lifted(f *runtimev1alpha1.Fence, over bool) (c metav1.Condition, done bool) {
	c = metav1.Condition{Type: runtimev1alpha1.ConditionLifted, Status: metav1.ConditionFalse, ObservedGeneration: f.Generation}
	if !Complete(f) {
		waits, failed := Unenforced(f)
		for _, e := range failed {
			waits = append(waits, fmt.Sprintf("%s (failed: %s)", e.Name, e.Message))
		}
		c.Reason = runtimev1alpha1.ReasonNotEnforced
		c.Message = "the Fence is completed before anything of it is lifted, and waits for " + cmp.Or(strings.Join(waits, ", "), "its maker") + ". " + forceIt(f)
		return c, false
	}
	var stand, itself []string
	for _, name := range f.Spec.Enforcers {
		says := name + " has not said yet what stands"
		if e := runtimev1alpha1.EnforcerStatus(f, name); e != nil && e.Block != "" {
			says = fmt.Sprintf("%s: %s", name, e.Message)
		}
		switch runtimev1alpha1.BlockOf(f, name) {
		case runtimev1alpha1.FenceBlockLifted:
		case runtimev1alpha1.FenceBlockEndsByItself:
			itself = append(itself, says)
		default:
			stand = append(stand, says)
		}
	}
	switch {
	case len(stand) > 0:
		c.Reason, c.Message = runtimev1alpha1.ReasonStands, strings.Join(append(stand, itself...), "; ")+". "+wayOut(f)
	case len(itself) > 0:
		c.Reason, c.Message = runtimev1alpha1.ReasonEndsByItself, strings.Join(itself, "; ")+". The backend ends that by itself"
	default:
		c.Status, c.Reason, c.Message = metav1.ConditionTrue, runtimev1alpha1.ReasonLifted, "nothing stands at any backend but the highest fenced epoch"
	}
	return c, len(stand) == 0 && (over || len(itself) == 0)
}

// wayOut is what ends a block that stands, and what an operator can do.
func wayOut(f *runtimev1alpha1.Fence) string {
	switch {
	case runtimev1alpha1.ForceLift(f):
		return "The end is forced: what stands after that is for an operator to end at the backend, as it says"
	case runtimev1alpha1.HostLetGo(f):
		return "The host let go, so it is lifted next, or the backend says how an operator ends it. " + forceIt(f)
	}
	return fmt.Sprintf("It is lifted once the host has let go (%s). If the host is off, or was restarted since, an operator can annotate the Fence with %s=<evidence>, and delete it. %s",
		runtimev1alpha1.ConditionHostHealthy, runtimev1alpha1.AnnotationHostExclusionConfirmed, forceIt(f))
}

func forceIt(f *runtimev1alpha1.Fence) string {
	return fmt.Sprintf("To end it whatever the host does, an operator can annotate it with %s=%d, and delete it: a VM that still runs there can then write to volumes that another host uses, which destroys the data",
		runtimev1alpha1.AnnotationForceLift, f.Spec.Epoch)
}

// SetComplete completes f if every enforcer enforced it.
func SetComplete(f *runtimev1alpha1.Fence) {
	if missing, failed := Unenforced(f); len(missing)+len(failed) > 0 || Complete(f) {
		return
	}
	meta.SetStatusCondition(&f.Status.Conditions, metav1.Condition{Type: runtimev1alpha1.ConditionComplete, Status: metav1.ConditionTrue,
		Reason: runtimev1alpha1.ReasonEnforced, Message: "every enforcer enforced the fence", ObservedGeneration: f.Generation})
}

// EndFence puts on f the conditions that its maker writes: Complete, healthy (HostHealthy) and
// Lifted. It reports whether that changed f, and whether f may go (Lifted; over says
// that its Machine is gone).
func EndFence(f *runtimev1alpha1.Fence, healthy metav1.Condition, over bool) (changed, done bool) {
	before := f.DeepCopy().Status.Conditions
	SetComplete(f)
	meta.SetStatusCondition(&f.Status.Conditions, healthy)
	c, done := lifted(f, over)
	meta.SetStatusCondition(&f.Status.Conditions, c)
	return !apiequality.Semantic.DeepEqual(before, f.Status.Conditions), done
}

// EndedMessage says how f ended, and who forced it, if somebody did.
func EndedMessage(f *runtimev1alpha1.Fence) string {
	msg := fmt.Sprintf("the Fence %s of epoch %d (%s) has ended", f.Name, f.Spec.Epoch, f.Spec.Reason)
	switch {
	case runtimev1alpha1.ForceLift(f):
		return fmt.Sprintf("%s: %s forced it, whatever the host does", msg, cmp.Or(f.Annotations[runtimev1alpha1.AnnotationForceLiftBy], "an operator"))
	case !f.DeletionTimestamp.IsZero() && runtimev1alpha1.HostExclusionConfirmed(f) && !runtimev1alpha1.HostLetGo(f):
		return msg + ": an operator confirmed that the host is off or was restarted, and deleted it"
	}
	return msg + ": nothing stands of it but the highest fenced epoch, or it ends by itself"
}
