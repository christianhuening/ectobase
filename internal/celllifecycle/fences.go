// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package celllifecycle

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/binding"
	"github.com/ectobase/ectobase/internal/controllers/lifecycle"
	"github.com/ectobase/ectobase/internal/hosteligibility"
	"github.com/ectobase/ectobase/internal/index"
)

// endFences takes the Fences of the cell to their end (lifecycle.EndFence). The epochs stay
// cut off. A Fence may outlive its assignment: the end of a Machine waits for none.
func (r *Reconciler) endFences(ctx context.Context, s *state) (bool, error) {
	wrote := false
	var errs []error
	for _, f := range s.fences {
		next, err := r.endFence(ctx, s, f.DeepCopy())
		wrote = wrote || next.wrote
		errs = append(errs, err)
	}
	return wrote, errors.Join(errs...)
}

func (r *Reconciler) endFence(ctx context.Context, s *state, f *runtimev1alpha1.Fence) (outcome, error) {
	healthy, err := r.hostHealthy(ctx, s, f)
	if err != nil {
		return waits, err
	}
	// The Fence of a host whose Host was deleted waits for more: it is the last to know that
	// this host never said that it let go, which central must not take for the opposite
	// (broker.FenceReporter).
	over := !s.mine(f.Spec.AssignmentRef.UID) && healthy.Reason != runtimev1alpha1.ReasonHostDeleted
	changed, ended := lifecycle.EndFence(f, healthy, over, s.needs(f))
	switch {
	case !ended:
		if !changed {
			return waits, nil
		}
		return done(r.Status().Update(ctx, f), "saying how far the fence "+f.Name+" is")
	case controllerutil.ContainsFinalizer(f, lifecycle.FinalizerRelease):
		next, err := r.drop(ctx, f, lifecycle.FinalizerRelease)
		if err == nil && next.wrote {
			ctrl.LoggerFrom(ctx).Info(lifecycle.EndedMessage(f)) // a cell serves no Events
		}
		return next, err
	case f.DeletionTimestamp.IsZero():
		return done(r.delete(ctx, f), "deleting the fence "+f.Name)
	}
	return waits, nil
}

// needs says until when something in the cell still goes by f, "" for nothing. A grant that
// it covers is left, which its provider lets go on that word, and hostwatch in the place of a
// host whose Host is gone; or the Machine did not get past its epoch.
func (s *state) needs(f *runtimev1alpha1.Fence) string {
	of := f.Spec.AssignmentRef.UID
	var held []string
	for _, g := range s.grants {
		switch {
		case g.ref.UID != of || !lifecycle.Covers(f, g.Object):
		case g.has(runtimev1alpha1.FinalizerComputelet):
			held = append(held, fmt.Sprintf("host %s let go of the %s. If that host never comes back, delete its Host", g.GetLabels()[runtimev1alpha1.LabelHost], g.what()))
		default:
			held = append(held, "the provider let go of the "+g.what())
		}
	}
	if len(held) > 0 {
		return slices.Min(held) // the same one in each pass
	}
	if s.mine(of) && (s.record() == nil || f.Spec.Epoch >= s.record().Epoch || s.current() == nil) {
		return "the Machine runs at a later epoch"
	}
	return ""
}

// hostHealthy is the condition HostHealthy of f. The host lets go of the execution of that
// epoch, and of each grant, by taking its own finalizer off. The cell does that in its
// place only for a Host that is gone (hostwatch.releaseCopies), so the Host is read after
// them: if it is still there, the host itself let go.
func (r *Reconciler) hostHealthy(ctx context.Context, s *state, f *runtimev1alpha1.Fence) (metav1.Condition, error) {
	c := metav1.Condition{Type: runtimev1alpha1.ConditionHostHealthy, Status: metav1.ConditionFalse, ObservedGeneration: f.Generation}
	name, uid := f.Labels[runtimev1alpha1.LabelHost], types.UID(f.Annotations[runtimev1alpha1.AnnotationHostUID])
	if name != "" {
		h := &runtimev1alpha1.Host{}
		switch err := r.APIReader.Get(ctx, client.ObjectKey{Name: name}, h); {
		case apierrors.IsNotFound(err), err == nil && h.UID != uid:
			c.Reason, c.Message = runtimev1alpha1.ReasonHostDeleted, fmt.Sprintf("the Host %s (%s) was deleted, so it never says that it let go", name, uid)
			return c, nil
		case err != nil:
			return c, fmt.Errorf("reading the host %s of the fence %s: %w", name, f.Name, err)
		case hosteligibility.Lost(h):
			c.Reason, c.Message = runtimev1alpha1.ReasonHostStillLost, fmt.Sprintf("host %s is lost", name)
			return c, nil
		}
	}
	who := "host " + name + " is there, and has"
	if name == "" {
		who = "no host ever had it, and the cell has"
	}
	if left := s.heldOf(f); len(left) > 0 {
		c.Reason, c.Message = runtimev1alpha1.ReasonHostHolds, fmt.Sprintf("%s not let go of %s yet", who, strings.Join(left, ", "))
		return c, nil
	}
	c.Status, c.Reason, c.Message = metav1.ConditionTrue, runtimev1alpha1.ReasonHostLetGo, fmt.Sprintf("%s nothing left of epoch %d", who, f.Spec.Epoch)
	return c, nil
}

// heldOf is what a host has of the epoch of f.
func (s *state) heldOf(f *runtimev1alpha1.Fence) []string {
	var held []string
	for _, x := range s.executions {
		if x.Spec.AssignmentRef.UID == f.Spec.AssignmentRef.UID && x.Spec.Epoch == f.Spec.Epoch && (binding.Holds(x) || x.Spec.HostRef != nil) {
			held = append(held, "the execution "+x.Name)
		}
	}
	for _, g := range s.grants {
		if g.ref.UID == f.Spec.AssignmentRef.UID && g.GetLabels()[runtimev1alpha1.LabelEpoch] == f.Labels[runtimev1alpha1.LabelEpoch] && g.has(runtimev1alpha1.FinalizerComputelet) {
			held = append(held, g.what())
		}
	}
	return held
}

// ofHost are the assignments that a change of host may matter to: all that the cell has, and
// those of the Fences for that host, which may be gone already.
func (r *Reconciler) ofHost(ctx context.Context, host client.Object) []reconcile.Request {
	out := r.assignments(ctx, host)
	fences := &runtimev1alpha1.FenceList{}
	if err := r.List(ctx, fences, index.Host.Is(host.GetName())); err != nil {
		ctrl.LoggerFrom(ctx).Error(err, "listing the fences for a host")
		return out
	}
	for i := range fences.Items {
		if name := assignmentOf(&fences.Items[i]); name != "" {
			out = append(out, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: fences.Items[i].Namespace, Name: name}})
		}
	}
	return out
}
