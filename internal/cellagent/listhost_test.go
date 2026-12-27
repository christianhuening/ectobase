// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellagent

import (
	"context"
	"errors"
	"testing"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	runtimeac "github.com/ectobase/ectobase/client-go/applyconfigurations/runtime/v1alpha1"
)

// Central hears that a machine runs on a host only once its list of the cell's hosts is as new
// as that: a host that has just come back is not lost any more, however little time passed since
// the last health report. By the list, central decides whether the Fence of the machine waits
// for an operator (lifecycle's onLostHost).
func TestAHostIsListedBeforeItsMachineIsReported(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	utilruntime.Must(runtimev1alpha1.AddToScheme(scheme))
	utilruntime.Must(computev1alpha1.AddToScheme(scheme))
	utilruntime.Must(coordinationv1.AddToScheme(scheme))
	ref := runtimev1alpha1.HostReference{Name: "host-1", UID: "host-uid", Generation: "g"}
	host := func(lost bool, returnedFrom string) *runtimev1alpha1.Host {
		h := &runtimev1alpha1.Host{ObjectMeta: metav1.ObjectMeta{Name: ref.Name, UID: ref.UID}}
		h.Status.HostGeneration, h.Status.ReturnedFrom = &runtimev1alpha1.HostGeneration{Name: ref.Generation}, returnedFrom
		if lost {
			meta.SetStatusCondition(&h.Status.Conditions, metav1.Condition{Type: runtimev1alpha1.ConditionLost, Status: metav1.ConditionTrue, Reason: "Test"})
		}
		return h
	}
	cellWith := func(h *runtimev1alpha1.Host) client.Client {
		return crfake.NewClientBuilder().WithScheme(scheme).WithObjects(h).Build()
	}

	for name, tt := range map[string]struct {
		// reported is the host in the last report; now and cached are what it is, and what
		// the cell agent's cache shows of it.
		reported, now, cached *runtimev1alpha1.Host
		// answers are those to the writes of the report, before every other one is done.
		answers []error
		// lost is what the list says as the machine is reported, reports how many reports
		// were written for it.
		lost, refused bool
		reports       int
	}{
		"it is back":                          {reported: host(true, ""), now: host(false, "1"), reports: 1},
		"it is back, and the cache is behind": {reported: host(true, ""), now: host(false, "1"), cached: host(true, ""), refused: true},
		"it was lost and is back, and the cache shows neither": {reported: host(false, ""), now: host(false, "1"), cached: host(false, ""), refused: true},
		"it is listed as it is":                                {reported: host(false, ""), now: host(false, "")},
		"it was lost since":                                    {reported: host(false, ""), now: host(true, ""), lost: true, reports: 1},
		"somebody else wrote the ComputeCell": {reported: host(true, ""), now: host(false, "1"), reports: 2,
			answers: []error{apierrors.NewConflict(computev1alpha1.Resource("computecells"), "cell-a", errors.New(optimisticLockMsg))}},
		"central does not take the report": {reported: host(true, ""), now: host(false, "1"), reports: 1, refused: true,
			answers: []error{errors.New("central is away")}},
	} {
		t.Run(name, func(t *testing.T) {
			inst, copied := shownCentral("", "")
			inst.Spec.Role, copied.Spec.Role = runtimev1alpha1.RoleAssignment, runtimev1alpha1.RoleAssignment
			copied.Status.Execution = &runtimev1alpha1.InstanceExecution{Epoch: 2, HostRef: &ref}

			reports, reported := 0, 0
			central := crfake.NewClientBuilder().WithScheme(scheme).
				WithObjects(inst.DeepCopy(), &computev1alpha1.ComputeCell{ObjectMeta: metav1.ObjectMeta{Name: "cell-a"}}).
				WithStatusSubresource(&runtimev1alpha1.MachineInstance{}, &computev1alpha1.ComputeCell{}).
				WithInterceptorFuncs(interceptor.Funcs{
					SubResourceUpdate: func(ctx context.Context, c client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
						if reports++; reports > 1 && reports-2 < len(tt.answers) {
							return tt.answers[reports-2]
						}
						return c.SubResource(sub).Update(ctx, obj, opts...)
					},
					SubResourceApply: func(ctx context.Context, c client.Client, _ string, obj runtime.ApplyConfiguration, _ ...client.SubResourceApplyOption) error {
						reported++
						if e := obj.(*runtimeac.MachineInstanceApplyConfiguration).Status.Execution; e == nil || e.HostRef == nil {
							t.Errorf("the report names no host: %+v", e)
						}
						cc := &computev1alpha1.ComputeCell{}
						if err := c.Get(ctx, client.ObjectKey{Name: "cell-a"}, cc); err != nil {
							t.Fatal(err)
						}
						if h := cc.Status.Hosts; len(h) != 1 || h[0].Lost != tt.lost {
							t.Errorf("central lists %+v as it hears of the machine there, want lost: %t", h, tt.lost)
						}
						return nil
					},
				}).Build()

			health := &HealthReporter{Central: central, Reader: central, Cell: cellWith(tt.reported), CellName: "cell-a", started: time.Now(),
				Config: func(context.Context) (runtimev1alpha1.CellConfigurationSpec, error) {
					return runtimev1alpha1.CellConfigurationSpec{}, nil
				},
				Cadence: Cadence{Interval: time.Hour, MinSpacing: time.Hour}}
			if err := health.pass(ctx); err != nil {
				t.Fatal(err)
			}
			health.CellReader, health.Cell = cellWith(tt.now), cellWith(tt.now)
			if tt.cached != nil {
				health.Cell = cellWith(tt.cached)
			}
			r := &Reconciler{Central: Indexed(central), CentralReader: central, Pool: Indexed(cellWith(tt.now)), ListHost: health.ListHost}

			err := r.setStatus(ctx, inst, copied)
			if refused := err != nil; refused != tt.refused || reported > 0 == refused {
				t.Errorf("setStatus = %v, and it reported the machine %d times; want it refused: %t", err, reported, tt.refused)
			}
			if reports-1 != tt.reports {
				t.Errorf("%d reports for it, want %d", reports-1, tt.reports)
			}
		})
	}
}

// A report whose answer was lost may be what central has: the next machine has it written anew.
func TestAReportWithoutAnswerIsWrittenAgain(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	utilruntime.Must(runtimev1alpha1.AddToScheme(scheme))
	utilruntime.Must(computev1alpha1.AddToScheme(scheme))
	utilruntime.Must(coordinationv1.AddToScheme(scheme))
	h := &runtimev1alpha1.Host{ObjectMeta: metav1.ObjectMeta{Name: "host-1", UID: "host-uid"}}
	cell := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(h).WithStatusSubresource(h).Build()
	lose := false
	central := crfake.NewClientBuilder().WithScheme(scheme).WithObjects(&computev1alpha1.ComputeCell{ObjectMeta: metav1.ObjectMeta{Name: "cell-a"}}).
		WithStatusSubresource(&computev1alpha1.ComputeCell{}).
		WithInterceptorFuncs(interceptor.Funcs{
			SubResourceUpdate: func(ctx context.Context, c client.Client, sub string, obj client.Object, opts ...client.SubResourceUpdateOption) error {
				if err := c.SubResource(sub).Update(ctx, obj, opts...); err != nil || !lose {
					return err
				}
				return errors.New("no answer")
			},
		}).Build()
	r := &HealthReporter{Central: central, Reader: central, Cell: cell, CellReader: cell, CellName: "cell-a", started: time.Now(),
		Config: func(context.Context) (runtimev1alpha1.CellConfigurationSpec, error) {
			return runtimev1alpha1.CellConfigurationSpec{}, nil
		},
		Cadence: Cadence{Interval: time.Hour, MinSpacing: time.Nanosecond}}
	setLost := func(lost metav1.ConditionStatus) {
		t.Helper()
		meta.SetStatusCondition(&h.Status.Conditions, metav1.Condition{Type: runtimev1alpha1.ConditionLost, Status: lost, Reason: "Test"})
		if err := cell.Status().Update(ctx, h); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.pass(ctx); err != nil {
		t.Fatal(err)
	}
	lose = true
	setLost(metav1.ConditionTrue)
	if err := r.pass(ctx); err == nil {
		t.Fatal("the answer was not lost")
	}
	lose = false
	setLost(metav1.ConditionFalse)
	if err := r.ListHost(ctx, h.Name); err != nil {
		t.Fatal(err)
	}
	cc := &computev1alpha1.ComputeCell{}
	if err := central.Get(ctx, client.ObjectKey{Name: "cell-a"}, cc); err != nil {
		t.Fatal(err)
	}
	if len(cc.Status.Hosts) != 1 || cc.Status.Hosts[0].Lost {
		t.Fatalf("central lists %+v, want the host alive", cc.Status.Hosts)
	}
}
