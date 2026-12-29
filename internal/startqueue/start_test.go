// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package startqueue_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/priorityqueue"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/startqueue"
	"github.com/ectobase/ectobase/internal/testenv"
)

func key(name string) reconcile.Request {
	return reconcile.Request{NamespacedName: client.ObjectKey{Namespace: "tenant", Name: name}}
}

func machine(name string) *computev1alpha1.Machine {
	return &computev1alpha1.Machine{ObjectMeta: metav1.ObjectMeta{Namespace: "tenant", Name: name}}
}

func runningQueue(opts controller.Options) priorityqueue.PriorityQueue[reconcile.Request] {
	q := opts.NewQueue("", nil).(priorityqueue.PriorityQueue[reconcile.Request])
	q.Add(key("initial"))
	first, _ := q.Get()
	q.Done(first)
	return q
}

func machines(t *testing.T, objects ...client.Object) priorityqueue.PriorityQueue[reconcile.Request] {
	t.Helper()
	cache := fake.NewClientBuilder().WithScheme(testenv.Scheme()).WithObjects(objects...).Build()
	q := runningQueue(startqueue.Machines(controller.Options{}, cache))
	t.Cleanup(q.ShutDown)
	return q
}

func take(t *testing.T, q priorityqueue.PriorityQueue[reconcile.Request], want string) int {
	t.Helper()
	synctest.Wait()
	next, p, _ := q.GetWithPriority()
	q.Done(next)
	if next != key(want) {
		t.Fatalf("got %s, want %s", next, want)
	}
	return p
}

func checkOrder(t *testing.T, q priorityqueue.PriorityQueue[reconcile.Request], order ...string) {
	t.Helper()
	for _, name := range order {
		take(t, q, name)
	}
}

// A release already waits, so every object gets considered for an
// earlier turn. Only web needs to start.
func webFirst(t *testing.T, queue func(controller.Options, client.Reader) controller.Options, objects ...client.Object) {
	t.Helper()
	cache := fake.NewClientBuilder().WithScheme(testenv.Scheme()).WithObjects(objects...).Build()
	q := runningQueue(queue(controller.Options{}, cache))
	defer q.ShutDown()
	q.Add(key("release"))
	order := []string{"web", "release"}
	for _, obj := range objects {
		q.Add(key(obj.GetName()))
		if obj.GetName() != "web" {
			order = append(order, obj.GetName())
		}
	}
	checkOrder(t, q, order...)
}

func TestAStartPassesDiskWorkOnRunningMachines(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db := machine("db")
		db.Status.ExecutionEpoch = 2
		webFirst(t, startqueue.Machines, db, machine("web"))
	})
}

func TestDiskReleaseGetsATurnWhileMachinesKeepStarting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := machines(t, machine("web"))
		q.Add(key("release"))
		for i := 0; i <= 4; i++ {
			q.AddWithOpts(priorityqueue.AddOpts{}, key("web"))
			synctest.Wait()
			next, _, _ := q.GetWithPriority()
			q.Done(next)
			if next == key("release") {
				if i == 0 {
					t.Fatal("web should have had the first turn")
				}
				return
			}
		}
		t.Fatal("more than four start passes in a row while a release waits")
	})
}

func TestWaitingStartsContinueAfterADiskTurn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := machines(t, machine("a"), machine("b"), machine("c"), machine("d"), machine("e"), machine("f"))
		q.Add(key("detach"))
		q.Add(key("attach"))
		q.Add(key("release"))
		for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
			q.Add(key(name))
		}
		// All six arrive together. No new event wakes the last two.
		checkOrder(t, q, "a", "b", "c", "d", "detach", "e", "f", "attach", "release")
	})
}

func TestShutdownStopsDispatchingReadyAndDelayedWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := machines(t, machine("web"))
		q.Add(key("disk"))
		q.Add(key("web"))
		q.AddAfter(key("later"), time.Second)
		q.ShutDown()
		if got, _, closed := q.GetWithPriority(); !closed {
			q.Done(got)
			t.Fatalf("got %s after shutdown", got)
		}
	})
}

func TestAnEarlierEventConsumesOnlyItsOwnDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := machines(t, machine("web"))
		for _, delayFirst := range []bool{false, true} {
			for _, delayed := range []bool{delayFirst, !delayFirst} {
				if delayed {
					q.AddWithOpts(priorityqueue.AddOpts{Priority: new(2), After: time.Second}, key("web"))
				} else {
					q.Add(key("web"))
				}
			}
			synctest.Wait()
			if q.Len() != 1 {
				t.Fatal("the immediate event did not wake the request")
			}
			if p := take(t, q, "web"); p != 2 {
				t.Fatalf("got priority %d, want the caller's 2", p)
			}
			q.AddAfter(key("web"), 3*time.Second)
			time.Sleep(2 * time.Second)
			synctest.Wait()
			if q.Len() != 0 {
				t.Fatal("the old timer woke the next pass")
			}
			time.Sleep(time.Second)
			if p := take(t, q, "web"); p != 0 {
				t.Fatalf("got priority %d, want a fresh pass", p)
			}
		}
	})
}

func TestTheStartPriorityIsForOneEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := machines(t, machine("web"))

		q.Add(key("release"))
		q.AddWithOpts(priorityqueue.AddOpts{}, key("web"))
		p := take(t, q, "web")

		// The controller carries the returned priority into a retry.
		q.AddWithOpts(priorityqueue.AddOpts{Priority: &p, RateLimited: true}, key("web"))
		synctest.Wait()
		if q.Len() != 1 {
			t.Fatal("retry lost the controller's backoff")
		}
		time.Sleep(time.Second)
		take(t, q, "release")
		take(t, q, "web")

		// The initial list and resync events stay behind normal work.
		q.AddWithOpts(priorityqueue.AddOpts{Priority: new(handler.LowPriority)}, key("web"))
		q.Add(key("release"))
		take(t, q, "release")
		if p := take(t, q, "web"); p != handler.LowPriority {
			t.Fatalf("resync priority %d, want %d", p, handler.LowPriority)
		}
		q.AddWithOpts(priorityqueue.AddOpts{Priority: new(2)}, key("web"))
		if p := take(t, q, "web"); p != 2 {
			t.Fatalf("explicit priority %d, want 2", p)
		}
		for _, explicitFirst := range []bool{false, true} {
			q.Add(key("release"))
			for _, explicit := range []bool{explicitFirst, !explicitFirst} {
				if explicit {
					q.AddWithOpts(priorityqueue.AddOpts{Priority: new(1)}, key("web"))
				} else {
					q.Add(key("web"))
				}
			}
			if p := take(t, q, "web"); p != 1 {
				t.Errorf("explicit priority first %t: got %d, want 1", explicitFirst, p)
			}
			take(t, q, "release")
		}
	})
}

func TestOnlyMachinesThatWantToRunGoFirst(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		off, deleting, running := machine("off"), machine("deleting"), machine("running")
		off.Spec.Power = computev1alpha1.PowerOff
		deleting.DeletionTimestamp, deleting.Finalizers = new(metav1.Now()), []string{"example.com/stop"}
		running.Status.State = computev1alpha1.MachineStateRunning
		q := machines(t, off, deleting, running)
		q.Add(key("release"))
		q.AddWithOpts(priorityqueue.AddOpts{}, key("off"), key("deleting"), key("running"), key("missing"))
		synctest.Wait()
		got, _, _ := q.GetWithPriority()
		q.Done(got)
		if got != key("release") {
			t.Fatalf("%s went ahead of a release", got)
		}
	})
}

func TestAStartKeepsOneKeyWhileTheWorkerIsBusy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := machines(t, machine("web"))
		q.Add(key("web"))
		web, _ := q.Get()
		q.Add(key("first"))
		q.Add(key("second"))
		q.Add(web)
		q.Add(web)
		synctest.Wait()
		first, _ := q.Get()
		if first != key("first") {
			t.Fatalf("got %s, want first while web is in progress", first)
		}
		q.Done(first)
		q.Done(web)
		synctest.Wait()
		next, _ := q.Get()
		if next != web {
			t.Fatalf("got %s, want the next pass of web", next)
		}
		q.Done(next)
		last, _ := q.Get()
		q.Done(last)
		if last != key("second") || q.Len() != 0 {
			t.Fatalf("last key %s, %d more, want only second", last, q.Len())
		}
	})
}

func TestAStartWakesBeforeDiskChangesArrive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := machines(t, machine("web"))
		q.Add(key("web"))
		web, _ := q.Get()
		// A grant arrives while the first pass is still busy. The queue
		// cannot offer web to another worker until this one calls Done.
		q.Add(web)
		q.Add(key("attach"))
		q.Add(key("detach"))
		q.Done(web)
		checkOrder(t, q, "web", "attach", "detach")
	})
}

func activeAssignment(name string) *runtimev1alpha1.MachineInstance {
	return &runtimev1alpha1.MachineInstance{
		ObjectMeta: metav1.ObjectMeta{Namespace: "tenant", Name: name},
		Spec:       runtimev1alpha1.MachineInstanceSpec{Role: runtimev1alpha1.RoleAssignment, Power: runtimev1alpha1.PowerOn},
		Status:     runtimev1alpha1.MachineInstanceStatus{Delegation: &runtimev1alpha1.InstanceDelegationStatus{Phase: runtimev1alpha1.DelegationPhaseActive}},
	}
}

func TestCellPlacementPrecedesDeliveryAndDiskChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db, revoked, web := activeAssignment("db"), activeAssignment("revoked"), activeAssignment("web")
		db.Status.Execution = &runtimev1alpha1.InstanceExecution{Epoch: 2}
		revoked.Status.Delegation.Phase = runtimev1alpha1.DelegationPhaseRevoked
		web.Status.Delegation = nil
		webFirst(t, startqueue.CellPlacements, db, revoked, web)
		web.Status.Delegation = &runtimev1alpha1.InstanceDelegationStatus{Phase: runtimev1alpha1.DelegationPhasePreparing}
		webFirst(t, startqueue.CellPlacements, db, revoked, web)
	})
}

func TestACellDeliversAStartingAssignmentBeforeDiskChanges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db, revoked := activeAssignment("db"), activeAssignment("revoked")
		preparing, off := activeAssignment("preparing"), activeAssignment("off")
		db.Status.Execution = &runtimev1alpha1.InstanceExecution{Epoch: 2}
		revoked.Status.Delegation.Phase = runtimev1alpha1.DelegationPhaseRevoking
		preparing.Status.Delegation = nil
		off.Spec.Power = runtimev1alpha1.PowerOff
		moving := activeAssignment("moving")
		moving.Spec.Migration = &runtimev1alpha1.InstanceMigration{ReceiveAttemptID: "attempt"}
		webFirst(t, startqueue.Assignments, db, revoked, preparing, off, moving, activeAssignment("web"))
	})
}

func TestActivationPromotesTheQueuedAssignmentUntilItsFirstExecution(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fence, release, web := activeAssignment("fence"), activeAssignment("release"), activeAssignment("web")
		fence.Status.Execution = &runtimev1alpha1.InstanceExecution{Epoch: 2, FenceReason: runtimev1alpha1.FenceReasonHostLost}
		release.Status.Execution = &runtimev1alpha1.InstanceExecution{Epoch: 2, Release: &runtimev1alpha1.ExecutionRelease{}}
		web.Status.Delegation = nil
		cache := fake.NewClientBuilder().WithScheme(testenv.Scheme()).WithStatusSubresource(web).WithObjects(fence, release, web).Build()
		q := runningQueue(startqueue.Assignments(controller.Options{}, cache))
		defer q.ShutDown()
		q.Add(key("fence"))
		q.Add(key("release"))
		q.Add(key("web"))

		// The cell agent delivers the phase after the assignment and its grants.
		web.Status.Delegation = &runtimev1alpha1.InstanceDelegationStatus{Phase: runtimev1alpha1.DelegationPhaseActive}
		if err := cache.Status().Update(t.Context(), web); err != nil {
			t.Fatal(err)
		}
		q.Add(key("web"))
		checkOrder(t, q, "web")

		web.Status.Execution = &runtimev1alpha1.InstanceExecution{Epoch: 2}
		if err := cache.Status().Update(t.Context(), web); err != nil {
			t.Fatal(err)
		}
		q.Add(key("web"))
		checkOrder(t, q, "fence", "release", "web")
	})
}

func TestFirstExecutionStillNeedsItsBootDiskBound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		web := activeAssignment("web")
		web.Labels = map[string]string{runtimev1alpha1.LabelCentralUID: "original"}
		web.Spec.MachineRef = runtimev1alpha1.MachineReference{Name: "guest", UID: "vm"}
		web.Spec.Epoch = 1
		web.Status.Execution = &runtimev1alpha1.InstanceExecution{Epoch: 2}
		x := &runtimev1alpha1.MachineInstance{
			ObjectMeta: metav1.ObjectMeta{Namespace: web.Namespace, Name: "guest.e2"},
			Spec: runtimev1alpha1.MachineInstanceSpec{
				Role: runtimev1alpha1.RoleExecution, Power: runtimev1alpha1.PowerOn,
				MachineRef: web.Spec.MachineRef, Epoch: 2,
				AssignmentRef: &runtimev1alpha1.AssignmentReference{Name: web.Name, UID: "original"},
				HostRef:       &runtimev1alpha1.HostReference{Name: "host"},
			},
			Status: runtimev1alpha1.MachineInstanceStatus{State: runtimev1alpha1.InstanceStatePending},
		}
		cache := fake.NewClientBuilder().WithScheme(testenv.Scheme()).WithStatusSubresource(web).WithObjects(web).Build()
		q := runningQueue(startqueue.FirstExecutions(controller.Options{}, cache))
		defer q.ShutDown()
		order := func(want ...string) {
			t.Helper()
			q.Add(key("disk"))
			q.Add(key("web"))
			checkOrder(t, q, want...)
		}
		order("web", "disk")
		if err := cache.Create(t.Context(), x); err != nil {
			t.Fatal(err)
		}
		web.Status.Execution.HostRef = x.Spec.HostRef
		if err := cache.Status().Update(t.Context(), web); err != nil {
			t.Fatal(err)
		}
		order("web", "disk")
		// The same execution name can still refer to the previous
		// assignment or Machine while the watches catch up.
		for _, change := range []func(*runtimev1alpha1.MachineInstanceSpec){
			func(s *runtimev1alpha1.MachineInstanceSpec) { s.AssignmentRef.UID = "earlier" },
			func(s *runtimev1alpha1.MachineInstanceSpec) { s.MachineRef.UID = "earlier" },
		} {
			original := x.Spec.DeepCopy()
			change(&x.Spec)
			if err := cache.Update(t.Context(), x); err != nil {
				t.Fatal(err)
			}
			order("disk", "web")
			x.Spec = *original
			if err := cache.Update(t.Context(), x); err != nil {
				t.Fatal(err)
			}
		}
		x.Status.State = runtimev1alpha1.InstanceStateRunning
		if err := cache.Status().Update(t.Context(), x); err != nil {
			t.Fatal(err)
		}
		order("disk", "web")
	})
}

func TestAHostStartsAPendingExecutionBeforeRepeatingDiskWork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		execution := func(name string) *runtimev1alpha1.MachineInstance {
			return &runtimev1alpha1.MachineInstance{
				ObjectMeta: metav1.ObjectMeta{Namespace: "tenant", Name: name},
				Spec: runtimev1alpha1.MachineInstanceSpec{
					Role: runtimev1alpha1.RoleExecution, Power: runtimev1alpha1.PowerOn,
					HostRef: &runtimev1alpha1.HostReference{Name: "host"},
				},
				Status: runtimev1alpha1.MachineInstanceStatus{State: runtimev1alpha1.InstanceStatePending},
			}
		}
		db, target, place, unbound := execution("db"), execution("target"), execution("place"), execution("unbound")
		db.Status.State = runtimev1alpha1.InstanceStateRunning
		target.Spec.Role = runtimev1alpha1.RoleMigrationTarget
		place.Spec.Reservation = &runtimev1alpha1.InstanceReservation{}
		unbound.Spec.HostRef = nil
		rejected := execution("rejected")
		rejected.Status.Host = "host"
		rejected.Status.Conditions = []metav1.Condition{{
			Type: runtimev1alpha1.ConditionReady, Status: metav1.ConditionFalse, Reason: runtimev1alpha1.ReasonNoFit,
		}}
		web := rejected.DeepCopy()
		web.Name, web.Spec.HostRef.Name = "web", "new-host"
		webFirst(t, startqueue.Executions, db, target, place, unbound, rejected, web)
		// Before the host has the execution, the host scheduler must place it.
		unbound.Name = "web"
		webFirst(t, startqueue.HostPlacements, db, target, place, rejected, unbound)
	})
}

// A watch can already have an event before the controller's other
// informers have synced. A Get could then wait for the missing informer.
func TestEnqueuingDuringStartupNeverWaitsForAnotherWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cache := fake.NewClientBuilder().WithScheme(testenv.Scheme()).WithInterceptorFuncs(interceptor.Funcs{
			Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
				t.Fatal("looked up a Machine before the controller started its workers")
				return nil
			},
		}).Build()
		q := startqueue.Machines(controller.Options{}, cache).NewQueue("", nil)
		defer q.ShutDown()
		q.Add(key("db"))
		q.Add(key("web"))
		if n := q.Len(); n != 2 {
			t.Fatalf("got %d requests at startup, want both", n)
		}
	})
}

func TestDuplicateEventsLeaveRoomForAnotherStart(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := machines(t, machine("web"), machine("db"))
		q.Add(key("release"))
		// The Machine and several grants can wake the same pass.
		for range 6 {
			q.Add(key("web"))
		}
		q.Add(key("db"))
		checkOrder(t, q, "web", "db", "release")
	})
}

func TestAStartLookupDoesNotHoldUpTheWorker(t *testing.T) {
	looking, took := make(chan struct{}), make(chan struct{})
	cache := fake.NewClientBuilder().WithScheme(testenv.Scheme()).WithObjects(machine("web")).WithInterceptorFuncs(interceptor.Funcs{
		Get: func(ctx context.Context, c client.WithWatch, k client.ObjectKey, o client.Object, opts ...client.GetOption) error {
			if k == key("web").NamespacedName {
				close(looking)
				select {
				case <-took:
				case <-time.After(5 * time.Second):
					t.Error("the worker waits for a lookup of another Machine")
				}
			}
			return c.Get(ctx, k, o, opts...)
		},
	}).Build()
	q := runningQueue(startqueue.Machines(controller.Options{}, cache))
	defer q.ShutDown()
	q.Add(key("release"))
	done := make(chan struct{})
	go func() {
		defer close(done)
		q.Add(key("web"))
	}()
	select {
	case <-looking:
	case <-done:
		t.Fatal("web went straight into the queue without a lookup")
	}
	first, _ := q.Get()
	close(took)
	q.Done(first)
	<-done
	if first != key("release") {
		t.Fatalf("got %s, want the release that was already waiting", first)
	}
}
