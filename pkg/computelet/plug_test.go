// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package computelet

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	runtimeac "github.com/ectobase/ectobase/client-go/applyconfigurations/runtime/v1alpha1"
	"github.com/ectobase/ectobase/eri/eristatus"
	machinev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/machine/v1alpha1"
)

const detachVolumeMethod = machinev1alpha1.MachineRuntime_DetachVolume_FullMethodName

// getsData is a VM that runs with root and was given data, which has all that it needs. Its
// host calls the machine runtime over the connection it returns.
func getsData(t *testing.T) (*harness, *lossyConn) {
	t.Helper()
	h := newHarness(t, boundInstance(withVolumes("root", "data")), boundGrant(withFinalizer),
		volumeGrant("root", connected), volumeGrant("data", connected))
	h.running(t, "root")
	conn := newLossy(h.machineConn)
	h.machineConn = conn
	h.withSession(t)
	return h, conn
}

// disks are the disks that the guest has, by the word of its hypervisor.
func (h *harness) disks() []string { return slices.Sorted(maps.Keys(h.machines.Disks("ci-web"))) }

func (h *harness) expectDisks(t *testing.T, want ...string) {
	t.Helper()
	if got := h.disks(); !slices.Equal(got, want) {
		t.Fatalf("the guest has the disks %v, want %v; Ready: %s", got, want, h.readyMessage())
	}
}

// expectVolumes checks what the instance says of its volumes, each as "name attached" and a
// part of the message.
func (h *harness) expectVolumes(t *testing.T, want ...[2]string) {
	t.Helper()
	var got []string
	h.mu.Lock()
	for _, obj := range h.applied {
		inst, ok := obj.(*runtimeac.MachineInstanceApplyConfiguration)
		if !ok || inst.Status == nil || !slices.ContainsFunc(inst.Status.Conditions, func(c metav1ac.ConditionApplyConfiguration) bool { return *c.Type == runtimev1alpha1.ConditionReady }) {
			continue
		}
		got = nil
		for _, v := range inst.Status.Volumes {
			if *v.VolumeUID == "" || *v.Epoch < 1 {
				t.Errorf("status.volumes: %s has the UID %q and the epoch %d", *v.Name, *v.VolumeUID, *v.Epoch)
			}
			got = append(got, fmt.Sprintf("%s %t %s", *v.Name, *v.Attached, *v.Message))
		}
	}
	h.mu.Unlock()
	ok := len(got) == len(want)
	for i := 0; ok && i < len(want); i++ {
		message, is := strings.CutPrefix(got[i], want[i][0]+" ")
		ok = is && (message == "") == (want[i][1] == "") && strings.Contains(message, want[i][1])
	}
	if !ok {
		t.Errorf("status.volumes: %q, want %q", got, want)
	}
}

func (h *harness) expectOpenCalls(t *testing.T, want int) {
	t.Helper()
	if got := h.r.journal.Unresolved(); len(got) != want {
		t.Fatalf("calls without a known outcome: %+v, want %d", got, want)
	}
}

// TestAGuestThatRunsGetsItsNewDisk: it is staged, then plugged, once, with its serial number.
// Then the VM moves live like any other, and gives the disk back.
func TestAGuestThatRunsGetsItsNewDisk(t *testing.T) {
	h, _ := getsData(t)
	h.reconcileOK(t)
	h.expectDisks(t, "data", "root")
	if got, want := h.machines.Disks("ci-web")["data"], "vu-data"; got != want {
		t.Errorf("the serial number of data is %q, want %q", got, want)
	}
	calls := h.calls.methods()
	if stage, plug := slices.Index(calls, stageMethod), slices.Index(calls, attachVolumeMethod); stage < 0 || stage > plug {
		t.Errorf("calls %v, want data staged before it is plugged", calls)
	}
	h.expectReady(t)
	if got := h.readyReason(); got == runtimev1alpha1.ReasonVolumeNotPlugged {
		t.Errorf("Ready reason %s (%s)", got, h.readyMessage())
	}
	h.reconcileOK(t)
	h.expectCalls(t, map[string]int{attachVolumeMethod: 1, updatePower: 0})
	h.expectVolumes(t, [2]string{"root true"}, [2]string{"data true"})

	h.setInstance(t, boundInstance(withVolumes("root", "data"), migratingTo(testEndpoint)))
	h.reconcileOK(t)
	h.expectCalls(t, map[string]int{migrateMethod: 1})
}

// TestADiskWithoutAnAnswerIsPluggedAgain: the call for it is repeated until it is answered,
// also if it had arrived. Until then the VM says so and does not move live.
func TestADiskWithoutAnAnswerIsPluggedAgain(t *testing.T) {
	for name, arrived := range map[string]bool{"it was lost": false, "it had arrived": true} {
		t.Run(name, func(t *testing.T) {
			h, conn := getsData(t)
			conn.hold[mAttachVolume] = true
			h.reconcileOK(t)
			h.expectReadyWith(t, runtimev1alpha1.ReasonVolumeNotPlugged, "volume data")
			h.expectOpenCalls(t, 1)
			h.expectVolumes(t, [2]string{"root true"}, [2]string{"data false", "volume data"})
			if arrived {
				conn.deliver(t)
				h.expectDisks(t, "data", "root")
			}

			// The host cannot ask again yet: it is told to migrate.
			conn.hold[mAttachVolume] = true
			h.setInstance(t, boundInstance(withVolumes("root", "data"), migratingTo(testEndpoint)))
			h.reconcileOK(t)
			h.expectRefusedMove(t)

			h.setInstance(t, boundInstance(withVolumes("root", "data")))
			conn.hold[mAttachVolume] = false
			h.reconcileOK(t)
			h.expectOpenCalls(t, 0)
			h.expectDisks(t, "data", "root")
			h.expectReady(t)
			for _, err := range conn.deliver(t) {
				if err != nil {
					t.Errorf("a late copy: %v", err)
				}
			}
			h.expectDisks(t, "data", "root")
		})
	}
}

// TestADiskIsTakenAwayBeforeItWasPlugged: a DetachVolume ends the call without an answer, and
// only then the disk is unstaged. A late copy of the call is refused.
func TestADiskIsTakenAwayBeforeItWasPlugged(t *testing.T) {
	h, conn := getsData(t)
	conn.hold[mAttachVolume] = true
	h.reconcileOK(t)
	h.expectOpenCalls(t, 1)

	h.setInstance(t, boundInstance(withVolumes("root")))
	h.calls.failWith(detachVolumeMethod, status.Error(codes.Unavailable, "no answer"))
	h.reconcileOK(t)
	h.expectReadyWith(t, runtimev1alpha1.ReasonVolumeDetachFailed, "volume data")
	h.expectVolumes(t, [2]string{"root true"}, [2]string{"data true", "volume data"})
	h.expectCalls(t, map[string]int{unstageMethod: 0})
	h.setInstance(t, boundInstance(withVolumes("root"), migratingTo(testEndpoint)))
	h.reconcileOK(t)
	h.expectRefusedMove(t)

	h.setInstance(t, boundInstance(withVolumes("root")))
	h.calls.failWith(detachVolumeMethod, nil)
	h.reconcileOK(t)
	h.expectOpenCalls(t, 0)
	h.expectCalls(t, map[string]int{unstageMethod: 1})
	h.expectReady(t)
	if errs := conn.deliver(t); len(errs) == 0 || status.Code(errs[0]) != codes.FailedPrecondition {
		t.Errorf("a late AttachVolume: %v, want it refused", errs)
	}
	h.expectDisks(t, "root")
}

// TestADiskThatOnlyTheHypervisorHasIsUnplugged: the runtime died between the plug and its
// record, so it does not list the disk. The disk leaves the guest before it is unstaged.
func TestADiskThatOnlyTheHypervisorHasIsUnplugged(t *testing.T) {
	h, _ := getsData(t)
	h.staged(t, boundInstance(withVolumes("root", "data")), volumeGrant("data", connected))
	h.machines.PlugUnrecorded("ci-web", &machinev1alpha1.Volume{Name: "data", AttachmentId: "cv-web-data.1"})
	h.setInstance(t, boundInstance(withVolumes("root")))
	h.reconcileOK(t)
	h.expectDisks(t, "root")
	calls := h.calls.methods()
	if detach, unstage := slices.Index(calls, detachVolumeMethod), slices.Index(calls, unstageMethod); detach < 0 || unstage < detach {
		t.Fatalf("calls %v, want a DetachVolume and then the Unstage", calls)
	}
}

// TestAnotherDiskOfTheSameName: the VM gives up the disk that it calls data, and calls another
// one so. That one waits until the guest let go of the first. It keeps the name then,
// although the storage does not take the first one back.
func TestAnotherDiskOfTheSameName(t *testing.T) {
	other := volumeGrant("other", connected, func(va *runtimev1alpha1.VolumeAttachment) { va.Spec.Volume = "data" })
	h, _ := getsData(t)
	h.reconcileOK(t)
	h.expectDisks(t, "data", "root")

	if err := h.r.Create(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	h.setInstance(t, boundInstance(withVolumes("root", "data"), func(inst *runtimev1alpha1.MachineInstance) {
		inst.Spec.Volumes[1].AttachmentName = other.Name
	}))
	h.calls.failWith(detachVolumeMethod, status.Error(codes.Unavailable, "the guest has not ejected it yet"))
	h.reconcileOK(t)
	h.expectReadyWith(t, runtimev1alpha1.ReasonVolumeNotPlugged, "had its name before", "waits for the guest")
	h.expectVolumes(t, [2]string{"root true"}, [2]string{"data false", "had its name before"}, [2]string{"data true", "waits for the guest"})
	h.expectCalls(t, map[string]int{attachVolumeMethod: 1, unstageMethod: 0})

	h.calls.failWith(detachVolumeMethod, nil)
	h.calls.failWith(unstageMethod, status.Error(codes.Unavailable, "no monitor answers"))
	for range 3 {
		h.reconcileOK(t)
		h.expectReadyWith(t, runtimev1alpha1.ReasonVolumeDetachFailed, "no monitor answers")
		h.expectVolumes(t, [2]string{"root true"}, [2]string{"data true"}, [2]string{"data false", "no monitor answers"})
		h.expectDisks(t, "data", "root")
	}
	h.expectCalls(t, map[string]int{attachVolumeMethod: 2, detachVolumeMethod: 2})
	if got := h.calls.lastRequest(attachVolumeMethod).(*machinev1alpha1.AttachVolumeRequest).GetVolume().GetAttachmentId(); got != "cv-web-other.1" {
		t.Errorf("the last AttachVolume is of %s", got)
	}
}

// TestAnotherDiskWaitsForOneThatIsNotListed: only the hypervisor knows of the first disk, and
// does not answer. The name is taken all the same.
func TestAnotherDiskWaitsForOneThatIsNotListed(t *testing.T) {
	h, _ := getsData(t)
	h.staged(t, boundInstance(withVolumes("root", "data")), volumeGrant("data", connected))
	h.machines.PlugUnrecorded("ci-web", &machinev1alpha1.Volume{Name: "data", AttachmentId: "cv-web-data.1"})
	other := volumeGrant("other", connected, func(va *runtimev1alpha1.VolumeAttachment) { va.Spec.Volume = "data" })
	if err := h.r.Create(t.Context(), other); err != nil {
		t.Fatal(err)
	}
	h.setInstance(t, boundInstance(withVolumes("root", "data"), func(inst *runtimev1alpha1.MachineInstance) {
		inst.Spec.Volumes[1].AttachmentName = other.Name
	}))
	h.calls.failWith(detachVolumeMethod, status.Error(codes.Unavailable, "no monitor answers"))
	h.reconcileOK(t)
	h.expectReadyWith(t, runtimev1alpha1.ReasonVolumeNotPlugged, "had its name before")
	h.expectCalls(t, map[string]int{attachVolumeMethod: 0, unstageMethod: 0})

	h.calls.failWith(detachVolumeMethod, nil)
	h.reconcileOK(t)
	h.expectReady(t)
	h.expectCalls(t, map[string]int{attachVolumeMethod: 1, unstageMethod: 1})
	h.expectDisks(t, "data", "root")
}

// TestADiskWaitsForItsSlot: the machine has no free slot. The disk waits, and comes once
// another one leaves.
func TestADiskWaitsForItsSlot(t *testing.T) {
	h, _ := getsData(t)
	h.machines.VolumeSlots = 1
	h.reconcileOK(t)
	h.expectReadyWith(t, runtimev1alpha1.ReasonVolumeNotPlugged, "volume data", "no free slot")
	h.expectDisks(t, "root")
	h.machines.VolumeSlots = 2
	h.reconcileOK(t)
	h.expectReady(t)
	h.expectDisks(t, "data", "root")
}

// TestNothingIsPluggedOnTheWay: nothing is plugged while a live migration holds the VM, nor
// if the authorization is gone since the disk was staged.
func TestNothingIsPluggedOnTheWay(t *testing.T) {
	t.Run("while it migrates", func(t *testing.T) {
		h, _ := getsData(t)
		h.setInstance(t, boundInstance(withVolumes("root", "data"), migratingTo(testEndpoint)))
		h.reconcileOK(t)
		h.expectRefusedMove(t)
		h.expectCalls(t, map[string]int{attachVolumeMethod: 0})
	})
	t.Run("without the authorization", func(t *testing.T) {
		h, _ := getsData(t)
		h.r.reader = &losesAuthorization{Reader: h.r.reader, name: "web.data"}
		h.reconcileOK(t)
		h.expectCalls(t, map[string]int{stageMethod: 2, attachVolumeMethod: 0})
		h.expectReadyWith(t, runtimev1alpha1.ReasonVolumeNotPlugged, "AttachVolume is not made", "authorization")
	})
	t.Run("once the epoch is over", func(t *testing.T) {
		h, _ := getsData(t)
		h.calls.failWith(attachVolumeMethod, eristatus.StaleEpoch("a later one runs"))
		h.reconcileOK(t)
		if got := h.readyReason(); got != runtimev1alpha1.ReasonSuperseded {
			t.Fatalf("Ready reason %s (%s), want Superseded", got, h.readyMessage())
		}
	})
}

// losesAuthorization reads the grant copy name with its authorization only once.
type losesAuthorization struct {
	client.Reader
	name string
	read bool
}

func (r *losesAuthorization) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	err := r.Reader.Get(ctx, key, obj, opts...)
	if va, ok := obj.(*runtimev1alpha1.VolumeAttachment); ok && key.Name == r.name {
		if r.read {
			unauthorized(va)
		}
		r.read = true
	}
	return err
}

// TestAQuarantineEndsWithTheRepeatedPlug: while a call for the VM has no known outcome, its
// host repeats that one, and plugs nothing else.
func TestAQuarantineEndsWithTheRepeatedPlug(t *testing.T) {
	h, conn := getsData(t)
	conn.hold[mAttachVolume] = true
	h.reconcileOK(t)
	h.expectOpenCalls(t, 1)
	h.allocation, h.hostView = reasons(runtimev1alpha1.QuarantineUnresolvedOperations), inventoried()
	third := volumeGrant("third", connected)
	if err := h.r.Create(t.Context(), third); err != nil {
		t.Fatal(err)
	}
	h.setInstance(t, boundInstance(withVolumes("root", "data", "third")))
	h.reconcileOK(t)
	h.expectOpenCalls(t, 0)
	h.expectDisks(t, "data", "root")
	h.expectReadyWith(t, runtimev1alpha1.ReasonVolumeNotPlugged, "volume third", "quarantined")

	h.allocation = nil
	h.reconcileOK(t)
	h.expectDisks(t, "data", "root", "third")
	h.expectReady(t)
}
