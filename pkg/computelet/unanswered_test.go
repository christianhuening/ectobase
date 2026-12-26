// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package computelet

import (
	"context"
	"slices"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/eri/capability"
	machinev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/machine/v1alpha1"
)

// changed is web at its next generation, as mutate leaves it.
func (h *harness) changed(t *testing.T, mutate func(*runtimev1alpha1.MachineInstance)) {
	t.Helper()
	inst := &runtimev1alpha1.MachineInstance{}
	if err := h.r.Get(t.Context(), client.ObjectKey{Namespace: "ns", Name: "web"}, inst); err != nil {
		t.Fatal(err)
	}
	mutate(inst)
	inst.Generation++
	if err := h.r.Update(t.Context(), inst); err != nil {
		t.Fatal(err)
	}
}

// TestAPowerOffEndsAnUnansweredPowerOn: the power-on of a VM got no answer, and its
// machine shows off. The user powers the VM off. The host sends that, although the machine
// shows off, and calls it stopped once it has the answer: from then on the runtime refuses
// the power-on, however late it comes, and the journal has nothing unresolved.
func TestAPowerOffEndsAnUnansweredPowerOn(t *testing.T) {
	unanswered := status.Error(codes.Unavailable, "the connection is lost")
	for _, tc := range []struct {
		name string
		// before is done before the power-on is made, after before the power-off is.
		before, after func(*harness)
		promise       bool
	}{
		{name: "promised", promise: true},
		{name: "promised, and the computelet restarts", promise: true, after: func(h *harness) { _ = h.r.journal.Abandon() }},
		{name: "never promised", before: func(h *harness) { h.machines.SetCapability(capability.SafeRetry, "") }},
		{name: "promised no more", after: func(h *harness) { h.machines.SetCapability(capability.SafeRetry, "") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inst := gatedInstance(withVolumes("root"))
			inst.Generation = 1
			h := newHarness(t, inst, boundGrant(withFinalizer), volumeGrant("root", connected))
			h.running(t, "root")
			h.power(t, machinev1alpha1.Power_POWER_OFF)
			h.withSession(t)
			if tc.before != nil {
				tc.before(h)
			}
			h.calls.failWith(updatePower, unanswered)
			_, _ = h.reconcile(t)
			late := h.calls.lastRequest(updatePower).(*machinev1alpha1.UpdatePowerRequest)
			unresolved := []JournalOp{JournalUpdatePower}
			if got := unresolvedOps(h.r.journal); !slices.Equal(got, unresolved) || late.GetPower() != machinev1alpha1.Power_POWER_ON {
				t.Fatalf("unresolved %v after %v, want a power-on", got, late)
			}
			if tc.after != nil {
				tc.after(h)
			}

			h.changed(t, powered(runtimev1alpha1.PowerOff))
			_, _ = h.reconcile(t)
			if got := unresolvedOps(h.r.journal); !slices.Equal(got, unresolved) || h.stateApplied() != runtimev1alpha1.InstanceStatePending {
				t.Fatalf("without an answer to the power-off: unresolved %v, and the state is %s", got, h.stateApplied())
			}

			h.calls.failWith(updatePower, nil)
			h.reconcileOK(t)
			sent := h.calls.lastRequest(updatePower).(*machinev1alpha1.UpdatePowerRequest)
			if sent.GetPower() != machinev1alpha1.Power_POWER_OFF || sent.GetGeneration() != 2 || h.stateApplied() != runtimev1alpha1.InstanceStateStopped || h.readyReason() != runtimev1alpha1.ReasonReady {
				t.Fatalf("sent %v, and the state is %s; want the power-off of generation 2, and Stopped", sent, h.stateApplied())
			}
			if tc.promise {
				unresolved = nil
			}
			if got := unresolvedOps(h.r.journal); !slices.Equal(got, unresolved) {
				t.Fatalf("unresolved %v once the power-off was answered, want %v", got, unresolved)
			}
			if !tc.promise {
				return
			}
			if _, err := h.machineC.UpdatePower(context.Background(), late); status.Code(err) != codes.FailedPrecondition {
				t.Fatalf("the late power-on: %v; want it refused", err)
			}
			n := h.calls.count(updatePower)
			h.reconcileOK(t)
			if got := h.calls.count(updatePower); got != n {
				t.Fatalf("%d more UpdatePower calls for a machine that is off", got-n)
			}
		})
	}
}

// TestAPowerOffEndsOnlyEarlierPowerOns: neither another machine's or epoch's, nor one
// that is not earlier, nor one without a generation.
func TestAPowerOffEndsOnlyEarlierPowerOns(t *testing.T) {
	ref := createReq("i1").GetRef()
	key := func(id string, epoch, generation int64) JournalKey {
		k := createReq(id).GetRef()
		k.Epoch = epoch
		out := machineCallKey(k)
		out.Generation = generation
		return out
	}
	for name, tc := range map[string]struct {
		key  JournalKey
		ends bool
	}{
		"an earlier one":       {key("i1", ref.GetEpoch(), 2), true},
		"of its generation":    {key("i1", ref.GetEpoch(), 3), false},
		"a later one":          {key("i1", ref.GetEpoch(), 4), false},
		"without a generation": {key("i1", ref.GetEpoch(), 0), false},
		"of another epoch":     {key("i1", ref.GetEpoch()+1, 2), false},
		"of another machine":   {key("i2", ref.GetEpoch(), 2), false},
	} {
		t.Run(name, func(t *testing.T) {
			j := OpenJournal("")
			id, err := j.BeginPromised(JournalUpdatePower, tc.key, "ch")
			if err != nil {
				t.Fatal(err)
			}
			if err := j.End(id, JournalUncertain, ""); err != nil {
				t.Fatal(err)
			}
			asked := false
			if err := j.PoweredOff(ref, 3, func() string { asked = true; return "ch" }); err != nil {
				t.Fatal(err)
			}
			if got := len(j.Unresolved()) == 0; got != tc.ends || asked != tc.ends {
				t.Fatalf("resolved %v, asked for the promise %v; want %v", got, asked, tc.ends)
			}
		})
	}
}

// TestARemovedVolumeThatMayStillBePlugged: an AttachVolume got no answer, and the machine
// does not have the volume. The user takes the volume from the VM. The host detaches it
// all the same: then the runtime refuses the AttachVolume, and the volume is unstaged. At
// a runtime that promises no such thing the volume stays held until the machine is gone.
func TestARemovedVolumeThatMayStillBePlugged(t *testing.T) {
	const attachVolume, detachVolume = machinev1alpha1.MachineRuntime_AttachVolume_FullMethodName, machinev1alpha1.MachineRuntime_DetachVolume_FullMethodName
	unanswered := status.Error(codes.DeadlineExceeded, "the call's deadline expired")
	for name, promise := range map[string]bool{"promised": true, "not promised": false} {
		t.Run(name, func(t *testing.T) {
			inst := gatedInstance(withVolumes("root", "data"))
			inst.Generation = 1
			h := newHarness(t, inst, boundGrant(withFinalizer), volumeGrant("root", connected), volumeGrant("data", connected))
			h.running(t, "root")
			h.power(t, machinev1alpha1.Power_POWER_OFF)
			h.withSession(t)
			if !promise {
				h.machines.SetCapability(capability.SafeRetry, "")
			}
			h.calls.failWith(attachVolume, unanswered)
			_, _ = h.reconcile(t)
			if got := unresolvedOps(h.r.journal); !slices.Equal(got, []JournalOp{JournalAttachVolume}) {
				t.Fatalf("unresolved %v, want the AttachVolume", got)
			}
			late := h.calls.lastRequest(attachVolume).(*machinev1alpha1.AttachVolumeRequest)

			h.changed(t, withVolumes("root"))
			h.calls.failWith(detachVolume, unanswered)
			h.reconcileOK(t)
			held := func(when string) {
				t.Helper()
				if dropped, _ := h.volumeFinalizerApplied("web.data"); h.calls.count(unstageMethod) != 0 || h.readyReason() != runtimev1alpha1.ReasonVolumeDetachFailed || len(h.r.journal.Unresolved()) != 1 {
					t.Fatalf("%s: %d Unstage calls, let go %v, Ready %s, unresolved %v", when, h.calls.count(unstageMethod), dropped, h.readyReason(), unresolvedOps(h.r.journal))
				}
			}
			held("without an answer to the DetachVolume")
			h.calls.failWith(detachVolume, nil)
			h.reconcileOK(t)
			if !promise {
				held("the AttachVolume may still come")
				h.changed(t, func(i *runtimev1alpha1.MachineInstance) { i.Finalizers = []string{runtimev1alpha1.FinalizerComputelet} })
				if err := h.r.Delete(t.Context(), inst.DeepCopy()); err != nil {
					t.Fatal(err)
				}
				h.reconcileOK(t)
			}
			if _, set := h.volumeFinalizerApplied("web.data"); set || h.calls.count(unstageMethod) == 0 || len(h.r.journal.Unresolved()) != 0 {
				t.Fatalf("%d Unstage calls, still held %v, unresolved %v; want the volume released", h.calls.count(unstageMethod), set, unresolvedOps(h.r.journal))
			}
			if _, err := h.machineC.AttachVolume(context.Background(), late); err == nil {
				t.Fatal("the runtime plugs the volume late")
			}
		})
	}
}

// TestTheReportNamesTheVM: what an unresolved call is about decides whether it holds the
// host (HostAllocationSpec.HoldsHost). A call for a machine or an interface names its VM; a
// Stage does so by the grant copy of the volume, as long as the host has it.
func TestTheReportNamesTheVM(t *testing.T) {
	inst := gatedInstance(withVolumes("root"))
	na, va := boundGrant(), volumeGrant("root", connected, boundTo(inst))
	h := newHarness(t, inst, na, va)
	conn := h.withSession(t).Conn(h.machineConn, "").(*sessionConn)
	for op, key := range map[JournalOp]JournalKey{
		JournalAttachVolume: {Machine: "x", MachineUID: "m-web", Epoch: 1, Name: "root"},
		JournalAttach:       {Kind: AttachmentNetwork, Attachment: na.BackendAttachmentID(), MachineUID: "m-web", Epoch: 1, Name: "eth0", Plugin: "evpn"},
		JournalStage:        {Kind: AttachmentVolume, Attachment: va.BackendAttachmentID(), Epoch: 7, Name: "root", Plugin: fakeVolumes},
		JournalPromote:      {Kind: AttachmentVolume, Attachment: "of no copy", Epoch: 7, Name: "old", Plugin: fakeVolumes},
	} {
		id, err := h.r.journal.Begin(op, key)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.r.journal.End(id, JournalUncertain, ""); err != nil {
			t.Fatal(err)
		}
	}
	type vm struct {
		uid        string
		epoch      int64
		attachment string
	}
	want := map[string]vm{"AttachVolume": {"m-web", 1, ""}, "Attach": {"m-web", 1, na.Name}, "Stage": {string(inst.Spec.MachineRef.UID), inst.Spec.Epoch, ""}, "Promote": {}}
	got := map[string]vm{}
	for _, u := range h.reported(t, conn, inst, na, va).UnresolvedOperations {
		v := vm{}
		if u.MachineUID != nil {
			v.uid, v.epoch = string(*u.MachineUID), *u.Epoch
		}
		if u.Attachment != nil {
			v.attachment = *u.Attachment
		}
		got[*u.Op] = v
	}
	for op, w := range want {
		if got[op] != w {
			t.Errorf("%s names %+v, want %+v", op, got[op], w)
		}
	}
}

// TestAListDoesNotTellTwoPowerOnsApart: two power-ons of a machine have no answer, and the
// runtime lists it as on. The later one may be still to come, so both stay unresolved,
// until a power-off is answered.
func TestAListDoesNotTellTwoPowerOnsApart(t *testing.T) {
	j := OpenJournal("")
	ref := createReq("i1").GetRef()
	for _, generation := range []int64{1, 3} {
		key := machineCallKey(ref)
		key.Generation = generation
		id, err := j.BeginPromised(JournalUpdatePower, key, "ch")
		if err != nil {
			t.Fatal(err)
		}
		if err := j.End(id, JournalUncertain, ""); err != nil {
			t.Fatal(err)
		}
	}
	on := []*machinev1alpha1.Machine{{Ref: ref, Power: machinev1alpha1.Power_POWER_ON}}
	if err := j.ResolveListed(on, j.Unresolved(), func(JournalOp) string { return "ch" }); err != nil {
		t.Fatal(err)
	}
	if got := j.Unresolved(); len(got) != 2 {
		t.Fatalf("unresolved %+v, want both", got)
	}
	if err := j.PoweredOff(ref, 4, func() string { return "ch" }); err != nil {
		t.Fatal(err)
	}
	if got := j.Unresolved(); len(got) != 0 {
		t.Fatalf("unresolved %+v after the power-off", got)
	}
}
