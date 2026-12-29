// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellagent_test

import (
	"context"
	"errors"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/cellagent"
)

func TestMatchingGrantCopiesNeedNoLiveCentralRead(t *testing.T) {
	f := newGrantFixture(t, 1)
	f.agent.CentralReader = interceptor.NewClient(fakeCell(), interceptor.Funcs{
		Get: func(_ context.Context, _ client.WithWatch, key client.ObjectKey, _ client.Object, _ ...client.GetOption) error {
			t.Fatalf("unexpected live read of %s", key)
			return nil
		},
	})
	f.deliver(0, 0)
}

// The cache still shows the grant of web. A copy with the same name can
// already be in the cell for another assignment, just about to start.
func TestGrantReplacementChecksTheLiveOriginal(t *testing.T) {
	for _, kind := range []string{"network", "volume"} {
		t.Run(kind, func(t *testing.T) {
			ref := &runtimev1alpha1.CellObjectReference{Name: "cell-a", UID: "u-cell"}
			web := assignmentCopy(func(a *runtimev1alpha1.MachineInstance) {
				a.UID, a.Labels, a.Spec.CellRef, a.Status.Execution = "c-asg", nil, ref, nil
			})
			var cached, copyOriginal client.Object
			if kind == "network" {
				web.Spec.Volumes = nil
				g := baseEth0()
				g.Spec.CellRef, g.Status.Phase = ref, runtimev1alpha1.GrantPhaseReady
				h := g.DeepCopy()
				h.Spec.InstanceName, h.Spec.InstanceUID = "other.e5", "other-central"
				cached, copyOriginal = g, h
			} else {
				web.Spec.Interfaces = nil
				g := baseDisk()
				g.Spec.CellRef, g.Status.Phase = ref, runtimev1alpha1.GrantPhaseReady
				h := g.DeepCopy()
				h.Spec.InstanceName, h.Spec.InstanceUID = "other.e5", "other-central"
				cached, copyOriginal = g, h
			}
			delete(cached.GetLabels(), runtimev1alpha1.LabelCentralUID)
			delete(copyOriginal.GetLabels(), runtimev1alpha1.LabelCentralUID)
			cached.SetUID("cached-grant")
			copyOriginal.SetUID("other-grant")
			deleting := copyOriginal.DeepCopyObject().(client.Object)
			now := metav1.Now()
			deleting.SetDeletionTimestamp(&now)
			deleting.SetFinalizers([]string{runtimev1alpha1.FinalizerCellAgent})

			unavailable := errors.New("cannot read central")
			for _, tt := range []struct {
				name       string
				live       client.Reader
				wantDelete bool
				wantErr    error
			}{
				{"the copy is newer", fakeCell(copyOriginal), false, nil},
				{"the copy is older", fakeCell(cached), true, nil},
				{"the original is gone", fakeCell(), true, nil},
				{"the original is deleting", fakeCell(deleting), true, nil},
				{"central is unavailable", interceptor.NewClient(fakeCell(), interceptor.Funcs{
					Get: func(context.Context, client.WithWatch, client.ObjectKey, client.Object, ...client.GetOption) error {
						return unavailable
					},
				}), false, unavailable},
			} {
				t.Run(tt.name, func(t *testing.T) {
					ctx := t.Context()
					pending := assignmentCopy(func(a *runtimev1alpha1.MachineInstance) { a.Status = runtimev1alpha1.MachineInstanceStatus{} })
					other := pending.DeepCopy()
					other.Name, other.UID = "other.e5", "other-local"
					other.Labels[runtimev1alpha1.LabelCentralUID] = "other-central"
					copied := copyOriginal.DeepCopyObject().(client.Object)
					copied.SetUID("cell-grant")
					copied.GetLabels()[runtimev1alpha1.LabelCentralUID] = string(copyOriginal.GetUID())
					copied.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: runtimev1alpha1.SchemeGroupVersion.String(),
						Kind: "MachineInstance", Name: other.Name, UID: other.UID, Controller: ptr.To(true)}})
					copied.SetFinalizers([]string{"test.ectobase.dev/held"})

					central, cell := fakeCell(web, cached), fakeCell(pending, other, copied)
					r := &cellagent.Reconciler{Central: cellagent.Indexed(central), CentralReader: tt.live,
						Pool: cellagent.Indexed(cell), PoolReader: cell, CellName: ref.Name}
					key := client.ObjectKeyFromObject(copied)
					if err := cell.Get(ctx, key, copied); err != nil {
						t.Fatal(err)
					}
					rv := copied.GetResourceVersion()
					_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(web)})
					if !errors.Is(err, tt.wantErr) {
						t.Fatalf("reconcile: %v, want %v", err, tt.wantErr)
					}
					if err := cell.Get(ctx, key, copied); err != nil {
						t.Fatal(err)
					}
					if got := !copied.GetDeletionTimestamp().IsZero(); got != tt.wantDelete {
						t.Errorf("deleting the copy: %t, want %t", got, tt.wantDelete)
					}
					if !tt.wantDelete && copied.GetResourceVersion() != rv {
						t.Errorf("changed a copy whose release is unconfirmed: version %s -> %s", rv, copied.GetResourceVersion())
					}
					if err := cell.Get(ctx, client.ObjectKeyFromObject(web), pending); err != nil || pending.Status.Delegation != nil {
						t.Fatalf("want web to keep waiting, got %+v, %v", pending.Status.Delegation, err)
					}
				})
			}
		})
	}
}
