// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package celllifecycle

import (
	"slices"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
)

// fenceOf6 is the Fence of web.e6, whose host h was lost, with what its volume's provider
// says stands of it; "" for a Fence that is not enforced yet.
func fenceOf6(block runtimev1alpha1.FenceBlock) *runtimev1alpha1.Fence {
	a := assignment(6)
	a.Status.Execution.FenceReason, a.Status.Execution.HostRef = runtimev1alpha1.FenceReasonHostLost, execution(6).Spec.HostRef
	f := (&state{asg: a}).fenceFor([]string{"192.0.2.1"})
	f.UID, f.Generation, f.OwnerReferences = "uid-fence", 1, nil
	if block != "" {
		f.Status.Enforcers = []runtimev1alpha1.FenceEnforcerStatus{{Name: "volumepool/ssd", Phase: runtimev1alpha1.FenceEnforcerEnforced, Block: block, Message: "a block", ObservedGeneration: 1}}
	}
	return f
}

// fenceAfter is f after a pass, nil if it is gone, and the result of the pass.
func fenceAfter(t *testing.T, r *Reconciler, f *runtimev1alpha1.Fence) *runtimev1alpha1.Fence {
	t.Helper()
	if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Namespace: "ns", Name: "web.e5"}}); err != nil {
		t.Fatal(err)
	}
	got := &runtimev1alpha1.Fence{}
	switch err := r.Get(t.Context(), client.ObjectKeyFromObject(f), got); {
	case apierrors.IsNotFound(err):
		return nil
	case err != nil:
		t.Fatal(err)
	}
	return got
}

// TestWhetherTheHostLetGo: a host let go once it is there and has nothing of the epoch, by
// its own word. The cell stands in for a Host that is gone, which is no word of the host.
func TestWhetherTheHostLetGo(t *testing.T) {
	held := func(obj client.Object) client.Object {
		obj.SetFinalizers(append(obj.GetFinalizers(), runtimev1alpha1.FinalizerComputelet))
		return obj
	}
	back := host(false)
	again := host(false)
	again.UID = "uid-h2"
	for name, tc := range map[string]struct {
		objs   []client.Object
		want   metav1.ConditionStatus
		reason string
		says   string
		noHost bool // the epoch never had one
	}{
		"no host ever had it":               {nil, metav1.ConditionTrue, runtimev1alpha1.ReasonHostLetGo, "no host ever had it, and the cell has nothing left of epoch 6", true},
		"it is lost":                        {[]client.Object{host(true)}, metav1.ConditionFalse, runtimev1alpha1.ReasonHostStillLost, "h", false},
		"it is lost, and has something":     {[]client.Object{host(true), held(execution(6))}, metav1.ConditionFalse, runtimev1alpha1.ReasonHostStillLost, "h", false},
		"it is back, and has the VM":        {[]client.Object{back, held(execution(6))}, metav1.ConditionFalse, runtimev1alpha1.ReasonHostHolds, "web.e6", false},
		"it is back, and has a volume":      {[]client.Object{back, held(executionGrant(6, "base"))}, metav1.ConditionFalse, runtimev1alpha1.ReasonHostHolds, "volume", false},
		"a grant that it let go of":         {[]client.Object{back, executionGrant(6, "base")}, metav1.ConditionTrue, runtimev1alpha1.ReasonHostLetGo, "epoch 6", false},
		"it has the next epoch":             {[]client.Object{back, held(execution(7))}, metav1.ConditionTrue, runtimev1alpha1.ReasonHostLetGo, "epoch 6", false},
		"it has nothing":                    {[]client.Object{back}, metav1.ConditionTrue, runtimev1alpha1.ReasonHostLetGo, "epoch 6", false},
		"the Host is gone":                  {nil, metav1.ConditionFalse, runtimev1alpha1.ReasonHostDeleted, "deleted", false},
		"there is another Host of the name": {[]client.Object{again}, metav1.ConditionFalse, runtimev1alpha1.ReasonHostDeleted, "deleted", false},
	} {
		t.Run(name, func(t *testing.T) {
			f := fenceOf6(runtimev1alpha1.FenceBlockStands)
			if tc.noHost {
				delete(f.Labels, runtimev1alpha1.LabelHost)
				delete(f.Annotations, runtimev1alpha1.AnnotationHostUID)
			}
			for i, o := range tc.objs {
				tc.objs[i] = o.DeepCopyObject().(client.Object)
			}
			r := reconciler(append(tc.objs, assignment(7), base(), f)...)
			got := fenceAfter(t, r, f)
			c := meta.FindStatusCondition(got.Status.Conditions, runtimev1alpha1.ConditionHostHealthy)
			if c == nil || c.Status != tc.want || strings.Contains(c.Message, "host  ") || c.Reason != tc.reason || !strings.Contains(c.Message, tc.says) {
				t.Fatalf("HostHealthy %+v, want %s %s with %q", c, tc.want, tc.reason, tc.says)
			}
			if runtimev1alpha1.HostLetGo(got) != (tc.want == metav1.ConditionTrue) {
				t.Error("the providers read it otherwise")
			}
		})
	}
}

// TestWhenAFenceEnds: once nothing of it stands. If the assignment is over, what ends by
// itself is enough. As long as a grant goes by it, or the Machine did not get past its epoch, it stays.
func TestWhenAFenceEnds(t *testing.T) {
	const stands, itself, lifted = runtimev1alpha1.FenceBlockStands, runtimev1alpha1.FenceBlockEndsByItself, runtimev1alpha1.FenceBlockLifted
	past := []client.Object{assignment(7), base(), execution(7), executionGrant(7, "base"), host(false)}
	over := []client.Object{host(false)}
	earlier := assignment(7)
	earlier.Labels[runtimev1alpha1.LabelCentralUID] = "later"
	earlier.Status.Execution = nil
	covered := executionGrant(6, "base")
	covered.Finalizers = append(covered.Finalizers, runtimev1alpha1.FinalizerComputelet)
	let := executionGrant(6, "base")
	let.Finalizers = append(let.Finalizers, runtimev1alpha1.FinalizerNetworkProvider)
	old := executionGrant(6, "base")
	old.Name, old.UID, old.Spec.Epoch = "web.e5x.disk", "uid-old", 7
	old.Labels[runtimev1alpha1.LabelEpoch] = "5"
	old.Finalizers = append(old.Finalizers, runtimev1alpha1.FinalizerComputelet)
	for _, g := range []*runtimev1alpha1.VolumeAttachment{covered, let, old} {
		g.Spec.VolumeRef.Name, g.Labels[runtimev1alpha1.LabelHost] = "disk", "h"
	}
	for name, tc := range map[string]struct {
		objs   []client.Object
		block  runtimev1alpha1.FenceBlock
		ends   bool
		lifted metav1.ConditionStatus
		reason string
		says   string
	}{
		"lifted":                                   {objs: past, block: lifted, ends: true},
		"it ends by itself":                        {objs: past, block: itself, lifted: metav1.ConditionFalse, reason: runtimev1alpha1.ReasonEndsByItself},
		"it stands":                                {objs: past, block: stands, lifted: metav1.ConditionFalse, reason: runtimev1alpha1.ReasonStands},
		"nobody enforced it":                       {objs: past, lifted: metav1.ConditionFalse, reason: runtimev1alpha1.ReasonNotEnforced},
		"a host has a grant of it":                 {objs: append(slices.Clone(past), covered), block: lifted, lifted: metav1.ConditionTrue, reason: runtimev1alpha1.ReasonLifted, says: "until host h let go of the volume disk. If that host never comes back, delete its Host"},
		"a host has an earlier grant it covers":    {objs: append(slices.Clone(past), old), block: lifted, lifted: metav1.ConditionTrue, reason: runtimev1alpha1.ReasonLifted, says: "until host h let go"},
		"its provider has a grant of it":           {objs: append(slices.Clone(past), let), block: lifted, lifted: metav1.ConditionTrue, reason: runtimev1alpha1.ReasonLifted, says: "until the provider let go of the volume disk"},
		"lifted, and the assignment is gone":       {objs: over, block: lifted, ends: true},
		"it ends by itself, the assignment gone":   {objs: over, block: itself, ends: true},
		"it ends by itself, its Host deleted too":  {block: itself, lifted: metav1.ConditionFalse, reason: runtimev1alpha1.ReasonEndsByItself},
		"lifted, and its Host deleted too":         {block: lifted, ends: true},
		"it stands, and the assignment is gone":    {objs: over, block: stands, lifted: metav1.ConditionFalse, reason: runtimev1alpha1.ReasonStands},
		"not enforced, and the assignment is gone": {objs: over, lifted: metav1.ConditionFalse, reason: runtimev1alpha1.ReasonNotEnforced},
		"it ends by itself, of an earlier one":     {objs: []client.Object{host(false), earlier}, block: itself, ends: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := fenceOf6(tc.block)
			objs := []client.Object{f}
			for _, o := range tc.objs {
				objs = append(objs, o.DeepCopyObject().(client.Object))
			}
			r := reconciler(objs...)
			got := fenceAfter(t, r, f)
			if got == nil || tc.ends {
				if (got == nil) != tc.ends {
					t.Fatalf("fence %+v, want it gone: %v", got, tc.ends)
				}
				return
			}
			c := meta.FindStatusCondition(got.Status.Conditions, runtimev1alpha1.ConditionLifted)
			if c == nil || c.Status != tc.lifted || c.Reason != tc.reason || !strings.Contains(c.Message, tc.says) {
				t.Fatalf("Lifted %+v, want %s %s with %q", c, tc.lifted, tc.reason, tc.says)
			}
			if complete := meta.IsStatusConditionTrue(got.Status.Conditions, runtimev1alpha1.ConditionComplete); complete != (tc.block != "") {
				t.Errorf("Complete %v", complete)
			}
			if again := fenceAfter(t, r, f); again.ResourceVersion != got.ResourceVersion {
				t.Error("it is written again though nothing changed")
			}
		})
	}
}

// TestAFenceStaysUntilTheNextExecutionIsThere: the cell admits that one only with the Fence.
func TestAFenceStaysUntilTheNextExecutionIsThere(t *testing.T) {
	f := fenceOf6(runtimev1alpha1.FenceBlockLifted)
	for epoch, want := range map[int64]bool{6: true, 7: false} {
		s := &state{asg: assignment(epoch), executions: []*runtimev1alpha1.MachineInstance{execution(epoch)}}
		if got := s.needs(f) != ""; got != want {
			t.Errorf("at epoch %d: needed %v, want %v", epoch, got, want)
		}
		if s.executions = nil; s.needs(f) == "" {
			t.Errorf("at epoch %d without its execution: not needed", epoch)
		}
	}
}

// TestTheEndOfAMachineWaitsForNoFence: the copy goes, and the Fence that stands stays behind
// and is still looked after when its host comes back.
func TestTheEndOfAMachineWaitsForNoFence(t *testing.T) {
	a := assignment(7)
	now := metav1.Now()
	a.DeletionTimestamp, a.Status.Execution.Subjects = &now, nil
	f := fenceOf6(runtimev1alpha1.FenceBlockStands)
	r := reconciler(a, f, host(true))
	got := fenceAfter(t, r, f)
	if err := r.Get(t.Context(), client.ObjectKeyFromObject(a), &runtimev1alpha1.MachineInstance{}); !apierrors.IsNotFound(err) {
		t.Fatalf("the copy: %v, want it gone", err)
	}
	if got == nil {
		t.Fatal("the Fence is gone, and its block stands")
	}
	reqs := r.ofHost(t.Context(), host(false))
	if len(reqs) != 1 || reqs[0].Name != "web.e5" {
		t.Fatalf("a change of its host reaches %v, want web.e5", reqs)
	}
}

// TestAFenceSaysWhatAnOperatorCanDo: as long as it waits, with what it takes.
func TestAFenceSaysWhatAnOperatorCanDo(t *testing.T) {
	for name, tc := range map[string]struct {
		block  runtimev1alpha1.FenceBlock
		change func(*runtimev1alpha1.Fence)
		host   bool // lost
		says   []string
		not    string
	}{
		"its host is lost": {runtimev1alpha1.FenceBlockStands, func(*runtimev1alpha1.Fence) {}, true,
			[]string{"volumepool/ssd: a block", "host-exclusion-confirmed=<evidence>", "force-lift=6"}, ""},
		"its host let go": {runtimev1alpha1.FenceBlockStands, func(*runtimev1alpha1.Fence) {}, false, []string{"a block", "force-lift=6"}, "host-exclusion-confirmed"},
		"it is forced": {runtimev1alpha1.FenceBlockStands, func(f *runtimev1alpha1.Fence) {
			now := metav1.Now()
			f.DeletionTimestamp, f.Annotations[runtimev1alpha1.AnnotationForceLift] = &now, "6"
		}, true, []string{"a block", "at the backend, as it says"}, "force-lift"},
		"nobody enforced it": {"", func(*runtimev1alpha1.Fence) {}, true, []string{"waits for volumepool/ssd", "force-lift=6"}, "host-exclusion-confirmed"},
	} {
		t.Run(name, func(t *testing.T) {
			f := fenceOf6(tc.block)
			tc.change(f)
			c := meta.FindStatusCondition(fenceAfter(t, reconciler(assignment(7), base(), host(tc.host), f), f).Status.Conditions, runtimev1alpha1.ConditionLifted)
			for _, want := range tc.says {
				if !strings.Contains(c.Message, want) {
					t.Errorf("%q does not say %q", c.Message, want)
				}
			}
			if tc.not != "" && strings.Contains(c.Message, tc.not) {
				t.Errorf("%q says %q", c.Message, tc.not)
			}
		})
	}
}
