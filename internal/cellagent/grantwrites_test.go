// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellagent_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	runtimeac "github.com/ectobase/ectobase/client-go/applyconfigurations/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/applyutil"
	"github.com/ectobase/ectobase/internal/cellagent"
)

type grantFixture struct {
	central, pool client.Client
	agent         *cellagent.Reconciler
	assignment    *runtimev1alpha1.MachineInstance
	network       *runtimev1alpha1.NetworkAttachment
	deliver       func(wantMain, wantStatus int)
}

// Count applies at the client. Even an apply that leaves the resource
// version unchanged costs the apiserver a request.
func newGrantFixture(t *testing.T, disks int) grantFixture {
	t.Helper()
	ref := &runtimev1alpha1.CellObjectReference{Name: "cell-a", UID: "u-cell"}
	a := assignmentCopy(func(a *runtimev1alpha1.MachineInstance) {
		a.UID, a.Labels, a.Spec.CellRef, a.Status.Execution = "c-asg", map[string]string{runtimev1alpha1.LabelCell: ref.Name}, ref, nil
		a.Spec.Volumes = nil
	})
	net := baseEth0()
	net.UID, net.Spec.CellRef, net.Status.Phase = "c-eth0", ref, runtimev1alpha1.GrantPhaseReady
	delete(net.Labels, runtimev1alpha1.LabelCentralUID)
	net.Spec.DeviceKinds = []runtimev1alpha1.DeviceKind{runtimev1alpha1.DeviceKindTAP, runtimev1alpha1.DeviceKindVhostUser}
	net.Spec.BackendRef = &runtimev1alpha1.TypedObjectReference{Kind: "Test", Name: "link"}
	originals := []client.Object{a, net}
	// Give the copies UIDs, which the fake does not assign on creation.
	copies := []client.Object{assignmentCopy(func(a *runtimev1alpha1.MachineInstance) {
		a.Status = runtimev1alpha1.MachineInstanceStatus{}
	}), baseEth0()}
	for i := range disks {
		name := fmt.Sprintf("disk-%d", i)
		disk := baseDisk()
		disk.Name, disk.Spec.Volume, disk.Spec.CellRef = a.Name+"."+name, name, ref
		disk.UID, disk.Status.Phase = types.UID("c-"+name), runtimev1alpha1.GrantPhaseReady
		delete(disk.Labels, runtimev1alpha1.LabelCentralUID)
		a.Spec.Volumes = append(a.Spec.Volumes, runtimev1alpha1.InstanceVolume{Name: name, AttachmentName: disk.Name})
		originals = append(originals, disk)
		replica := disk.DeepCopy()
		replica.Labels[runtimev1alpha1.LabelCentralUID] = string(disk.UID)
		replica.UID, replica.Status = types.UID("cell-"+name), runtimev1alpha1.VolumeAttachmentStatus{}
		copies = append(copies, replica)
	}
	// The originals already have the hold that precedes delivery.
	for _, g := range originals[1:] {
		g.SetFinalizers([]string{runtimev1alpha1.FinalizerCellAgent})
	}
	var main, status int
	count := func(obj runtime.ApplyConfiguration, counter *int) {
		t.Helper()
		var uid *types.UID
		var name string
		switch grant := obj.(type) {
		case *runtimeac.NetworkAttachmentApplyConfiguration:
			uid, name = grant.UID, *grant.Name
		case *runtimeac.VolumeAttachmentApplyConfiguration:
			uid, name = grant.UID, *grant.Name
		default:
			return
		}
		if want := types.UID("cell-" + strings.TrimPrefix(name, a.Name+".")); uid == nil || *uid != want {
			t.Fatalf("the update of %s must name copy %s", name, want)
		}
		*counter++
	}
	central := fakeCell(originals...)
	pool := interceptor.NewClient(fakeCell(copies...), interceptor.Funcs{
		Apply: func(ctx context.Context, c client.WithWatch, obj runtime.ApplyConfiguration, opts ...client.ApplyOption) error {
			if grant, ok := obj.(*runtimeac.VolumeAttachmentApplyConfiguration); ok && *grant.Name == "web.e5.extra" && grant.UID == nil {
				// Supply the UID a real server returns on the first apply.
				fresh := &runtimev1alpha1.VolumeAttachment{}
				if err := applyutil.Convert(grant.WithUID("cell-extra"), fresh); err != nil {
					return err
				}
				count(obj, &main)
				return c.Create(ctx, fresh)
			}
			count(obj, &main)
			return c.Apply(ctx, obj, opts...)
		},
		SubResourceApply: func(ctx context.Context, c client.Client, sub string, obj runtime.ApplyConfiguration, opts ...client.SubResourceApplyOption) error {
			count(obj, &status)
			return c.SubResource(sub).Apply(ctx, obj, opts...)
		},
	})
	r := &cellagent.Reconciler{Central: cellagent.Indexed(central), CentralReader: central, Pool: cellagent.Indexed(pool), PoolReader: pool, CellName: ref.Name}
	deliver := func(wantMain, wantStatus int) {
		t.Helper()
		main, status = 0, 0
		if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(a)}); err != nil {
			t.Fatal(err)
		}
		if main != wantMain || status != wantStatus {
			t.Fatalf("grant writes = %d main and %d status, want %d and %d", main, status, wantMain, wantStatus)
		}
	}
	deliver(disks+1, disks+1)
	deliver(0, 0)
	return grantFixture{central: central, pool: pool, agent: r, assignment: a, network: net, deliver: deliver}
}

// A cached grant can look current after a copy was replaced in the cell.
// The new copy has the right owner and central UID, but no status yet.
func TestGrantWritesCheckLiveCopiesBeforeActivation(t *testing.T) {
	f := newGrantFixture(t, 1)
	key := client.ObjectKeyFromObject(f.assignment)
	copied := &runtimev1alpha1.MachineInstance{}
	if err := f.pool.Get(t.Context(), key, copied); err != nil {
		t.Fatal(err)
	}
	copied.Status.Delegation = nil
	if err := f.pool.Status().Update(t.Context(), copied); err != nil {
		t.Fatal(err)
	}
	f.agent.PoolReader = interceptor.NewClient(fakeCell(), interceptor.Funcs{
		Get: func(ctx context.Context, _ client.WithWatch, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
			if err := f.pool.Get(ctx, key, obj, opts...); err != nil {
				return err
			}
			if grant, ok := obj.(*runtimev1alpha1.VolumeAttachment); ok {
				grant.UID, grant.Status = "replaced", runtimev1alpha1.VolumeAttachmentStatus{}
			}
			return nil
		},
	})
	f.deliver(0, 0)
	if err := f.pool.Get(t.Context(), key, copied); err != nil {
		t.Fatal(err)
	}
	if copied.Status.Delegation != nil {
		t.Fatal("a grant without its status let the assignment become Active")
	}
	delivery := func() *metav1.Condition {
		t.Helper()
		if err := f.central.Get(t.Context(), key, f.assignment); err != nil {
			t.Fatal(err)
		}
		return meta.FindStatusCondition(f.assignment.Status.Conditions, runtimev1alpha1.ConditionDelivered)
	}
	blocked := delivery()
	if blocked == nil || blocked.Status != metav1.ConditionFalse || blocked.Reason != runtimev1alpha1.ReasonWaitingForGrants ||
		!strings.Contains(blocked.Message, "web.e5.disk-0") || !strings.Contains(blocked.Message, "status") {
		t.Fatalf("delivery must name the missing grant status, got %+v", blocked)
	}
	f.agent.PoolReader = f.pool
	f.deliver(0, 0)
	if err := f.pool.Get(t.Context(), key, copied); err != nil {
		t.Fatal(err)
	}
	if copied.Status.Delegation == nil || copied.Status.Delegation.Phase != runtimev1alpha1.DelegationPhaseActive {
		t.Fatal("a complete set of grants must let the assignment become Active")
	}
	if done := delivery(); done == nil || done.Status != metav1.ConditionTrue || done.Reason != runtimev1alpha1.ReasonDelivered {
		t.Fatalf("delivery did not recover: %+v", done)
	}
}

func TestGrantWritesOnlyChangedFields(t *testing.T) {
	f := newGrantFixture(t, 1)
	central, pool, net, deliver := f.central, f.pool, f.network, f.deliver

	disk := &runtimev1alpha1.VolumeAttachment{}
	key := client.ObjectKey{Namespace: f.assignment.Namespace, Name: f.assignment.Spec.Volumes[0].AttachmentName}
	if err := central.Get(t.Context(), key, disk); err != nil {
		t.Fatal(err)
	}
	disk.Status.LiveMigrationRefusal = runtimev1alpha1.LiveMigrationRefusalClassDisallows
	disk.Status.Context = []byte("staging data")
	if err := central.Status().Update(t.Context(), disk); err != nil {
		t.Fatal(err)
	}
	deliver(0, 1)
	got := &runtimev1alpha1.VolumeAttachment{}
	if err := pool.Get(t.Context(), key, got); err != nil {
		t.Fatal(err)
	}
	if got.UID != "cell-disk-0" || got.Status.LiveMigrationRefusal != disk.Status.LiveMigrationRefusal || string(got.Status.Context) != "staging data" {
		t.Fatal("the changed status did not reach the right copy")
	}
	deliver(0, 0)

	// Provider-only fields never cross the boundary.
	disk.Status.AllowedTopology = []metav1.LabelSelector{{MatchLabels: map[string]string{"pool": "east"}}}
	if err := central.Status().Update(t.Context(), disk); err != nil {
		t.Fatal(err)
	}
	deliver(0, 0)
	if err := central.Get(t.Context(), client.ObjectKeyFromObject(net), net); err != nil {
		t.Fatal(err)
	}
	// Device kinds are a set and the backend reference stays in central.
	net.Spec.DeviceKinds[0], net.Spec.DeviceKinds[1] = net.Spec.DeviceKinds[1], net.Spec.DeviceKinds[0]
	net.Spec.BackendRef.Name = "changed"
	if err := central.Update(t.Context(), net); err != nil {
		t.Fatal(err)
	}
	deliver(0, 0)
	net.Status.LiveMigration = true
	net.Status.Conditions = []metav1.Condition{
		{Type: runtimev1alpha1.ConditionReady, Status: metav1.ConditionTrue, Reason: "Connected", LastTransitionTime: metav1.Now()},
		{Type: "ProviderAvailable", Status: metav1.ConditionTrue, Reason: "Available", LastTransitionTime: metav1.Now()},
	}
	if err := central.Status().Update(t.Context(), net); err != nil {
		t.Fatal(err)
	}
	deliver(0, 1)
	n := &runtimev1alpha1.NetworkAttachment{}
	if err := pool.Get(t.Context(), client.ObjectKeyFromObject(net), n); err != nil {
		t.Fatal(err)
	}
	if !n.Status.LiveMigration || len(n.Status.Conditions) != 1 || n.Status.Conditions[0].Type != runtimev1alpha1.ConditionReady {
		t.Fatal("the copy needs live migration and only the Ready condition")
	}
	deliver(0, 0)

	disk.Labels["test.ectobase.dev/tier"] = "fast"
	if err := central.Update(t.Context(), disk); err != nil {
		t.Fatal(err)
	}
	deliver(1, 0)
	if err := pool.Get(t.Context(), key, got); err != nil {
		t.Fatal(err)
	}
	if got.Labels["test.ectobase.dev/tier"] != "fast" || string(got.Status.Context) != "staging data" {
		t.Fatal("a label change must keep the staged grant")
	}
	deliver(0, 0)

	// Clearing a field previously sent by the agent must still reach the cell.
	disk.Status.Context, disk.Status.LiveMigrationRefusal = nil, ""
	if err := central.Status().Update(t.Context(), disk); err != nil {
		t.Fatal(err)
	}
	net.Status.LiveMigration, net.Status.Conditions = false, nil
	if err := central.Status().Update(t.Context(), net); err != nil {
		t.Fatal(err)
	}
	deliver(0, 2)
	deliver(0, 0)

	// A cell-local label is not a reason to write the grant again.
	if err := pool.Patch(t.Context(), got, client.RawPatch(types.MergePatchType, []byte(`{"metadata":{"labels":{"local.ectobase.dev/note":"keep"}}}`))); err != nil {
		t.Fatal(err)
	}
	deliver(0, 0)
}

func TestActiveAssignmentWaitsForItsOwnNewDisk(t *testing.T) {
	ctx := t.Context()
	f := newGrantFixture(t, 1)
	a := f.assignment
	key := client.ObjectKeyFromObject(a)
	if err := f.central.Get(ctx, key, a); err != nil {
		t.Fatal(err)
	}
	disk := baseDisk()
	disk.Name, disk.UID, disk.Spec.Volume, disk.Spec.CellRef = "web.e5.extra", "other-disk", "extra", a.Spec.CellRef
	disk.Spec.InstanceUID, disk.Status.Phase = "earlier-asg", runtimev1alpha1.GrantPhaseReady
	if err := f.central.Create(ctx, disk); err != nil {
		t.Fatal(err)
	}
	old := disk.DeepCopy()
	old.Labels[runtimev1alpha1.LabelCentralUID] = string(disk.UID)
	old.ResourceVersion, old.UID = "", "other-copy"
	old.Finalizers = []string{"test.ectobase.dev/held"}
	if err := f.pool.Create(ctx, old); err != nil {
		t.Fatal(err)
	}
	a.Spec.Volumes = append(a.Spec.Volumes, runtimev1alpha1.InstanceVolume{Name: "extra", AttachmentName: disk.Name})
	a.Generation++
	if err := f.central.Update(ctx, a); err != nil {
		t.Fatal(err)
	}
	condition := func() *metav1.Condition {
		t.Helper()
		if err := f.central.Get(ctx, key, a); err != nil {
			t.Fatal(err)
		}
		return meta.FindStatusCondition(a.Status.Conditions, runtimev1alpha1.ConditionDelivered)
	}
	f.deliver(0, 0)
	if c := condition(); c == nil || c.Status != metav1.ConditionFalse || c.ObservedGeneration != a.Generation ||
		c.Reason != runtimev1alpha1.ReasonWaitingForGrants || !strings.Contains(c.Message, disk.Name) {
		t.Fatalf("want a wait for the extra disk at generation %d, got %+v", a.Generation, c)
	}
	if err := f.central.Delete(ctx, disk); err != nil {
		t.Fatal(err)
	}
	disk.ResourceVersion, disk.UID, disk.Spec.InstanceUID = "", "c-extra", a.UID
	if err := f.central.Create(ctx, disk); err != nil {
		t.Fatal(err)
	}
	f.deliver(0, 0)
	if c := condition(); c == nil || c.Status != metav1.ConditionFalse || !strings.Contains(c.Message, disk.Name) {
		t.Fatalf("want a wait while the earlier copy holds the name, got %+v", c)
	}
	if err := f.pool.Get(ctx, client.ObjectKeyFromObject(old), old); err != nil || old.DeletionTimestamp.IsZero() {
		t.Fatalf("the old copy is not on its way out: %v", err)
	}
	old.Finalizers = nil
	if err := f.pool.Update(ctx, old); err != nil {
		t.Fatal(err)
	}
	f.deliver(1, 1)
	if c := condition(); c == nil || c.Status != metav1.ConditionTrue || c.ObservedGeneration != a.Generation {
		t.Fatalf("delivery did not recover: %+v", c)
	}
}

// Attaching and detaching one more disk leaves the other twenty alone.
func TestGrantWritesWithTwentyDisks(t *testing.T) {
	f := newGrantFixture(t, 20)
	central, pool, a, deliver := f.central, f.pool, f.assignment, f.deliver
	got := &runtimev1alpha1.VolumeAttachment{}
	extra := baseDisk()
	extra.Name, extra.UID, extra.Spec.Volume, extra.Spec.CellRef = "web.e5.extra", "c-extra", "extra", a.Spec.CellRef
	delete(extra.Labels, runtimev1alpha1.LabelCentralUID)
	extra.Status.Phase, extra.Finalizers = runtimev1alpha1.GrantPhaseReady, []string{runtimev1alpha1.FinalizerCellAgent}
	if err := central.Create(t.Context(), extra); err != nil {
		t.Fatal(err)
	}
	if err := central.Get(t.Context(), client.ObjectKeyFromObject(a), a); err != nil {
		t.Fatal(err)
	}
	a.Spec.Volumes = append(a.Spec.Volumes, runtimev1alpha1.InstanceVolume{Name: "extra", AttachmentName: extra.Name})
	if err := central.Update(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	deliver(1, 1)
	extraKey := client.ObjectKeyFromObject(extra)
	if err := pool.Get(t.Context(), extraKey, got); err != nil || got.UID != "cell-extra" || got.Status.Phase != runtimev1alpha1.GrantPhaseReady {
		t.Fatalf("the extra copy did not become ready: %v", err)
	}
	deliver(0, 0)
	if err := central.Get(t.Context(), client.ObjectKeyFromObject(a), a); err != nil {
		t.Fatal(err)
	}
	a.Spec.Volumes = a.Spec.Volumes[:20]
	if err := central.Update(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	if err := central.Delete(t.Context(), extra); err != nil {
		t.Fatal(err)
	}
	deliver(0, 0)
	if err := pool.Get(t.Context(), extraKey, got); !apierrors.IsNotFound(err) {
		t.Fatalf("the extra grant is still in the cell: %v", err)
	}
}
