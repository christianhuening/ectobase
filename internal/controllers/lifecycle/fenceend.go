// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package lifecycle

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	apiequality "k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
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
// backend's clean-up. needed says until when something else goes by f, if anything does.
func lifted(f *runtimev1alpha1.Fence, over bool, needed string) (c metav1.Condition, done bool) {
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
	if done = len(stand) == 0 && (over || len(itself) == 0); done && needed != "" {
		c.Message += ". The Fence stays on record until " + needed
		done = false
	}
	return c, done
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

// nameCells has a Fence name the cells of the assignments as, by the labels that it returns, and
// for each cell the host that it reported last, by the annotations.
func nameCells(as ...*runtimev1alpha1.MachineInstance) (labels, annotations map[string]string) {
	labels, annotations = map[string]string{}, map[string]string{}
	for _, a := range as {
		ref := a.Spec.CellRef
		if ref == nil {
			continue
		}
		labels[runtimev1alpha1.FenceCellLabel(ref.Name)] = string(ref.UID)
		h := a.Status.HostRef
		if e := a.Status.Execution; e != nil && e.HostRef != nil {
			h = e.HostRef
		}
		if h != nil {
			annotations[runtimev1alpha1.FenceHostAnnotationPrefix+ref.Name] = h.Name + "/" + string(h.UID)
		}
	}
	return labels, annotations
}

// hostHealthy is the condition HostHealthy of central's Fence f. Central does not know what a
// host has. So each cell that f names has to say that nothing is left there (FenceStatus.Cells).
func (r *Reconciler) hostHealthy(ctx context.Context, f *runtimev1alpha1.Fence) (metav1.Condition, error) {
	c := metav1.Condition{Type: runtimev1alpha1.ConditionHostHealthy, Status: metav1.ConditionTrue, ObservedGeneration: f.Generation,
		Reason: runtimev1alpha1.ReasonHostLetGo, Message: "no cell ever had it"}
	var said []string
	for _, ref := range runtimev1alpha1.FenceCells(f) {
		if runtimev1alpha1.CellLetGo(f, ref) {
			said = append(said, ref.Name)
			c.Message = fmt.Sprintf("nothing is left of epoch %d in cell %s", f.Spec.Epoch, strings.Join(said, " and "))
			continue
		}
		cell := &computev1alpha1.ComputeCell{}
		if err := r.Get(ctx, client.ObjectKey{Name: ref.Name}, cell); client.IgnoreNotFound(err) != nil {
			return c, fmt.Errorf("reading the cell %s of the fence %s: %w", ref.Name, f.Name, err)
		} else if err != nil || cell.UID != ref.UID {
			c.Status, c.Reason, c.Message = metav1.ConditionUnknown, runtimev1alpha1.ReasonCellSilent, fmt.Sprintf("cell %s was deleted, and did not say that nothing is left there", ref.Name)
			return c, nil
		}
		name, uid := runtimev1alpha1.FenceHost(f, ref.Name)
		of := func(h computev1alpha1.CellHost) bool { return h.Name == name && h.UID == uid }
		switch i := slices.IndexFunc(cell.Status.Hosts, of); {
		case !connected(cell):
			c.Status, c.Reason, c.Message = metav1.ConditionUnknown, runtimev1alpha1.ReasonCellSilent, fmt.Sprintf("cell %s is not connected, and did not say that nothing is left there", ref.Name)
		case i >= 0 && cell.Status.Hosts[i].Lost:
			c.Status, c.Reason, c.Message = metav1.ConditionFalse, runtimev1alpha1.ReasonHostStillLost, fmt.Sprintf("host %s of cell %s is lost", name, ref.Name)
		case i < 0 && name != "":
			c.Status, c.Reason, c.Message = metav1.ConditionFalse, runtimev1alpha1.ReasonHostDeleted, fmt.Sprintf("host %s of cell %s was deleted, and did not say that it let go", name, ref.Name)
		default:
			c.Status, c.Reason, c.Message = metav1.ConditionFalse, runtimev1alpha1.ReasonHostHolds,
				fmt.Sprintf("cell %s has not said that nothing is left there. It says so once the Fence is Complete and each host let go", ref.Name)
		}
		return c, nil
	}
	return c, nil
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
// that its Machine is gone, and needed until when its maker needs f, "" if not at all).
func EndFence(f *runtimev1alpha1.Fence, healthy metav1.Condition, over bool, needed string) (changed, done bool) {
	before := f.DeepCopy().Status.Conditions
	SetComplete(f)
	meta.SetStatusCondition(&f.Status.Conditions, healthy)
	c, done := lifted(f, over, needed)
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
