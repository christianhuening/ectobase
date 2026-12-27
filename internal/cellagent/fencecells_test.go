// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package cellagent_test

import (
	"context"

	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	crfake "sigs.k8s.io/controller-runtime/pkg/client/fake"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/internal/cellagent"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("a Fence of two cells", func() {
	It("gets the word of each, and neither takes the other's away", func(ctx SpecContext) {
		m := runtimev1alpha1.MachineReference{Name: "web", UID: "m-two-cells"}
		f := &runtimev1alpha1.Fence{ObjectMeta: metav1.ObjectMeta{Namespace: "default", Name: runtimev1alpha1.FenceName(m, 1), Labels: map[string]string{}},
			Spec: runtimev1alpha1.FenceSpec{MachineRef: m, Epoch: 1, Reason: runtimev1alpha1.FenceReasonManual}}
		cells := []string{servedCell, otherCell}
		for _, name := range cells {
			cc := &computev1alpha1.ComputeCell{}
			Expect(central.Get(ctx, client.ObjectKey{Name: name}, cc)).To(Succeed())
			f.Labels[runtimev1alpha1.FenceCellLabel(name)] = string(cc.UID)
		}
		Expect(central.Create(ctx, f)).To(Succeed())
		meta.SetStatusCondition(&f.Status.Conditions, metav1.Condition{Type: runtimev1alpha1.ConditionComplete, Status: metav1.ConditionTrue, Reason: runtimev1alpha1.ReasonEnforced})
		Expect(central.Status().Update(ctx, f)).To(Succeed())

		for _, name := range cells {
			asCell, err := client.New(registeredPrincipal(ctx, name), client.Options{Scheme: scheme})
			Expect(err).NotTo(HaveOccurred())
			empty := crfake.NewClientBuilder().WithScheme(scheme).Build()
			r := &cellagent.FenceReporter{Central: cellagent.Indexed(asCell), Pool: cellagent.Indexed(empty), PoolReader: empty, CellName: name,
				Config: func(context.Context) (runtimev1alpha1.CellConfigurationSpec, error) {
					return runtimev1alpha1.CellConfigurationSpec{}, nil
				}}
			_, err = r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(f)})
			Expect(err).NotTo(HaveOccurred(), "the word of %s", name)
		}
		Expect(central.Get(ctx, client.ObjectKeyFromObject(f), f)).To(Succeed())
		Expect(f.Status.Cells).To(HaveLen(2))
		for _, ref := range runtimev1alpha1.FenceCells(f) {
			Expect(runtimev1alpha1.CellLetGo(f, ref)).To(BeTrue(), ref.Name)
		}
	})
})
