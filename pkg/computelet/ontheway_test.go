// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package computelet

import (
	"context"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/eri/eristatus"
	corev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/core/v1alpha1"
	machinev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/machine/v1alpha1"
)

const attachVolumeMethod = machinev1alpha1.MachineRuntime_AttachVolume_FullMethodName

// expectReadyWith fails t unless the last Ready is True with reason, and says each of words.
func (h *harness) expectReadyWith(t *testing.T, reason string, words ...string) {
	t.Helper()
	c := h.lastReady()
	if c == nil || *c.Status != metav1.ConditionTrue || *c.Reason != reason {
		t.Fatalf("Ready %+v (%s), want True/%s", c, h.readyMessage(), reason)
	}
	for _, w := range words {
		if !strings.Contains(*c.Message, w) {
			t.Fatalf("Ready says %q, want %q in it", *c.Message, w)
		}
	}
}

// expectNotReady fails t unless the last Ready is not True.
func (h *harness) expectNotReady(t *testing.T) {
	t.Helper()
	if c := h.lastReady(); c == nil || *c.Status == metav1.ConditionTrue {
		t.Fatalf("Ready %+v (%s), want it not True", c, h.readyMessage())
	}
}

// expectRefusedMove fails t unless the host was sent no Migrate, and said for good that
// the attempt failed.
func (h *harness) expectRefusedMove(t *testing.T) {
	t.Helper()
	if n := h.calls.count(migrateMethod); n != 0 {
		t.Fatalf("%d Migrate calls", n)
	}
	report, _ := h.migrationReport()
	if report == nil || *report.Phase != runtimev1alpha1.InstanceMigrationFailed || report.Durable == nil || !*report.Durable || report.TransferStarted != nil {
		t.Fatalf("migration report %+v, want it refused for good, before any transfer", report)
	}
}

// changeGrant changes the grant copy of volume that the reconciler reads.
func (h *harness) changeGrant(t *testing.T, volume string, mutate func(*runtimev1alpha1.VolumeAttachment)) {
	t.Helper()
	va := &runtimev1alpha1.VolumeAttachment{}
	if err := h.r.Get(t.Context(), client.ObjectKey{Namespace: "ns", Name: "web." + volume}, va); err != nil {
		t.Fatal(err)
	}
	mutate(va)
	if err := h.r.Update(t.Context(), va); err != nil {
		t.Fatal(err)
	}
}

// troubles are what a new disk of a guest that runs may wait for: how it comes about, and
// what the VM says.
var troubles = map[string]struct {
	grant func(*runtimev1alpha1.VolumeAttachment)
	host  func(*harness)
	says  string
}{
	"its storage is away": {host: func(h *harness) {
		h.calls.failWith(stageMethod, status.Error(codes.Unavailable, "no monitor answers"))
	}, says: "no monitor answers"},
	"its host has no room": {host: func(h *harness) { h.noRoomFor("cv-web-data.1") }, says: "no room for the disk"},
	"its plugin refuses it": {host: func(h *harness) {
		h.calls.failWith(stageMethod, eristatus.Conflict("another device has it"))
	}, says: "another device has it"},
	"its plugin is out": {host: func(h *harness) {
		h.r.eps.set(true, []corev1alpha1.DeviceKind{corev1alpha1.DeviceKind_DEVICE_KIND_TAP}, h.r.eps.plugins, nil)
	}, says: "plugin unavailable"},
	"it is not authorized":   {grant: unauthorized, says: "authorization"},
	"its grant is not Ready": {grant: func(va *runtimev1alpha1.VolumeAttachment) { va.Status.Phase = runtimev1alpha1.GrantPhasePending }, says: "its grant"},
	"its grant is invalid":   {grant: func(va *runtimev1alpha1.VolumeAttachment) { va.Status.Context = []byte("{") }, says: "web.data"},
}

// lateDisk is a VM that runs with root, and was given data, which name keeps from it. Root
// has what it needs: its host staged it before.
func lateDisk(t *testing.T, name string) *harness {
	t.Helper()
	tt := troubles[name]
	data := []func(*runtimev1alpha1.VolumeAttachment){connected}
	if tt.grant != nil {
		data = append(data, tt.grant)
	}
	h := newHarness(t, boundInstance(withVolumes("root", "data")), boundGrant(withFinalizer), volumeGrant("root", connected, unauthorized), volumeGrant("data", data...))
	h.running(t, "root")
	if tt.host != nil {
		tt.host(h)
	}
	return h
}

// TestTheTroubleOfANewDiskIsItsOwn: a VM runs, and is given a disk that cannot be staged.
// It stays Ready and says what the disk waits for, and its host looks again.
func TestTheTroubleOfANewDiskIsItsOwn(t *testing.T) {
	for name, tt := range troubles {
		t.Run(name, func(t *testing.T) {
			h := lateDisk(t, name)
			res, err := h.reconcile(t)
			if err != nil {
				t.Fatalf("reconcile: %v", err)
			}
			h.expectReadyWith(t, runtimev1alpha1.ReasonVolumeNotPlugged, "machine is Running", "volume data", tt.says)
			h.expectCalls(t, map[string]int{attachVolumeMethod: 0, createMachine: 0, updatePower: 0})
			if res.RequeueAfter <= 0 || res.RequeueAfter > h.r.resync {
				t.Errorf("looks again after %s, want within the resync interval", res.RequeueAfter)
			}

			h.setInstance(t, boundInstance(withVolumes("root", "data"), migratingTo(testEndpoint)))
			h.reconcileOK(t)
			h.expectRefusedMove(t)
			h.expectReadyWith(t, runtimev1alpha1.ReasonVolumeNotPlugged)
		})
	}
}

// TestAMachineStartsOnlyWithItsNewDisk: the VM of TestTheTroubleOfANewDiskIsItsOwn is
// powered off, which goes through, and on again: it waits for the disk, like any start.
func TestAMachineStartsOnlyWithItsNewDisk(t *testing.T) {
	for name := range troubles {
		t.Run(name, func(t *testing.T) {
			h := lateDisk(t, name)
			_, _ = h.reconcile(t)
			h.setInstance(t, boundInstance(withVolumes("root", "data"), powered(runtimev1alpha1.PowerOff)))
			_, _ = h.reconcile(t)
			h.expectCalls(t, map[string]int{updatePower: 1})

			h.changeGrant(t, "root", authorizedFor(1, testHost, testHostUID))
			h.setInstance(t, boundInstance(withVolumes("root", "data")))
			_, _ = h.reconcile(t)
			h.expectCalls(t, map[string]int{attachVolumeMethod: 0, updatePower: 1})
			h.expectNotReady(t)
		})
	}
}

// TestADiskThatIsNotNewKeepsNothingToItself: what the trouble of the boot volume, and of
// a disk that the guest has, does to a VM is not changed by any new disk.
func TestADiskThatIsNotNewKeepsNothingToItself(t *testing.T) {
	pending := func(va *runtimev1alpha1.VolumeAttachment) { va.Status.Phase = runtimev1alpha1.GrantPhasePending }
	for name, tt := range map[string]struct {
		has        []string
		root, data func(*runtimev1alpha1.VolumeAttachment)
	}{
		"the boot volume":               {has: []string{"root"}, root: pending, data: connected},
		"a disk that the guest has":     {has: []string{"root", "data"}, root: connected, data: pending},
		"a boot volume it doesn't have": {has: []string{"other"}, root: pending, data: connected},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, boundInstance(withVolumes("root", "data")), boundGrant(withFinalizer), volumeGrant("root", connected, tt.root), volumeGrant("data", connected, tt.data))
			h.running(t, tt.has...)
			h.reconcileOK(t)
			h.expectNotReady(t)
			if got := h.readyReason(); got != runtimev1alpha1.ReasonWaitingForGrants {
				t.Errorf("Ready reason %s", got)
			}
		})
	}
}

// TestAStaleNewDiskHoldsTheInstance: a volume plugin that answers that the epoch is over
// says something of the VM, not of one disk.
func TestAStaleNewDiskHoldsTheInstance(t *testing.T) {
	h := lateDisk(t, "its storage is away")
	h.calls.failWith(stageMethod, eristatus.Fenced("cut off"))
	h.reconcileOK(t)
	if got := h.readyReason(); got != runtimev1alpha1.ReasonSuperseded {
		t.Fatalf("Ready reason %s (%s), want Superseded", got, h.readyMessage())
	}
}

// TestAGuestThatEndedIsRecoveredWithoutItsNewDisk: a VM dies while a disk is on its way
// to it. Its recovery is asked for as without the disk.
func TestAGuestThatEndedIsRecoveredWithoutItsNewDisk(t *testing.T) {
	h := lateDisk(t, "its grant is not Ready")
	h.reconcileOK(t)
	h.r.machines = machinesIn{h.r.machines, machinev1alpha1.MachineState_MACHINE_STATE_TERMINATED}
	h.r.terminatedGrace = 0
	h.reconcileOK(t)
	if c := h.conditionApplied(runtimev1alpha1.ConditionRecoveryRequested); c == nil || *c.Status != metav1.ConditionTrue {
		t.Fatalf("RecoveryRequested %+v, want it asked for", c)
	}
}

// TestADiskThatTheGuestKeepsLeavesTheVMReady: a disk was taken from a VM, and the guest has
// not let go of it. The VM stays Ready and says so, does not move live, and is powered off.
// The disk stays held all the time.
func TestADiskThatTheGuestKeepsLeavesTheVMReady(t *testing.T) {
	h := runningWithData(t)
	h.r.machines = &failingMachines{MachineRuntimeClient: h.r.machines, detach: status.Error(codes.Unavailable, "the guest has not ejected it yet")}
	h.reconcileOK(t)
	h.expectReadyWith(t, runtimev1alpha1.ReasonVolumeDetachFailed, "machine is Running", "volume data waits for the guest", "has not ejected it yet")
	h.expectCalls(t, map[string]int{unstageMethod: 0})

	h.setInstance(t, boundInstance(withVolumes("root"), migratingTo(testEndpoint)))
	h.reconcileOK(t)
	h.expectRefusedMove(t)

	h.setInstance(t, boundInstance(withVolumes("root"), powered(runtimev1alpha1.PowerOff)))
	h.reconcileOK(t)
	h.expectCalls(t, map[string]int{updatePower: 1})

	// It is off, and starts again only once the disk is out of the machine.
	h.setInstance(t, boundInstance(withVolumes("root")))
	h.reconcileOK(t)
	h.expectCalls(t, map[string]int{updatePower: 1, unstageMethod: 0})
	h.expectNotReady(t)
	if applied, _ := h.volumeFinalizerApplied("web.data"); applied {
		t.Fatal("web.data was let go while the machine has it")
	}

	h.r.machines = h.r.machines.(*failingMachines).MachineRuntimeClient
	h.reconcileOK(t)
	h.expectCalls(t, map[string]int{updatePower: 2, unstageMethod: 1})
	h.expectReady(t)
}

// TestOneDiskComesWhileAnotherLeaves: the VM says both.
func TestOneDiskComesWhileAnotherLeaves(t *testing.T) {
	h := newHarness(t, boundInstance(withVolumes("root", "data")), boundGrant(withFinalizer),
		volumeGrant("root", connected), volumeGrant("data", connected, unauthorized), volumeGrant("logs", connected))
	h.running(t, "root", "logs")
	h.r.machines = &failingMachines{MachineRuntimeClient: h.r.machines, detach: status.Error(codes.Unavailable, "busy")}
	h.reconcileOK(t)
	h.expectReadyWith(t, runtimev1alpha1.ReasonVolumeNotPlugged, "volume data", "volume logs")
	h.expectCalls(t, map[string]int{createMachine: 0, unstageMethod: 0})
}

// TestAGuestThatStoppedMeanwhileIsNotStartedWithoutADisk: the guest ran as the pass began,
// and does not when the machine is read again. The next start needs every disk.
func TestAGuestThatStoppedMeanwhileIsNotStartedWithoutADisk(t *testing.T) {
	for name, h := range map[string]*harness{"a new disk": lateDisk(t, "its grant is not Ready"), "a disk that leaves": runningWithData(t)} {
		t.Run(name, func(t *testing.T) {
			h.changeGrant(t, "root", authorizedFor(1, testHost, testHostUID))
			h.r.machines = &stopsSoon{MachineRuntimeClient: &failingMachines{MachineRuntimeClient: h.r.machines, detach: status.Error(codes.Unavailable, "busy")}, after: 1 + strings.Count(name, "leaves")}
			h.reconcileOK(t)
			h.expectCalls(t, map[string]int{updatePower: 0, createMachine: 0})
			h.expectNotReady(t)
		})
	}
}

// TestADiskOnItsWayIsLookedAtSoonThenLess: after about a second at first, then after as long
// as it is on its way, up to the resync interval.
func TestADiskOnItsWayIsLookedAtSoonThenLess(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	ago := func(d time.Duration) metav1.Time { return metav1.NewTime(now.Add(-d)) }
	for _, tt := range []struct{ age, want time.Duration }{{0, time.Second}, {4 * time.Second, 4 * time.Second}, {time.Hour, 10 * time.Second}, {-time.Minute, time.Second}} {
		at := ago(tt.age)
		leaving := newHarness(t, boundInstance(withVolumes("root")), boundGrant(withFinalizer), volumeGrant("root", connected),
			volumeGrant("data", connected, func(va *runtimev1alpha1.VolumeAttachment) {
				va.CreationTimestamp, va.DeletionTimestamp = ago(time.Hour), &at
			}))
		leaving.running(t, "root", "data")
		leaving.r.machines = &failingMachines{MachineRuntimeClient: leaving.r.machines, detach: status.Error(codes.Unavailable, "busy")}
		late := newHarness(t, boundInstance(withVolumes("root", "data")), boundGrant(withFinalizer), volumeGrant("root", connected),
			volumeGrant("data", connected, unauthorized, func(va *runtimev1alpha1.VolumeAttachment) { va.CreationTimestamp = at }))
		late.running(t, "root")
		for name, h := range map[string]*harness{"leaving": leaving, "late": late} {
			h.r.resync, h.r.now = 10*time.Second, func() time.Time { return now }
			res, err := h.reconcile(t)
			if err != nil || res.RequeueAfter != tt.want {
				t.Errorf("%s for %s: looks again after %s (%v), want %s", name, tt.age, res.RequeueAfter, err, tt.want)
			}
		}
	}
}

// stopsSoon is a MachineRuntime whose machine is off from the read after so many others on.
type stopsSoon struct {
	machinev1alpha1.MachineRuntimeClient
	after int
}

func (c *stopsSoon) GetMachine(ctx context.Context, req *machinev1alpha1.GetMachineRequest, opts ...grpc.CallOption) (*machinev1alpha1.GetMachineResponse, error) {
	got, err := c.MachineRuntimeClient.GetMachine(ctx, req, opts...)
	if m := got.GetMachine(); m != nil && c.after <= 0 {
		m.State, m.Power = machinev1alpha1.MachineState_MACHINE_STATE_STOPPED, machinev1alpha1.Power_POWER_OFF
	}
	c.after--
	return got, err
}
