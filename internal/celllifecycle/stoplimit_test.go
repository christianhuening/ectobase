// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package celllifecycle

import (
	"strings"
	"testing"
	"time"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/controllers/lifecycle"
)

const stopLimit = 10 * time.Minute

// stubborn is web's execution 6 on the drained host h, which was told to stop it and does not.
func stubborn() *runtimev1alpha1.MachineInstance {
	x := drained()
	x.Finalizers, x.Spec.Power = []string{runtimev1alpha1.FinalizerComputelet}, runtimev1alpha1.PowerOff
	return x
}

// stopTimeIsOver has the time of the stop that r waits for run out.
func stopTimeIsOver(t *testing.T, r *Reconciler) {
	t.Helper()
	key := client.ObjectKey{Namespace: "ns", Name: "web.e5"}
	o, ok := r.stopping[key]
	if !ok {
		t.Fatal("no stop is waited for")
	}
	o.since = o.since.Add(-stopLimit)
	r.stopping[key] = o
}

func readStateOf(t *testing.T, r *Reconciler) *state {
	t.Helper()
	s, err := r.read(t.Context(), client.ObjectKey{Namespace: "ns", Name: "web.e5"})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A host that is alive has ReleaseTimeout to stop a VM whose epoch is to end, whatever ends it.
// Then the epoch is cut off, and nothing of the next one is made before the Fence is Complete.
// A VM that its user only powered off keeps its epoch.
func TestAHostThatDoesNotStopItsVMInTime(t *testing.T) {
	ends := func(a, _ *runtimev1alpha1.MachineInstance) {
		a.Status.Delegation.Phase = runtimev1alpha1.DelegationPhaseRevoking
	}
	undrained := func(_, x *runtimev1alpha1.MachineInstance) { x.Status.Conditions = x.Status.Conditions[1:] }
	for name, tt := range map[string]struct {
		change  func(a, x *runtimev1alpha1.MachineInstance)
		release runtimev1alpha1.ExecutionEndReason
		// stays: the epoch is not cut off, and overdue is whether that is said.
		stays, overdue bool
		noLimit        bool
	}{
		"its host is drained":          {release: runtimev1alpha1.ExecutionMigration},
		"the Machine moves to a cell":  {change: ends},
		"the Machine is deleted":       {change: func(a, _ *runtimev1alpha1.MachineInstance) { now := metav1.Now(); a.DeletionTimestamp = &now }},
		"only central ends the epoch":  {change: func(a, x *runtimev1alpha1.MachineInstance) { ends(a, x); a.Status.Execution.LastEpoch = last }, stays: true},
		"there is no limit":            {stays: true, noLimit: true},
		"its user powered it off":      {change: func(a, x *runtimev1alpha1.MachineInstance) { undrained(a, x); a.Spec.Power = runtimev1alpha1.PowerOff }, stays: true, overdue: true},
		"and the drain finds no place": {change: func(a, _ *runtimev1alpha1.MachineInstance) { saysNoPlace(a); a.Spec.Power = runtimev1alpha1.PowerOff }, stays: true, overdue: true},
		"and it is deleted then": {change: func(a, x *runtimev1alpha1.MachineInstance) {
			undrained(a, x)
			a.Spec.Power = runtimev1alpha1.PowerOff
			ends(a, x)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			a, x := assignment(6), stubborn()
			a.Status.Execution.HostRef = x.Spec.HostRef
			if tt.change != nil {
				tt.change(a, x)
			}
			objs := []client.Object{a, base(), x, readyGrant(6), host(false), hostNamed("g", false)}
			if name != "and the drain finds no place" {
				objs = append(objs, holds("g", time.Second))
			} else {
				objs = append(objs, holds("", time.Second))
			}
			r := reconciler(objs...)
			if !tt.noLimit {
				r.ReleaseTimeout = stopLimit
			}
			got, res := pass(t, r)
			if e := got.Status.Execution; e.Release != nil || e.FenceReason != "" {
				t.Fatalf("record %+v, want it to wait for the host", e)
			}
			if tt.noLimit {
				if len(r.stopping) > 0 {
					t.Errorf("the time of %v runs, want no limit", r.stopping)
				}
				return
			}
			if res.RequeueAfter <= 0 || res.RequeueAfter > stopLimit {
				t.Errorf("the next look is after %v, want it when the time is over at the latest", res.RequeueAfter)
			}
			if c := meta.FindStatusCondition(got.Status.Conditions, runtimev1alpha1.ConditionLocalRecovery); !tt.stays &&
				(c == nil || c.Reason != runtimev1alpha1.ReasonStopping || !strings.Contains(c.Message, "the cell cuts it off by itself at 20")) {
				t.Errorf("LocalRecovery %+v, want it to say until when it waits", c)
			}
			if meta.FindStatusCondition(got.Status.Conditions, runtimev1alpha1.ConditionStopOverdue) != nil {
				t.Error("the stop is overdue at once")
			}
			stopTimeIsOver(t, r)
			for range 8 {
				got, _ = pass(t, r)
				if err := r.Get(t.Context(), client.ObjectKeyFromObject(x), x); err != nil {
					t.Fatal(err)
				}
				if got.Status.Execution.FenceReason != "" && x.DeletionTimestamp.IsZero() {
					t.Fatal("the epoch is cut off before its host was told to let go: the cell's API refuses that")
				}
			}
			fences := &runtimev1alpha1.FenceList{}
			if err := r.List(t.Context(), fences); err != nil {
				t.Fatal(err)
			}
			e := got.Status.Execution
			if e.Epoch != 6 || (e.FenceReason == "") != tt.stays || (len(fences.Items) == 0) != tt.stays {
				t.Fatalf("record %+v, %d fences: want it to stay: %t", e, len(fences.Items), tt.stays)
			}
			if c := meta.FindStatusCondition(got.Status.Conditions, runtimev1alpha1.ConditionStopOverdue); (c != nil) != tt.overdue || c != nil && !strings.Contains(c.Message, "host h ") {
				t.Errorf("StopOverdue %+v, want it with the host: %t", c, tt.overdue)
			}
			if tt.stays {
				if err := r.Get(t.Context(), client.ObjectKeyFromObject(x), x); err != nil || !x.DeletionTimestamp.IsZero() {
					t.Errorf("the execution: %v, being deleted at %v, want it untouched", err, x.DeletionTimestamp)
				}
				return
			}
			if f := fences.Items[0]; f.Spec.Reason != runtimev1alpha1.FenceReasonReleaseUnsure || !f.Spec.HostExclusionRequired || len(f.Spec.HostAddresses) > 0 || lifecycle.Complete(&f) {
				t.Errorf("fence %+v: want it open, for a host that is alive and may still write", f.Spec)
			}
			if tt.release != "" && (e.Release == nil || e.Release.Reason != tt.release) {
				t.Errorf("release %+v, want %s, so that the move goes on", e.Release, tt.release)
			}
			if err := r.Get(t.Context(), client.ObjectKeyFromObject(x), x); err != nil || x.DeletionTimestamp.IsZero() {
				t.Errorf("the execution: %v, want it to be deleted, so that a host that works again lets go", err)
			}
		})
	}
}

// A process counts anew: the cell's API may have been away before it started, and the host
// could say nothing then. Off and on and off again is a new order too.
func TestTheTimeToStopCountsAnew(t *testing.T) {
	x := stubborn()
	r := reconciler(assignment(6), base(), x, readyGrant(6), holds("g", time.Second), host(false), hostNamed("g", false))
	r.ReleaseTimeout = stopLimit
	pass(t, r)
	stopTimeIsOver(t, r)
	next := &Reconciler{Client: r.Client, APIReader: r.APIReader, Brake: r.Brake, Connected: r.Connected, ReleaseTimeout: stopLimit}
	if got, _ := pass(t, next); got.Status.Execution.Release != nil {
		t.Fatalf("record %+v, want another process to wait again", got.Status.Execution)
	}
	s := readStateOf(t, r)
	s.current().Spec.Power = runtimev1alpha1.PowerOn
	if until := r.stopsBy(s); !until.IsZero() {
		t.Errorf("it has until %v once it is to run again, want no such time", until)
	}
	s.current().Spec.Power = runtimev1alpha1.PowerOff
	if until := r.stopsBy(s); expired(until) {
		t.Error("the time of a new order is over at once")
	}
	s.asg = nil
	if until := r.stopsBy(s); !until.IsZero() || len(r.stopping) > 0 {
		t.Errorf("%v is kept, until %v, of an assignment that is gone", r.stopping, until)
	}
}

// A drain is taken back just as the host's time to stop is over. The record decides: whoever
// writes first, and the other one's word does not count.
func TestAStopIsTakenBackOrOver(t *testing.T) {
	undrain := func(x *runtimev1alpha1.MachineInstance) {
		meta.RemoveStatusCondition(&x.Status.Conditions, runtimev1alpha1.ConditionMigrationRequested)
	}
	for name, backFirst := range map[string]bool{"taken back first": true, "over first": false} {
		t.Run(name, func(t *testing.T) {
			x := stubborn()
			r := reconciler(assignment(6), base(), x, readyGrant(6), holds("g", time.Second), host(false), hostNamed("g", false))
			r.ReleaseTimeout = stopLimit
			pass(t, r)
			stopTimeIsOver(t, r)
			over := readStateOf(t, r)
			back := says(t, r, x.Name, undrain)
			if backFirst {
				// It gives the place up first, and then takes the stop back.
				steps(t, r, back)
				steps(t, r, readStateOf(t, r), over)
			} else {
				steps(t, r, over)
				if _, err := r.run(t.Context(), back); err != nil { // it may still give up the place
					t.Fatal(err)
				}
			}
			var got *runtimev1alpha1.MachineInstance
			for range 8 {
				got, _ = pass(t, r)
			}
			if err := r.Get(t.Context(), client.ObjectKeyFromObject(x), x); err != nil {
				t.Fatal(err)
			}
			e, on := got.Status.Execution, x.Spec.Power != runtimev1alpha1.PowerOff
			if backFirst && (e.Release != nil || e.FenceReason != "" || !on || !x.DeletionTimestamp.IsZero()) {
				t.Errorf("record %+v, power %s: want the VM to run on", e, x.Spec.Power)
			}
			if !backFirst && (e.FenceReason != runtimev1alpha1.FenceReasonReleaseUnsure || on) {
				t.Errorf("record %+v, power %s: want the epoch to be cut off, and the VM never powered on again", e, x.Spec.Power)
			}
		})
	}
}

// What became of the live attempts of a Machine is forgotten with its assignment, and does
// not count for another Machine of its name.
func TestLiveAttemptsAreForgotten(t *testing.T) {
	r := reconciler(assignment(6), base(), execution(6), readyGrant(6), host(false))
	s := readStateOf(t, r)
	fail := func(l *lives) { l.failed++ }
	if l := r.note(s, fail); l.failed != 1 {
		t.Fatalf("%+v, want one attempt", l)
	}
	again := *s
	again.asg = s.asg.DeepCopy()
	again.asg.Labels[runtimev1alpha1.LabelCentralUID] = "another"
	if l := r.note(&again, nil); l.failed != 0 {
		t.Errorf("another Machine of the name has %+v, want no attempt", l)
	}
	r.note(s, fail)
	if _, err := r.step(t.Context(), &state{key: s.key}); err != nil || len(r.lives) > 0 {
		t.Errorf("%v is kept (%v) of an assignment that is gone", r.lives, err)
	}
}
