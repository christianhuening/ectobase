// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package volumeprovider

import (
	"context"
	"slices"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	volumeruntimev1alpha1 "github.com/ectobase/ectobase/eri/gen/ectobase/eri/volumeruntime/v1alpha1"
)

const testEnforcer = runtimev1alpha1.VolumePoolEnforcerPrefix + testPool

// inCell is the side of the library that enforces the Fences of va's cell.
func (b *betweenCells) inCell(va *runtimev1alpha1.VolumeAttachment) *fenceReconciler {
	cell := b.cells[va.Namespace]
	return &fenceReconciler{Client: b, inCell: true, pool: testPool, resync: cell.resync, callTimeout: cell.callTimeout, eps: cell.eps, volumes: cell.volumes}
}

// healthy has the cell say HostHealthy of f, at a generation.
func (b *betweenCells) healthy(f *runtimev1alpha1.Fence, letGo bool, generation int64) {
	b.t.Helper()
	status, reason := metav1.ConditionFalse, runtimev1alpha1.ReasonHostHolds
	if letGo {
		status, reason = metav1.ConditionTrue, runtimev1alpha1.ReasonHostLetGo
	}
	f.Status.Conditions = slices.DeleteFunc(f.Status.Conditions, func(c metav1.Condition) bool { return c.Type == runtimev1alpha1.ConditionHostHealthy })
	f.Status.Conditions = append(f.Status.Conditions, metav1.Condition{Type: runtimev1alpha1.ConditionHostHealthy, Status: status, Reason: reason, ObservedGeneration: generation})
	b.ok(b.Status().Update(b.t.Context(), f))
}

// deleted has an operator delete f, which stays until its maker lets it go.
func (b *betweenCells) deleted(f *runtimev1alpha1.Fence, annotations map[string]string) {
	b.t.Helper()
	f.Finalizers, f.Annotations = []string{"x/held"}, annotations
	b.ok(b.Update(b.t.Context(), f))
	b.ok(b.Delete(b.t.Context(), f))
	b.ok(b.Get(b.t.Context(), client.ObjectKeyFromObject(f), f))
}

// byAddress is a lost host's grant, and the Fence that cuts the host off by its address.
func byAddress(t *testing.T) (b *betweenCells, r *fenceReconciler, f *runtimev1alpha1.Fence) {
	t.Helper()
	b = newBetweenCells(t)
	b.backend.BlockByAddress()
	base, va := b.onHost()
	f = b.cutOff(base, va, 7)
	if e := runtimev1alpha1.EnforcerStatus(f, testEnforcer); e.Block != "" {
		t.Fatalf("before the Fence is Complete the entry says %s", e.Block)
	}
	return b, b.inCell(va), f
}

func (b *betweenCells) block(f *runtimev1alpha1.Fence, want runtimev1alpha1.FenceBlock, writes bool, when string) {
	b.t.Helper()
	if got := runtimev1alpha1.BlockOf(f, testEnforcer); got != want {
		b.t.Errorf("%s: %q, want %s: %+v", when, got, want, f.Status.Enforcers)
	}
	if b.backend.CanWrite("host-a1") != writes {
		b.t.Errorf("%s: the old client may write: %v, want %v", when, !writes, writes)
	}
}

// TestABlockByAddressStands: until the host let go, as the Fence says it now, whatever else
// is said of it. Then it is lifted, and nobody asks again.
func TestABlockByAddressStands(t *testing.T) {
	b, r, f := byAddress(t)
	b.pass(r, f)
	b.block(f, "", false, "before it is Complete")

	b.complete(f)
	res, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(f)})
	if again := askAgain * r.resync; err != nil || res.RequeueAfter < again || res.RequeueAfter > again*6/5 {
		t.Errorf("%v, %v: want the question again after %v, or a little later", res, err, again)
	}
	b.ok(b.Get(t.Context(), client.ObjectKeyFromObject(f), f))
	b.block(f, runtimev1alpha1.FenceBlockStands, false, "once it is Complete")
	if e := runtimev1alpha1.EnforcerStatus(f, testEnforcer); !strings.Contains(e.Message, "192.0.2.1") || e.Phase != runtimev1alpha1.FenceEnforcerEnforced {
		t.Errorf("entry %+v, want Enforced, and the address that is cut off", e)
	}

	b.healthy(f, false, f.Generation)
	b.pass(r, f)
	b.block(f, runtimev1alpha1.FenceBlockStands, false, "the host is there, and holds something")
	b.healthy(f, true, f.Generation-1)
	b.pass(r, f)
	b.block(f, runtimev1alpha1.FenceBlockStands, false, "it let go before the spec changed")
	b.healthy(f, true, f.Generation)
	b.pass(r, f)
	b.block(f, runtimev1alpha1.FenceBlockLifted, true, "it let go")

	r.volumes = nil // whoever calls now panics
	b.pass(r, f)
}

// TestADeletedFence: the operator's word that the host is off lifts once they delete the
// Fence, and not before. A lost cell's confirmation never does.
func TestADeletedFence(t *testing.T) {
	off := map[string]string{runtimev1alpha1.AnnotationHostExclusionConfirmed: "powered off"}
	t.Run("confirmed", func(t *testing.T) {
		b, r, f := byAddress(t)
		f.Annotations = off
		b.ok(b.Update(t.Context(), f))
		b.complete(f)
		b.pass(r, f)
		b.block(f, runtimev1alpha1.FenceBlockStands, false, "confirmed, and not deleted")
		b.deleted(f, off)
		b.pass(r, f)
		b.block(f, runtimev1alpha1.FenceBlockLifted, true, "confirmed and deleted")
	})
	t.Run("nobody says anything", func(t *testing.T) {
		b, r, f := byAddress(t)
		b.complete(f)
		b.deleted(f, map[string]string{runtimev1alpha1.AnnotationHostExclusionConfirmed: " "})
		b.pass(r, f)
		b.block(f, runtimev1alpha1.FenceBlockStands, false, "deleted alone")
	})
	t.Run("the cell is cut off", func(t *testing.T) {
		b, r, f := byAddress(t)
		f.Spec.CellLost = true
		b.ok(b.Update(t.Context(), f))
		b.complete(f)
		b.deleted(f, nil)
		b.pass(r, f)
		b.block(f, runtimev1alpha1.FenceBlockStands, false, "that the cell is cut off")
	})
}

// TestAForcedEnd: it lifts whatever the host does. Before the Fence was enforced it records
// the epoch, and sets no block. The order does nothing to a Fence that nobody deleted.
func TestAForcedEnd(t *testing.T) {
	force := map[string]string{runtimev1alpha1.AnnotationForceLift: "7"}
	t.Run("of a Complete Fence", func(t *testing.T) {
		b, r, f := byAddress(t)
		f.Annotations = force
		b.ok(b.Update(t.Context(), f))
		b.complete(f)
		b.pass(r, f)
		b.block(f, runtimev1alpha1.FenceBlockStands, false, "ordered, and not deleted")
		b.deleted(f, force)
		b.pass(r, f)
		b.block(f, runtimev1alpha1.FenceBlockLifted, true, "ordered and deleted")
	})
	t.Run("before it was enforced", func(t *testing.T) {
		b := newBetweenCells(t)
		b.backend.BlockByAddress()
		base, va := b.onHost()
		f := &runtimev1alpha1.Fence{ObjectMeta: metav1.ObjectMeta{Namespace: va.Namespace, Name: "f", UID: "f", Generation: 1}, Spec: runtimev1alpha1.FenceSpec{
			MachineRef: runtimev1alpha1.MachineReference{Name: "web", UID: "m-uid"}, Epoch: 7, Reason: runtimev1alpha1.FenceReasonHostLost,
			AssignmentRef: &runtimev1alpha1.AssignmentReference{Name: "web", UID: base.Spec.InstanceUID},
			Volumes:       []runtimev1alpha1.FenceVolume{{VolumeUID: "v-uid", Pool: testPool, UpToEpoch: va.Spec.Epoch}},
			Enforcers:     []string{testEnforcer}, HostExclusionRequired: true}} // no address: the Fence itself would wait
		b.ok(b.Create(t.Context(), f))
		b.deleted(f, force)
		b.pass(b.inCell(va), f)
		if !runtimev1alpha1.Enforced(f, testEnforcer) {
			t.Errorf("entry %+v, want Enforced", f.Status.Enforcers)
		}
		b.block(f, runtimev1alpha1.FenceBlockLifted, true, "forced")
		if got := b.backend.FencedUpTo("v-uid"); got != va.Spec.Epoch {
			t.Errorf("fenced up to %d, want the epoch on record, %d", got, va.Spec.Epoch)
		}
	})
}

// TestAForcedEndThatTheBackendRefuses: as long as the epoch may not be on its record, the
// Fence is not enforced, so nothing of the Machine starts elsewhere.
func TestAForcedEndThatTheBackendRefuses(t *testing.T) {
	b, r, f := byAddress(t)
	f.Status.Enforcers = nil
	b.ok(b.Status().Update(t.Context(), f))
	b.deleted(f, map[string]string{runtimev1alpha1.AnnotationForceLift: "7"})
	r.volumes = &answers{refused: map[string]error{"v-uid": status.Error(codes.InvalidArgument, "no such call")}}
	if res, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(f)}); err != nil || res.RequeueAfter != r.resync {
		t.Errorf("%v, %v: want it tried again soon", res, err)
	}
	b.ok(b.Get(t.Context(), client.ObjectKeyFromObject(f), f))
	if e := runtimev1alpha1.EnforcerStatus(f, testEnforcer); e == nil || e.Phase != runtimev1alpha1.FenceEnforcerFailed || e.Block != "" || !strings.Contains(e.Message, "no such call") {
		t.Errorf("entry %+v, want Failed, with what the backend said", e)
	}
}

// TestAForcedEndOfABlockThatIsNobodys: the backend has the epoch on record, and leaves a
// block to its operator. The Fence is enforced, and says what to do; it is not asked soon.
func TestAForcedEndOfABlockThatIsNobodys(t *testing.T) {
	b, r, f := byAddress(t)
	f.Status.Enforcers = nil
	b.ok(b.Status().Update(t.Context(), f))
	b.deleted(f, map[string]string{runtimev1alpha1.AnnotationForceLift: "7"})
	r.volumes = &answers{of: map[string]*volumeruntimev1alpha1.UnfenceResponse{"v-uid": {Block: volumeruntimev1alpha1.FenceBlock_FENCE_BLOCK_STANDS, Message: "end it with a command"}}}
	if res, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(f)}); err != nil || res.RequeueAfter < askAgain*r.resync {
		t.Errorf("%v, %v: want the question again only after %v", res, err, askAgain*r.resync)
	}
	b.ok(b.Get(t.Context(), client.ObjectKeyFromObject(f), f))
	if e := runtimev1alpha1.EnforcerStatus(f, testEnforcer); e == nil || e.Phase != runtimev1alpha1.FenceEnforcerEnforced || e.Block != runtimev1alpha1.FenceBlockStands || !strings.Contains(e.Message, "end it with a command") {
		t.Errorf("entry %+v, want Enforced, and what the backend says of the block", e)
	}
}

// answers is a backend that says answer, or err, for each volume it is asked about.
type answers struct {
	volumeruntimev1alpha1.VolumeRuntimeClient
	of map[string]*volumeruntimev1alpha1.UnfenceResponse
	// refused are the volumes that it answers with err.
	refused map[string]error
	asked   []*volumeruntimev1alpha1.UnfenceRequest
}

func (a *answers) Unfence(_ context.Context, req *volumeruntimev1alpha1.UnfenceRequest, _ ...grpc.CallOption) (*volumeruntimev1alpha1.UnfenceResponse, error) {
	a.asked = append(a.asked, req)
	return a.of[req.GetVolumeId()], a.refused[req.GetVolumeId()]
}

// TestWhatStandsOfSeveralVolumes: the entry says the most that stands of any volume, and
// what the library does not know may stand.
func TestWhatStandsOfSeveralVolumes(t *testing.T) {
	says := func(b volumeruntimev1alpha1.FenceBlock) *volumeruntimev1alpha1.UnfenceResponse {
		return &volumeruntimev1alpha1.UnfenceResponse{Block: b, Message: "because"}
	}
	stands, itself, lifted := says(volumeruntimev1alpha1.FenceBlock_FENCE_BLOCK_STANDS), says(volumeruntimev1alpha1.FenceBlock_FENCE_BLOCK_ENDS_BY_ITSELF), says(volumeruntimev1alpha1.FenceBlock_FENCE_BLOCK_LIFTED)
	for name, tc := range map[string]struct {
		a, b *volumeruntimev1alpha1.UnfenceResponse
		err  error // of b
		want runtimev1alpha1.FenceBlock
		says string
	}{
		"both lifted":                 {a: lifted, b: lifted, want: runtimev1alpha1.FenceBlockLifted},
		"one ends by itself":          {a: itself, b: lifted, want: runtimev1alpha1.FenceBlockEndsByItself, says: "volume a: because"},
		"the other one does":          {a: lifted, b: itself, want: runtimev1alpha1.FenceBlockEndsByItself, says: "volume b: because"},
		"one stands":                  {a: stands, b: itself, want: runtimev1alpha1.FenceBlockStands, says: "volume b: because"},
		"the other one stands":        {a: itself, b: stands, want: runtimev1alpha1.FenceBlockStands, says: "volume a: because"},
		"one is gone":                 {a: lifted, err: status.Error(codes.NotFound, "no volume"), want: runtimev1alpha1.FenceBlockLifted},
		"a backend that says nothing": {a: lifted, b: says(0), want: runtimev1alpha1.FenceBlockStands, says: "did not say"},
		"one that says something new": {a: lifted, b: says(9), want: runtimev1alpha1.FenceBlockStands, says: "did not say"},
		"one that refuses":            {a: lifted, err: status.Error(codes.InvalidArgument, "no such call"), want: runtimev1alpha1.FenceBlockStands, says: "no such call"},
		"one that is away":            {a: lifted, err: status.Error(codes.Unavailable, "away")},
	} {
		t.Run(name, func(t *testing.T) {
			f := &runtimev1alpha1.Fence{Spec: runtimev1alpha1.FenceSpec{Volumes: []runtimev1alpha1.FenceVolume{{VolumeUID: "a", Pool: testPool, UpToEpoch: 1}, {VolumeUID: "b", Pool: testPool, UpToEpoch: 1}}}}
			r := &fenceReconciler{pool: testPool, callTimeout: DefaultCallTimeout, volumes: &answers{of: map[string]*volumeruntimev1alpha1.UnfenceResponse{"a": tc.a, "b": tc.b}, refused: map[string]error{"b": tc.err}}}
			got, answered, message, err := r.unfence(t.Context(), f)
			if clear := tc.err == nil || status.Code(tc.err) == codes.NotFound; answered != (clear && tc.says != "did not say") {
				t.Errorf("answered %v", answered)
			}
			if got != tc.want || (err != nil) != (tc.want == "") || !strings.Contains(message, tc.says) {
				t.Errorf("%q, %q, %v: want %q with %q", got, message, err, tc.want, tc.says)
			}
		})
	}
}

// TestUnfenceRequests: which word lifts what. The cell's own Fences of an assignment go with
// central's only if every host let go, or by force: an operator's confirmation is about
// one host.
func TestUnfenceRequests(t *testing.T) {
	now := metav1.Now()
	letGo := metav1.Condition{Type: runtimev1alpha1.ConditionHostHealthy, Status: metav1.ConditionTrue, Reason: runtimev1alpha1.ReasonHostLetGo, ObservedGeneration: 3}
	confirmed, forced := map[string]string{runtimev1alpha1.AnnotationHostExclusionConfirmed: "off"}, map[string]string{runtimev1alpha1.AnnotationForceLift: "7"}
	for name, tc := range map[string]struct {
		change             func(*runtimev1alpha1.Fence)
		letGo, force, ends bool
	}{
		"nothing":                   {change: func(*runtimev1alpha1.Fence) {}},
		"let go":                    {change: func(f *runtimev1alpha1.Fence) { f.Status.Conditions = []metav1.Condition{letGo} }, letGo: true, ends: true},
		"confirmed":                 {change: func(f *runtimev1alpha1.Fence) { f.Annotations = confirmed }},
		"confirmed and deleted":     {change: func(f *runtimev1alpha1.Fence) { f.Annotations, f.DeletionTimestamp = confirmed, &now }, letGo: true},
		"forced":                    {change: func(f *runtimev1alpha1.Fence) { f.Annotations = forced }},
		"forced and deleted":        {change: func(f *runtimev1alpha1.Fence) { f.Annotations, f.DeletionTimestamp = forced, &now }, force: true, ends: true},
		"of another epoch":          {change: func(f *runtimev1alpha1.Fence) { f.Spec.Epoch, f.Annotations, f.DeletionTimestamp = 8, forced, &now }},
		"the cell is lost, deleted": {change: func(f *runtimev1alpha1.Fence) { f.Spec.CellLost, f.DeletionTimestamp = true, &now }},
	} {
		t.Run(name, func(t *testing.T) {
			f := &runtimev1alpha1.Fence{ObjectMeta: metav1.ObjectMeta{Generation: 3}, Spec: runtimev1alpha1.FenceSpec{Epoch: 7, DelegatedUpToEpoch: 1007, Reason: runtimev1alpha1.FenceReasonCellLost,
				AssignmentRef: &runtimev1alpha1.AssignmentReference{Name: "web.e7", UID: "a"},
				Volumes:       []runtimev1alpha1.FenceVolume{{VolumeUID: "v", Pool: testPool, UpToEpoch: 1009}, {VolumeUID: "w", Pool: "other", UpToEpoch: 1010}}}}
			tc.change(f)
			got := UnfenceRequests(f, testPool)
			if len(got) != 1 {
				t.Fatalf("%d requests, want that of the pool's volume", len(got))
			}
			req := got[0]
			if req.GetVolumeId() != "v" || req.GetUpToEpoch() != 1009 || req.GetHostLetGo() != tc.letGo || req.GetForced() != tc.force || (req.GetEndsDelegation() != nil) != tc.ends {
				t.Errorf("request %v, want host_let_go %v, forced %v, ends_delegation %v", req, tc.letGo, tc.force, tc.ends)
			}
			if tc.ends && (req.GetEndsDelegation().GetAssignmentUid() != "a" || req.GetEndsDelegation().GetUpToEpoch() != 1009) {
				t.Errorf("ends %v, want assignment a up to 1009", req.GetEndsDelegation())
			}
		})
	}
}
