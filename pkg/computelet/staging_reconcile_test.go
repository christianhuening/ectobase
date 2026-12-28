// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package computelet

import (
	"context"
	"errors"
	"slices"

	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	ctrl "sigs.k8s.io/controller-runtime"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
	"github.com/ectobase/ectobase/eri/eristatus"
	"github.com/ectobase/ectobase/eri/fake"
	corev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/core/v1alpha1"
	machinev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/machine/v1alpha1"
	networkpluginv1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/networkplugin/v1alpha1"
	volumepluginv1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/volumeplugin/v1alpha1"
)

// These tests drive staging through the reconciler, against fake hosts with
// a VolumePlugin.

var (
	stageMethod   = volumepluginv1alpha1.VolumePlugin_Stage_FullMethodName
	unstageMethod = volumepluginv1alpha1.VolumePlugin_Unstage_FullMethodName
	promoteVolume = volumepluginv1alpha1.VolumePlugin_Promote_FullMethodName
	attachMethod  = networkpluginv1alpha1.NetworkPlugin_Attach_FullMethodName
)

func TestVolumesAreStagedBeforeTheMachineIsCreated(t *testing.T) {
	inst := boundInstance(withVolumes("root"))
	root := volumeGrant("root", connected)
	h := newHarness(t, inst, boundGrant(withFinalizer), root)
	h.reconcileOK(t)

	methods := h.calls.methods()
	attach, stage, create := slices.Index(methods, attachMethod), slices.Index(methods, stageMethod), slices.Index(methods, createMachine)
	if attach < 0 || stage <= attach || create <= stage {
		t.Fatalf("calls %v, want Attach, then Stage, then CreateMachine", methods)
	}
	if n := h.calls.count(stageMethod); n != 1 {
		t.Fatalf("%d Stage calls, want one", n)
	}
	want, err := StageRequest(inst, root)
	if err != nil {
		t.Fatal(err)
	}
	// Stage names this host's own incarnation, as the Host is now
	// (core.HostIncarnation): the provider checks it against the binding.
	want.Host = &corev1alpha1.HostIncarnation{Name: testHost, Uid: string(testHostUID), Generation: testGeneration}
	want.Connection.Credential = root.Status.Authorization.Credential
	if got := h.calls.lastRequest(stageMethod); !proto.Equal(got, want) {
		t.Fatalf("Stage %v, want %v", got, want)
	}
	vols := h.calls.lastRequest(createMachine).(*machinev1alpha1.CreateMachineRequest).GetSpec().GetVolumes()
	if len(vols) != 1 || vols[0].GetDevice().GetBlockPath() != "/dev/fake/cv-web-root.1" || vols[0].GetBootOrder() != BootOrder {
		t.Fatalf("the machine's volumes are %v, want root on the staged block device, its boot volume", vols)
	}
	if ids := h.volumePlugin.AttachmentIDs(); !slices.Equal(ids, []string{"cv-web-root.1"}) {
		t.Fatalf("the VolumePlugin stages %v, want cv-web-root", ids)
	}
}

func TestAnUnchangedRunningGuestKeepsItsDisksBetweenFullPasses(t *testing.T) {
	h := newHarness(t, boundInstance(withVolumes("root", "data")), boundGrant(withFinalizer),
		volumeGrant("root", connected), volumeGrant("data", connected))
	now := time.Now()
	h.r.now = func() time.Time { return now }
	h.reconcileOK(t)
	for range 5 {
		now = now.Add(10 * time.Second)
		h.reconcileOK(t)
	}
	if n := h.calls.count(stageMethod); n != 2 {
		t.Fatalf("%d Stage calls, want one per disk in the first minute", n)
	}
	if n := h.calls.count(createMachine); n != 1 {
		t.Fatalf("%d CreateMachine calls, want just the one with both disks staged", n)
	}
	now = now.Add(10 * time.Second)
	h.reconcileOK(t)
	if n := h.calls.count(stageMethod); n != 4 {
		t.Fatalf("%d Stage calls, want both disks checked again after one minute", n)
	}
}

func TestAFenceSeenOnlyAtStageIsReportedWhenTheDiskIsDue(t *testing.T) {
	h := newExecution(t)
	start := time.Now()
	now := start
	h.r.now = func() time.Time { return now }
	h.r.restage = 17 * time.Second
	h.reconcileOK(t)
	h.calls.failWith(stageMethod, eristatus.Fenced("cut off"))
	now = start.Add(17*time.Second - time.Nanosecond)
	h.reconcileOK(t)
	h.expectReady(t)
	h.expectCalls(t, map[string]int{stageMethod: 1})
	now = now.Add(time.Nanosecond)
	h.reconcileOK(t)
	if reason := h.readyReason(); reason != runtimev1alpha1.ReasonSuperseded {
		t.Fatalf("wanted Superseded from the plugin at the deadline, got %s", reason)
	}
	h.expectCalls(t, map[string]int{stageMethod: 2, createMachine: 1, unstageMethod: 0})
}

func TestAnUnrecordedAnswerStillNeedsTheFullSequence(t *testing.T) {
	for _, op := range []JournalOp{JournalStage, JournalCreateMachine} {
		t.Run(string(op), func(t *testing.T) {
			h := newHarness(t, boundInstance(withVolumes("root")), boundGrant(withFinalizer), volumeGrant("root", connected))
			h.withSession(t)
			lost := false
			h.r.journal.fault = func(step string, e *JournalEntry) error {
				if step == faultOutcome && e.Op == op {
					lost = true
					return errors.New("the outcome was not recorded")
				}
				return nil
			}
			h.reconcileOK(t)
			h.r.journal.fault = nil
			if !lost || h.readyReason() != runtimev1alpha1.ReasonReady {
				t.Fatal("wanted a running guest with an unanswered call in the journal")
			}
			h.reconcileOK(t)
			h.expectCalls(t, map[string]int{stageMethod: 2, createMachine: 2})
		})
	}
}

func TestAnUnansweredCallRepeatsOnlyTheStagesOfItsGuest(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  JournalKey
		want int
	}{
		{"this guest", webKey, 2},
		{"another guest", JournalKey{Machine: "ci-db", MachineUID: "m-db", Epoch: 1}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, boundInstance(withVolumes("root")), boundGrant(withFinalizer), volumeGrant("root", connected))
			h.reconcileOK(t)
			unanswered(t, h.r.journal, h.r.journal.boot, JournalCreateMachine, tc.key)
			h.reconcileOK(t)
			h.expectCalls(t, map[string]int{stageMethod: tc.want, createMachine: tc.want})
		})
	}
}

func TestARefusedCreateOfAnExistingGuestStaysRefused(t *testing.T) {
	h := newExecution(t)
	now := time.Now()
	h.r.now = func() time.Time { return now }
	h.reconcileOK(t)
	h.expectReady(t)
	now = now.Add(time.Minute)
	h.calls.failWith(createMachine, eristatus.Conflict("different machine"))
	for i := 1; i <= 2; i++ {
		h.reconcileOK(t)
		if got := h.readyReason(); got != runtimev1alpha1.ReasonConflict {
			t.Fatalf("pass %d: want the conflict from CreateMachine, got %s", i, got)
		}
		h.expectCalls(t, map[string]int{stageMethod: i + 1, createMachine: i + 1})
	}
}

func TestAPluginThatReturnsIsAskedToStageAgain(t *testing.T) {
	h := newExecution(t)
	h.reconcileOK(t)
	p := h.r.eps.volumes[fakeVolumes]
	h.r.serveVolumes()
	h.reconcileOK(t)
	h.expectCalls(t, map[string]int{stageMethod: 1})
	h.r.serveVolumes(p)
	h.reconcileOK(t)
	h.expectCalls(t, map[string]int{stageMethod: 2})
}

func TestAChangeOfPluginBetweenPassesRepeatsStage(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*harness, *volumeConn)
		want   int
	}{
		{"same probe", func(*harness, *volumeConn) {}, 1},
		{"new process", func(_ *harness, p *volumeConn) { p.InstanceID = "after-restart" }, 2},
		{"missed probe", func(h *harness, _ *volumeConn) { h.r.serveVolumes() }, 2},
		{"another socket", func(_ *harness, p *volumeConn) { p.Endpoint = "new-socket" }, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newExecution(t)
			h.reconcileOK(t)
			p := h.r.eps.volumes[fakeVolumes]
			tc.change(h, &p)
			h.r.serveVolumes(p)
			h.reconcileOK(t)
			h.expectCalls(t, map[string]int{stageMethod: tc.want})
		})
	}
}

func TestARecentlyStagedSourceChecksItsDisksBeforeMigration(t *testing.T) {
	h := newHarness(t, boundInstance(withVolumes("root")), boundGrant(withFinalizer), volumeGrant("root", connected))
	h.reconcileOK(t)
	h.changed(t, migratingTo(testEndpoint))
	h.machines.SetMigrationHook(func(*machinev1alpha1.MachineRef, string) fake.MigrationOutcome {
		return fake.MigrationNeverFinishes
	})
	h.reconcileOK(t)
	h.expectCalls(t, map[string]int{stageMethod: 2, migrateMethod: 1})
}

func TestAPromotedGuestKeepsAStageMadeInActiveMode(t *testing.T) {
	inst := boundInstance(promotable, withVolumes("root"))
	inst.Status.Conditions = append(inst.Status.Conditions, metav1.Condition{
		Type: runtimev1alpha1.ConditionPromoted, Status: metav1.ConditionTrue, ObservedGeneration: inst.Generation,
	})
	h := newHarness(t, inst, boundGrant(atEpoch2, withFinalizer), volumeGrant("root", connected, ofPromotable))
	h.reconcileOK(t)
	h.expectReady(t)
	h.reconcileOK(t)
	h.expectCalls(t, map[string]int{stageMethod: 1})
	if h.calls.lastRequest(stageMethod).(*volumepluginv1alpha1.StageRequest).GetMode() != corev1alpha1.GrantMode_GRANT_MODE_ACTIVE {
		t.Fatal("wanted a stage by the execution after promotion")
	}
}

func TestARecentlyStagedGuestNeedsItsDisksAgainBeforePowerOn(t *testing.T) {
	h := newHarness(t, boundInstance(withVolumes("root")), boundGrant(withFinalizer), volumeGrant("root", connected))
	h.reconcileOK(t)
	h.power(t, machinev1alpha1.Power_POWER_OFF)
	before := len(h.calls.methods())
	h.reconcileOK(t)
	h.expectReady(t)
	methods := h.calls.methods()[before:]
	stage, on := slices.Index(methods, stageMethod), slices.Index(methods, updatePower)
	if stage < 0 || on <= stage {
		t.Fatalf("calls %v, want Stage before UpdatePower", methods)
	}
}

// unnamedAttachment reports the disk name only, as an older runtime may.
type unnamedAttachment struct {
	machinev1alpha1.MachineRuntimeClient
}

func (c unnamedAttachment) GetMachine(ctx context.Context, req *machinev1alpha1.GetMachineRequest, opts ...grpc.CallOption) (*machinev1alpha1.GetMachineResponse, error) {
	got, err := c.MachineRuntimeClient.GetMachine(ctx, req, opts...)
	for _, v := range got.GetMachine().GetVolumes() {
		v.AttachmentId = ""
	}
	return got, err
}

func TestTheDiskNameAloneDoesNotSaveAStage(t *testing.T) {
	h := newExecution(t)
	h.reconcileOK(t)
	h.r.machines = unnamedAttachment{h.r.machines}
	h.reconcileOK(t)
	h.expectCalls(t, map[string]int{stageMethod: 2})
}

func TestARecentlyStagedGuestStillSettlesALostCreateAnswer(t *testing.T) {
	h := newExecution(t)
	h.withSession(t)
	h.machines.DropAnswers("CreateMachine", 1)
	if _, err := h.reconcile(t); status.Code(err) != codes.Unavailable {
		t.Fatalf("reconcile: %v, want the lost CreateMachine answer", err)
	}
	if got := unresolvedOps(h.r.journal); !slices.Equal(got, []JournalOp{JournalCreateMachine}) {
		t.Fatalf("unresolved %v, want the CreateMachine", got)
	}
	h.reconcileOK(t)
	h.expectReady(t)
	h.expectCalls(t, map[string]int{stageMethod: 2, createMachine: 2})
	if got := unresolvedOps(h.r.journal); len(got) > 0 {
		t.Fatalf("still unresolved after the repeat: %v", got)
	}
}

func TestGrantChangesKeepOneDeadlineForAllDisks(t *testing.T) {
	h := newHarness(t, boundInstance(withVolumes("root", "data")), boundGrant(withFinalizer),
		volumeGrant("root", connected), volumeGrant("data", connected))
	start := time.Now()
	now := start
	h.r.now = func() time.Time { return now }
	h.reconcileOK(t)
	for i, disk := range []string{"root", "data"} {
		now = now.Add(time.Second)
		h.changeGrant(t, disk, func(va *runtimev1alpha1.VolumeAttachment) {
			va.Annotations = map[string]string{"checked": "again"}
		})
		h.reconcileOK(t)
		h.expectReady(t)
		h.expectCalls(t, map[string]int{stageMethod: 3 + i, createMachine: 1})
		req := h.calls.lastRequest(stageMethod).(*volumepluginv1alpha1.StageRequest)
		if req.GetAttachmentId() != "cv-web-"+disk+".1" {
			t.Fatalf("wanted a repeat of just %s, got %s", disk, req.GetAttachmentId())
		}
	}
	now = start.Add(time.Minute)
	h.reconcileOK(t)
	h.expectCalls(t, map[string]int{stageMethod: 6, createMachine: 2})
	now = start
	h.reconcileOK(t)
	h.expectCalls(t, map[string]int{stageMethod: 8, createMachine: 3})
}

func TestTheFirstStageWithAChangedVolumeIDIsNotSkippedWhenTheCacheCatchesUp(t *testing.T) {
	h := newExecution(t)
	h.reconcileOK(t)
	// The host checks a newer grant before its cache sees the change.
	// The credential it gets is current, the volume id on the request is not.
	changed := func(va *runtimev1alpha1.VolumeAttachment) {
		va.Labels[storagev1alpha1.LabelVolumeUID] = "different-volume"
	}
	cell := newExecution(t)
	cell.setGrant(t, changed)
	h.r.reader = cell.r.reader
	h.reconcileOK(t)
	h.expectReady(t)
	h.setGrant(t, changed)
	h.reconcileOK(t)
	if reason := h.readyReason(); reason != runtimev1alpha1.ReasonConflict {
		t.Fatalf("wanted the plugin's conflict for a changed volume id, got %s", reason)
	}
}

func TestALiveGrantChangeReachesARunningGuestsPluginBeforeTheCache(t *testing.T) {
	h := newExecution(t)
	h.reconcileOK(t)
	h.live(t, func(va *runtimev1alpha1.VolumeAttachment) {
		va.ResourceVersion = "23456"
		va.Status.Authorization.Credential = []byte("new-authorization")
	})
	h.reconcileOK(t)
	h.expectCalls(t, map[string]int{stageMethod: 2})
	req := h.calls.lastRequest(stageMethod).(*volumepluginv1alpha1.StageRequest)
	if string(req.GetConnection().GetCredential()) != "new-authorization" {
		t.Fatal("the current authorization did not reach the plugin")
	}
	// The plugin refuses different content for a disk it holds. The
	// previous success must not hide that refusal or suppress its retry.
	if h.readyReason() != runtimev1alpha1.ReasonConflict {
		t.Fatalf("want the conflict from Stage, got %s", h.readyReason())
	}
	h.reconcileOK(t)
	h.expectCalls(t, map[string]int{stageMethod: 3})
}

func TestATargetIsStagedAsAMigrationTarget(t *testing.T) {
	h := newHarness(t, boundInstance(aTarget, withVolumes("root")), boundGrant(atEpoch2), volumeGrant("root", connected, ofATarget))
	h.reconcileOK(t)
	stage, ok := h.calls.lastRequest(stageMethod).(*volumepluginv1alpha1.StageRequest)
	if !ok || stage.GetMode() != corev1alpha1.GrantMode_GRANT_MODE_MIGRATION_TARGET {
		t.Fatalf("the target's Stage is %v, want MIGRATION_TARGET", stage)
	}
}

func TestStageErrorsMapLikeOtherNodeCalls(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		reason string
	}{
		"STALE_EPOCH": {eristatus.StaleEpoch("injected"), runtimev1alpha1.ReasonSuperseded},
		"FENCED":      {eristatus.Fenced("injected"), runtimev1alpha1.ReasonSuperseded},
		"CONFLICT":    {eristatus.Conflict("injected"), runtimev1alpha1.ReasonConflict},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, boundInstance(withVolumes("root")), boundGrant(withFinalizer), volumeGrant("root", connected))
			h.calls.failWith(stageMethod, tc.err)
			h.reconcileOK(t)
			if got := h.readyReason(); got != tc.reason {
				t.Errorf("Ready reason %q, want %s", got, tc.reason)
			}
			if n := h.calls.count(createMachine); n != 0 {
				t.Errorf("%d CreateMachine calls after a failed Stage", n)
			}
		})
	}
}

// noRoomFor makes the volume plugin refuse the disk of attachment id for want of room.
func (h *harness) noRoomFor(id string) {
	h.volumePlugin.CheckCredential = func(attachment string, _ []byte) error {
		if attachment == id {
			return eristatus.InsufficientCapacity("no room for the disk of %s", id)
		}
		return nil
	}
}

// TestAHostWithoutRoomForADiskGivesTheMachineBack: a Stage refused for want of room
// rejects a machine the host does not have, as a refused CreateMachine does, and
// everything acquired for it is released: the interface, the disk that did fit, and
// the one that did not, which the host never stages again.
func TestAHostWithoutRoomForADiskGivesTheMachineBack(t *testing.T) {
	h := newHarness(t, boundInstance(anExecution, withVolumes("root", "data")), boundGrant(withFinalizer, ofExecution),
		volumeGrant("root", itsVolume), volumeGrant("data", itsVolume))
	h.signs()
	h.noRoomFor("g-data.8")

	h.reconcileOK(t)
	if reason := h.readyReason(); reason != runtimev1alpha1.ReasonNoFit {
		t.Fatalf("Ready reason %s (%s), want NoFit", reason, h.readyMessage())
	}
	h.expectCalls(t, map[string]int{attachMethod: 1, stageMethod: 2, createMachine: 0, unstageMethod: 2})
	h.expectEmpty(t)
	for volume, want := range map[string]corev1alpha1.ReleaseOutcome{
		"root": corev1alpha1.ReleaseOutcome_RELEASE_OUTCOME_FLUSHED, "data": corev1alpha1.ReleaseOutcome_RELEASE_OUTCOME_NEVER_STAGED,
	} {
		if st, dropped := h.said(t, "web."+volume, 2); st.GetOutcome() != want || !dropped {
			t.Errorf("web.%s: said %v, finalizer dropped %v; want %s, true", volume, st, dropped, want)
		}
	}
	if applied, set := h.finalizerApplied("web.eth0"); !applied || set {
		t.Error("web.eth0 is still held")
	}
}

// TestAMachineTheHostHasStaysThoughADiskHasNoRoom: its disk is reported, and retried.
func TestAMachineTheHostHasStaysThoughADiskHasNoRoom(t *testing.T) {
	h := newHarness(t, boundInstance(withVolumes("root")), boundGrant(withFinalizer), volumeGrant("root", connected))
	h.running(t, "root")
	h.noRoomFor("cv-web-root.1")

	h.reconcileOK(t)
	if reason := h.readyReason(); reason != runtimev1alpha1.ReasonInsufficientCapacity {
		t.Fatalf("Ready reason %s (%s), want InsufficientCapacity", reason, h.readyMessage())
	}
	h.expectCalls(t, map[string]int{stageMethod: 1, unstageMethod: 0})
}

func TestAFailingStageKeepsEverythingHeld(t *testing.T) {
	h := newHarness(t, boundInstance(withVolumes("root")), boundGrant(withFinalizer), volumeGrant("root", connected))
	h.calls.failWith(stageMethod, status.Error(codes.Unavailable, "injected"))

	if _, err := h.reconcile(t); status.Code(err) != codes.Unavailable {
		t.Fatalf("reconcile: %v, want the Unavailable Stage for backoff", err)
	}
	if n := h.calls.count(createMachine); n != 0 {
		t.Fatalf("%d CreateMachine calls after a failed Stage", n)
	}
	if applied, _ := h.volumeFinalizerApplied("web.root"); applied {
		t.Fatal("web.root's finalizer was touched after a failed Stage")
	}
	if applied, _ := h.finalizerApplied("web.eth0"); applied {
		t.Fatal("web.eth0's finalizer was touched after a failed Stage")
	}
}

func TestNothingIsStagedForACopyThatIsGone(t *testing.T) {
	h := newHarness(t, boundInstance(withVolumes("root")), boundGrant(withFinalizer), volumeGrant("root", connected, unheld))
	h.applyErr = goneOn("VolumeAttachment", apierrors.NewNotFound(schema.GroupResource{Group: runtimev1alpha1.GroupName, Resource: "volumeattachments"}, "web.root"))

	res, err := h.reconcile(t)
	if err != nil || res != (ctrl.Result{}) {
		t.Fatalf("reconcile = %+v, %v; want it stopped quietly", res, err)
	}
	if n := h.calls.count(stageMethod); n != 0 {
		t.Fatalf("%d Stage calls for a copy that could not be held", n)
	}
	h.expectEmpty(t)
}

func TestStageHasADeadline(t *testing.T) {
	h := newHarness(t, boundInstance(withVolumes("root")), boundGrant(withFinalizer), volumeGrant("root", connected))
	conn := &hangingConn{ClientConnInterface: fake.Serve(t, h.volumePlugin.Register)}
	conn.hang.Store(true)
	h.r.serveVolumes(volumesOn(h.r.journal, fakeVolumes, conn))
	h.r.callTimeout = 100 * time.Millisecond

	done := make(chan error, 1)
	go func() {
		_, err := h.reconcile(t)
		done <- err
	}()
	select {
	case err := <-done:
		if status.Code(err) != codes.DeadlineExceeded {
			t.Fatalf("reconcile: %v, want DeadlineExceeded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a hanging Stage held the reconcile for more than 5s")
	}
}

func TestNothingIsStagedOnceTheMachineMigratedAway(t *testing.T) {
	succeeded := reporting(runtimev1alpha1.InstanceMigrationStatus{TargetEndpoint: testEndpoint, Phase: runtimev1alpha1.InstanceMigrationSucceeded})
	for _, tc := range []struct {
		name      string
		source    func(*runtimev1alpha1.MachineInstance)
		outcome   fake.MigrationOutcome
		wantStage bool
	}{
		{"while the migration runs, the source is still the volume's writer", migratingTo(testEndpoint), fake.MigrationNeverFinishes, true},
		{"once it succeeded, the target is", migratingTo(testEndpoint), fake.MigrationSucceeds, false},
		{"once it succeeded, its endpoint withdrawn too", withdrawn(testEndpoint), fake.MigrationSucceeds, false},
		{"once it reported success, its endpoint cleared", succeeded, fake.MigrationSucceeds, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, boundInstance(withVolumes("root"), tc.source), boundGrant(withFinalizer),
				volumeGrant("root", connected))
			h.running(t)
			h.migrate(t, testEndpoint, tc.outcome)

			h.reconcileOK(t)
			if staged := h.calls.count(stageMethod) > 0; staged != tc.wantStage {
				t.Fatalf("staged %v, want %v", staged, tc.wantStage)
			}
		})
	}
}

// promotableWithRoot is a promotable boundInstance with the volume root,
// whose target the host and its VolumePlugin hold in MIGRATION_TARGET mode.
func promotableWithRoot(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t, boundInstance(promotable, withVolumes("root")), boundGrant(atEpoch2, withFinalizer), volumeGrant("root", connected, ofPromotable))
	h.target(t, "root")
	return h
}

// The flip promotes the interfaces, then the stagings, then the machine: a
// pass that stops between finds the machine still a target, and promotes
// them all again.
func TestPromoteGoesInterfacesThenVolumesThenMachine(t *testing.T) {
	h := promotableWithRoot(t)
	h.reconcileOK(t)

	methods := h.calls.methods()
	iface := slices.Index(methods, networkpluginv1alpha1.NetworkPlugin_Promote_FullMethodName)
	volume := slices.Index(methods, promoteVolume)
	machine := slices.Index(methods, promoteMachine)
	if iface < 0 || volume <= iface || machine <= volume {
		t.Fatalf("calls %v, want the interface's Promote, then the volume's, then the machine's", methods)
	}
	promote := h.calls.lastRequest(promoteVolume).(*volumepluginv1alpha1.PromoteRequest)
	if promote.GetAttachmentId() != "cv-web-root.2" || promote.GetVolumeId() != "vu-root" || promote.GetEpoch() != 2 {
		t.Fatalf("VolumePlugin Promote %v, want cv-web-root.2, vu-root at epoch 2", promote)
	}
}

func TestSupersededVolumePromoteIsHeld(t *testing.T) {
	h := promotableWithRoot(t)
	h.calls.failWith(promoteVolume, eristatus.Fenced("injected"))

	h.reconcileOK(t)
	if got := h.readyReason(); got != runtimev1alpha1.ReasonSuperseded {
		t.Fatalf("Ready reason %q, want %s", got, runtimev1alpha1.ReasonSuperseded)
	}
	if n := h.calls.count(promoteMachine); n != 0 {
		t.Fatalf("%d machine Promote calls after the volume's Promote was refused", n)
	}
}

// devicelessVolumePlugin answers every Stage with no device.
type devicelessVolumePlugin struct {
	volumepluginv1alpha1.VolumePluginClient
}

func (devicelessVolumePlugin) Stage(context.Context, *volumepluginv1alpha1.StageRequest, ...grpc.CallOption) (*volumepluginv1alpha1.StageResponse, error) {
	return &volumepluginv1alpha1.StageResponse{}, nil
}

// A Stage answer without a device leaves the machine nothing to reach the
// volume through: it is refused as Invalid, and no machine is created.
func TestAStageWithoutADeviceIsRefused(t *testing.T) {
	h := newHarness(t, boundInstance(withVolumes("root")), boundGrant(withFinalizer), volumeGrant("root", connected))
	deviceless := h.r.eps.volumes[fakeVolumes]
	deviceless.client = devicelessVolumePlugin{VolumePluginClient: deviceless.client}
	h.r.serveVolumes(deviceless)

	h.reconcileOK(t)
	if got := h.readyReason(); got != runtimev1alpha1.ReasonInvalid {
		t.Fatalf("Ready reason %q, want %s", got, runtimev1alpha1.ReasonInvalid)
	}
	if n := h.calls.count(createMachine); n != 0 {
		t.Fatalf("%d CreateMachine calls without a staged device", n)
	}
}

// Only a source's migration can have moved its machine away, so only an
// instance with a target endpoint, or a source's migration report, has its
// machine read again before staging. A plain instance, and a target
// promoted on this host (its report names only its own endpoint), are read
// twice a pass, at its start (see observe) and by realize, which tells adoption
// from a gated operation (design §4.8), and, while the target awaits its promotion (the harness
// never shows it Promoted), by the promotion, which reads its receive
// (design §4.22.2); no more.
func TestStagingReadsTheMachineOnlyForASourceMigration(t *testing.T) {
	getMachine := machinev1alpha1.MachineRuntime_GetMachine_FullMethodName
	for name, tc := range map[string]struct {
		newH  func(*testing.T) *harness
		reads int
	}{
		"a plain instance": {reads: 4, newH: func(t *testing.T) *harness {
			h := newHarness(t, boundInstance(withVolumes("root")), boundGrant(withFinalizer), volumeGrant("root", connected))
			return h
		}},
		"a promoted target": {reads: 6, newH: promotableWithRoot},
	} {
		t.Run(name, func(t *testing.T) {
			h := tc.newH(t)
			for range 2 {
				h.reconcileOK(t)
			}
			if n := h.calls.count(stageMethod); n == 0 {
				t.Fatal("nothing was staged")
			}
			if n := h.calls.count(getMachine); n != tc.reads {
				t.Fatalf("%d GetMachine calls in 2 passes, want %d: the pass's, realize's, and the promotion's", n, tc.reads)
			}
		})
	}
}
