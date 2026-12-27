// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package allocadmission

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apiserver/pkg/admission"
	"k8s.io/klog/v2"

	runtimeapi "github.com/ectobase/ectobase/api/runtime"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

// HostGrant is a grant copy whose host label names a host.
type HostGrant struct {
	Kind          string
	Object        metav1.Object
	AssignmentRef *runtimeapi.AssignmentReference
	Epoch         int64
}

// HostGrants are nets and vols.
func HostGrants(nets []runtimeapi.NetworkAttachment, vols []runtimeapi.VolumeAttachment) []HostGrant {
	out := make([]HostGrant, 0, len(nets)+len(vols))
	for i := range vols {
		out = append(out, HostGrant{"VolumeAttachment", &vols[i], assignment(vols[i].Spec.AssignmentRef), vols[i].Spec.Epoch})
	}
	for i := range nets {
		out = append(out, HostGrant{"NetworkAttachment", &nets[i], assignment(nets[i].Spec.AssignmentRef), nets[i].Spec.Epoch})
	}
	return out
}

func assignment(ref *runtimeapi.GrantAssignmentReference) *runtimeapi.AssignmentReference {
	if ref == nil {
		return nil
	}
	return &runtimeapi.AssignmentReference{Name: ref.Name, UID: ref.UID}
}

// hostDelete refuses the deletion of the Host h while something depends on it. h alone has
// the addresses by which a Fence cuts it off, and its deletion takes its word on what it
// holds away for good.
//
//   - A host that works is drained first. Nothing is bound to a draining Host (bind), and
//     until its instance is bound a reservation is on record, so whatever could still come
//     is seen here.
//   - A Lost host cannot let go of anything, and what it has stays bound to it until the Host
//     is gone. So only what is not cut off yet counts (over).
//   - A Fence counts until nothing stands of it. It may wait for the deletion after that
//     (celllifecycle, needs).
//
// An operator can force it (AnnotationForceDelete). The deletion is decided for h as
// it is stored: any write to h in between has this asked again.
func (p *Plugin) hostDelete(ctx context.Context, a admission.Attributes, h *runtimeapi.Host) error {
	left, err := p.dependents(ctx, h)
	if err != nil {
		left = []string{err.Error()}
	}
	if len(left) == 0 {
		return nil
	}
	if h.UID != "" && h.Annotations[runtimev1alpha1.AnnotationForceDelete] == string(h.UID) && isAdmin(a.GetUserInfo()) {
		klog.FromContext(ctx).Info("the deletion of a Host is forced", "host", h.Name, "uid", h.UID, "by", a.GetUserInfo().GetName(), "although", strings.Join(left, "; "))
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("something still depends on host %s: %s. If the machine is off for good and this cannot wait, annotate the Host with %s=%s, and delete it: "+
		"a Fence that is made after that knows no address of the host, and may wait for an operator's word that it is off",
		h.Name, strings.Join(left, "; "), runtimev1alpha1.AnnotationForceDelete, h.UID)
}

// dependents says what depends on h, one of each kind, and what to do about it.
func (p *Plugin) dependents(ctx context.Context, h *runtimeapi.Host) ([]string, error) {
	lost := meta.IsStatusConditionTrue(h.Status.Conditions, conditionLost)
	if !lost && !h.Spec.Drain {
		return []string{"it is in service: set spec.drain, wait until it is " + runtimev1alpha1.ConditionDrained + ", and shut the machine down"}, nil
	}
	if p.o.GrantsOnHost == nil || p.o.FencesOnHost == nil {
		return nil, errReaders
	}
	self := runtimeapi.HostReference{Name: h.Name, UID: h.UID}
	then := "wait until it is " + runtimev1alpha1.ConditionDrained
	if lost {
		then = "the host is lost, so wait until that is cut off"
	}
	var left []string

	rec, err := p.record(ctx, h.Name)
	if err != nil {
		return nil, err
	}
	if rec != nil && rec.Spec.HostUID == h.UID {
		if i := slices.IndexFunc(rec.Spec.Entries, func(e runtimeapi.AllocationEntry) bool { return e.State == runtimeapi.AllocationReserved }); i >= 0 {
			e := rec.Spec.Entries[i].Instance
			left = append(left, fmt.Sprintf("a place is reserved for the instance %s/%s (wait until it is bound, or goes elsewhere)", e.Namespace, e.Name))
		}
	}

	insts, err := p.instancesOnHost(ctx, h.Name)
	if err != nil {
		return nil, err
	}
	seen := map[types.UID]bool{} // the instances of h, whose grants go by them
	named := false
	for i := range insts {
		inst := &insts[i]
		if !recorded(inst).SameHost(self) {
			continue
		}
		seen[inst.UID] = true
		if named {
			continue
		}
		over := false
		if lost {
			if over, err = p.over(ctx, inst); err != nil {
				return nil, err
			}
		}
		if !over {
			named = true
			left = append(left, fmt.Sprintf("the instance %s/%s of the Machine %s is on it (%s)", inst.Namespace, inst.Name, inst.Spec.MachineRef.Name, then))
		}
	}

	grants, err := p.o.GrantsOnHost(ctx, h.Name)
	if err != nil {
		return nil, readFailed("the grants of host "+h.Name, err)
	}
	kinds := map[string]bool{} // those that left names one of
	for _, g := range grants {
		if kinds[g.Kind] || !slices.Contains(g.Object.GetFinalizers(), finalizerComputelet) || !recorded(g.Object).SameHost(self) {
			continue
		}
		if lost {
			if owner := metav1.GetControllerOfNoCopy(g.Object); owner != nil && seen[owner.UID] {
				continue // cut off with its instance, or not over as that is not
			}
			over, err := p.cutOff(ctx, g.Object.GetNamespace(), g.AssignmentRef, g.Epoch)
			if err != nil {
				return nil, err
			}
			if over {
				continue
			}
		}
		kinds[g.Kind] = true
		left = append(left, fmt.Sprintf("it holds the %s %s/%s (%s)", g.Kind, g.Object.GetNamespace(), g.Object.GetName(), then))
	}

	fences, err := p.o.FencesOnHost(ctx, h.Name)
	if err != nil {
		return nil, readFailed("the Fences of host "+h.Name, err)
	}
	for i := range fences {
		if f := &fences[i]; recorded(f).SameHost(self) && stands(f) {
			left = append(left, fmt.Sprintf("the Fence %s/%s is not over (its condition %s says what it waits for)", f.Namespace, f.Name, runtimev1alpha1.ConditionLifted))
			break
		}
	}
	return left, nil
}

// stands: f is not Complete, or a backend still blocks something for it that does not end by
// itself. Its maker says so in the condition Lifted (lifecycle.EndFence).
func stands(f *runtimeapi.Fence) bool {
	c := meta.FindStatusCondition(f.Status.Conditions, runtimev1alpha1.ConditionLifted)
	return c == nil || c.Status != metav1.ConditionTrue && c.Reason != runtimev1alpha1.ReasonEndsByItself
}

// over: inst, on a host that is Lost, needs no cutting off any more, or never did. A
// reservation never runs. A target of a live migration that is being deleted is one that the
// Machine did not go to, so it never got the right to write.
func (p *Plugin) over(ctx context.Context, inst *runtimeapi.MachineInstance) (bool, error) {
	switch {
	case inst.Spec.Role == runtimeapi.RoleReservation:
		return true, nil
	case inst.Spec.Role == runtimeapi.RoleMigrationTarget && inst.DeletionTimestamp != nil:
		return true, nil
	}
	return p.cutOff(ctx, inst.Namespace, inst.Spec.AssignmentRef, inst.Spec.Epoch)
}

// cutOff: what a lost host has of epoch of the assignment ref is cut off at every backend. The
// Machine is at a later epoch, for which the cell asked for that (delegation, advance), or the
// epoch's Fence is Complete, or central ended the whole range (Revoked). An assignment
// that is not there says nothing: the cell may have been restored without it.
func (p *Plugin) cutOff(ctx context.Context, namespace string, ref *runtimeapi.AssignmentReference, epoch int64) (bool, error) {
	if ref == nil {
		return false, nil
	}
	asg, err := p.instance(ctx, namespace, ref.Name)
	if err != nil {
		return false, err
	}
	if asg == nil || asg.Labels[runtimeapi.LabelCentralUID] != string(ref.UID) {
		return false, nil
	}
	if e := asg.Status.Execution; e != nil && e.Epoch > epoch {
		return true, nil
	}
	if d := asg.Status.Delegation; d != nil && d.Phase == runtimeapi.DelegationPhaseRevoked {
		return true, nil
	}
	if p.o.Fence == nil {
		return false, errors.New("the cell cannot read Fences")
	}
	f, err := p.o.Fence(ctx, namespace, runtimeapi.FenceName(asg.Spec.MachineRef, epoch))
	if err != nil {
		return false, readFailed("the Fence of epoch "+fmt.Sprint(epoch)+" of "+asg.Name, err)
	}
	return f != nil && f.Spec.AssignmentRef != nil && f.Spec.AssignmentRef.UID == ref.UID && f.Spec.Epoch == epoch &&
		meta.IsStatusConditionTrue(f.Status.Conditions, runtimev1alpha1.ConditionComplete), nil
}
