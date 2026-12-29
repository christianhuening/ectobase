// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package main_test

import (
	"context"
	"strings"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	networkingv1alpha1 "github.com/ectobase/ectobase/api/networking/v1alpha1"
	computeac "github.com/ectobase/ectobase/client-go/applyconfigurations/compute/v1alpha1"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Machine", func() {
	ctx := context.Background()

	var ns *corev1.Namespace
	BeforeEach(func() {
		ns = &corev1.Namespace{}
		ns.GenerateName = "testns-"
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		DeferCleanup(func() { Expect(k8sClient.Delete(ctx, ns)).To(Succeed()) })
	})

	It("creates, reads, updates status, and deletes a Machine", func() {
		By("creating a Machine with Power=On")
		m := &computev1alpha1.Machine{}
		m.Namespace = ns.Name
		m.GenerateName = "test-"
		m.Spec.Power = computev1alpha1.PowerOn
		m.Spec.MachineClassRef = computev1alpha1.LocalObjectReference{Name: "small"}
		m.Spec.Volumes = []computev1alpha1.MachineVolume{{Name: "root", VolumeRef: computev1alpha1.LocalObjectReference{Name: "root"}}}
		Expect(k8sClient.Create(ctx, m)).To(Succeed())

		By("reading it back with the spec intact")
		got := &computev1alpha1.Machine{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(m), got)).To(Succeed())
		Expect(got.Spec.Power).To(Equal(computev1alpha1.PowerOn))

		By("updating status via the /status subresource")
		got.Status.State = computev1alpha1.MachineStateRunning
		Expect(k8sClient.Status().Update(ctx, got)).To(Succeed())

		By("confirming status persisted and spec is unchanged")
		after := &computev1alpha1.Machine{}
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(m), after)).To(Succeed())
		Expect(after.Status.State).To(Equal(computev1alpha1.MachineStateRunning))
		Expect(after.Spec.Power).To(Equal(computev1alpha1.PowerOn))

		By("deleting it")
		Expect(k8sClient.Delete(ctx, after)).To(Succeed())
		err := k8sClient.Get(ctx, client.ObjectKeyFromObject(m), &computev1alpha1.Machine{})
		Expect(err).To(HaveOccurred())
	})

	It("advances the Machine generation only when the spec changes", func() {
		m := &computev1alpha1.Machine{ObjectMeta: metav1.ObjectMeta{Namespace: ns.Name, Name: "worker"}, Spec: computev1alpha1.MachineSpec{
			MachineClassRef: computev1alpha1.LocalObjectReference{Name: "small"},
			Volumes:         []computev1alpha1.MachineVolume{{Name: "root", VolumeRef: computev1alpha1.LocalObjectReference{Name: "root"}}},
		}}
		Expect(k8sClient.Create(ctx, m)).To(Succeed())
		Expect(m.Generation).To(Equal(int64(1)))

		m.Labels = map[string]string{"pool": "blue"}
		Expect(k8sClient.Update(ctx, m)).To(Succeed())
		Expect(m.Generation).To(Equal(int64(1)), "a label is not the spec")

		m.Spec.EvictionStrategy = computev1alpha1.EvictionStrategyExternal
		Expect(k8sClient.Update(ctx, m)).To(Succeed())
		Expect(m.Generation).To(Equal(int64(2)))

		m.Status.Conditions = []metav1.Condition{{
			Type: computev1alpha1.ConditionEvictionRequested, Status: metav1.ConditionTrue, Reason: computev1alpha1.ReasonHostDrain,
			LastTransitionTime: metav1.Now(), ObservedGeneration: m.Generation,
		}}
		Expect(k8sClient.Status().Update(ctx, m)).To(Succeed())
		Expect(m.Generation).To(Equal(int64(2)), "a status write leaves the generation alone")

		By("withdrawing and restoring External before the controller updates the condition")
		patch := client.MergeFrom(m.DeepCopy())
		m.Spec.EvictionStrategy = ""
		Expect(k8sClient.Patch(ctx, m, patch)).To(Succeed())
		Expect(m.Generation).To(Equal(int64(3)))
		Expect(m.Spec.EvictionStrategy).To(BeEmpty())
		Expect(m.Status.Conditions).To(HaveLen(1))
		Expect(m.Status.Conditions[0].ObservedGeneration).To(Equal(int64(2)))

		for range 2 {
			external := computeac.Machine(m.Name, m.Namespace).WithSpec(computeac.MachineSpec().WithEvictionStrategy(computev1alpha1.EvictionStrategyExternal))
			Expect(k8sClient.Apply(ctx, external, client.FieldOwner("worker"), client.ForceOwnership)).To(Succeed())
			got := &computev1alpha1.Machine{}
			Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(m), got)).To(Succeed())
			Expect(got.Spec.EvictionStrategy).To(Equal(computev1alpha1.EvictionStrategyExternal))
			Expect(got.Generation).To(Equal(int64(4)), "applying the same spec twice advances the generation once")
			Expect(got.Status.Conditions).To(HaveLen(1))
			Expect(got.Status.Conditions[0].ObservedGeneration).To(Equal(int64(2)), "the earlier request still names its own spec")
		}
	})

	It("rejects an invalid Machine", func() {
		m := &computev1alpha1.Machine{}
		m.Namespace = ns.Name
		m.GenerateName = "invalid-"
		m.Spec.Interfaces = []computev1alpha1.MachineInterface{
			{Name: "eth0", Attachment: computev1alpha1.NetworkAttachmentSource{ClassName: "evpn"}},
			{Name: "eth0", Attachment: computev1alpha1.NetworkAttachmentSource{ClassName: "evpn"}},
		}
		err := k8sClient.Create(ctx, m)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected Invalid, got %v", err)
	})

	It("rejects a Machine naming one Volume twice, on create and on update", func() {
		m := &computev1alpha1.Machine{}
		m.Namespace = ns.Name
		m.GenerateName = "twice-"
		m.Spec.MachineClassRef = computev1alpha1.LocalObjectReference{Name: "small"}
		m.Spec.Volumes = []computev1alpha1.MachineVolume{
			{Name: "root", VolumeRef: computev1alpha1.LocalObjectReference{Name: "data"}},
			{Name: "again", VolumeRef: computev1alpha1.LocalObjectReference{Name: "data"}},
		}
		err := k8sClient.Create(ctx, m)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected Invalid, got %v", err)

		m.Spec.Volumes = m.Spec.Volumes[:1]
		Expect(k8sClient.Create(ctx, m)).To(Succeed())
		m.Spec.Volumes = append(m.Spec.Volumes, computev1alpha1.MachineVolume{
			Name: "again", VolumeRef: computev1alpha1.LocalObjectReference{Name: "data"},
		})
		err = k8sClient.Update(ctx, m)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected Invalid, got %v", err)
	})

	It("keeps a Machine's boot volume, the first entry, and lets later volumes come and go", func() {
		boot := computev1alpha1.MachineVolume{Name: "root", VolumeRef: computev1alpha1.LocalObjectReference{Name: "root"}}
		data := computev1alpha1.MachineVolume{Name: "data", VolumeRef: computev1alpha1.LocalObjectReference{Name: "data"}}
		m := &computev1alpha1.Machine{}
		m.Namespace = ns.Name
		m.GenerateName = "boot-"
		m.Spec.MachineClassRef = computev1alpha1.LocalObjectReference{Name: "small"}
		m.Spec.Volumes = []computev1alpha1.MachineVolume{boot, data}
		Expect(k8sClient.Create(ctx, m)).To(Succeed())

		rejected := map[string][]computev1alpha1.MachineVolume{
			"removed":   {data},
			"reordered": {data, boot},
			"renamed":   {{Name: "boot", VolumeRef: boot.VolumeRef}, data},
			"replaced":  {{Name: "root", VolumeRef: computev1alpha1.LocalObjectReference{Name: "other"}}, data},
			"all gone":  nil,
		}
		for what, volumes := range rejected {
			update := m.DeepCopy()
			update.Spec.Volumes = volumes
			err := k8sClient.Update(ctx, update)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "boot volume %s: expected Invalid, got %v", what, err)
		}

		By("removing a later volume")
		m.Spec.Volumes = []computev1alpha1.MachineVolume{boot}
		Expect(k8sClient.Update(ctx, m)).To(Succeed())

		By("removing the only volume, which is the boot volume")
		update := m.DeepCopy()
		update.Spec.Volumes = nil
		err := k8sClient.Update(ctx, update)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected Invalid, got %v", err)

		By("adding a later volume")
		m.Spec.Volumes = append(m.Spec.Volumes, data)
		Expect(k8sClient.Update(ctx, m)).To(Succeed())
	})

	It("rejects a Machine whose name is not a DNS label", func() {
		m := &computev1alpha1.Machine{}
		m.Namespace = ns.Name
		m.Name = strings.Repeat("a", 70)
		err := k8sClient.Create(ctx, m)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected Invalid, got %v", err)
	})

	It("serves cluster-scoped MachineClasses and validates them", func() {
		class := &computev1alpha1.MachineClass{
			ObjectMeta: metav1.ObjectMeta{GenerateName: "class-"},
			Spec: computev1alpha1.MachineClassSpec{Resources: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("1"),
				corev1.ResourceMemory: resource.MustParse("1Gi"),
			}},
		}
		Expect(k8sClient.Create(ctx, class)).To(Succeed())
		DeferCleanup(k8sClient.Delete, ctx, class)

		invalid := &computev1alpha1.MachineClass{
			ObjectMeta: metav1.ObjectMeta{GenerateName: "class-"},
			Spec: computev1alpha1.MachineClassSpec{Resources: corev1.ResourceList{
				corev1.ResourceMemory: resource.MustParse("1Gi"),
			}},
		}
		err := k8sClient.Create(ctx, invalid)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "expected Invalid, got %v", err)
	})

	It("lets a cell report its capacity through the status subresource", func() {
		pool := &computev1alpha1.ComputeCell{ObjectMeta: metav1.ObjectMeta{GenerateName: "cell-"}}
		Expect(k8sClient.Create(ctx, pool)).To(Succeed())
		DeferCleanup(k8sClient.Delete, ctx, pool)

		status := computeac.ComputeCell(pool.Name).WithStatus(computeac.ComputeCellStatus().WithClasses(
			computeac.CellClassStatus().WithName("small").WithAllocatable(3).WithAllocated(1)))
		Expect(k8sClient.Status().Apply(ctx, status, client.FieldOwner("test-cell-agent"))).To(Succeed())

		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(pool), pool)).To(Succeed())
		Expect(pool.Status.Classes).To(ConsistOf(computev1alpha1.CellClassStatus{Name: "small", Allocatable: 3, Allocated: 1}))
	})

	It("rejects an interface that names no NetworkAttachmentClass, on create and when it is added, and keeps an interface's class", func() {
		class := &networkingv1alpha1.NetworkAttachmentClass{ObjectMeta: metav1.ObjectMeta{Name: "admitted"}, Spec: networkingv1alpha1.NetworkAttachmentClassSpec{Plugin: "evpn"}}
		Expect(k8sClient.Create(ctx, class)).To(Succeed())
		DeferCleanup(func() { Expect(client.IgnoreNotFound(k8sClient.Delete(ctx, class))).To(Succeed()) })

		m := &computev1alpha1.Machine{ObjectMeta: metav1.ObjectMeta{Namespace: ns.Name, Name: "nets"}, Spec: computev1alpha1.MachineSpec{
			MachineClassRef: computev1alpha1.LocalObjectReference{Name: "small"},
			Volumes:         []computev1alpha1.MachineVolume{{Name: "root", VolumeRef: computev1alpha1.LocalObjectReference{Name: "root"}}},
			Interfaces:      []computev1alpha1.MachineInterface{{Name: "eth0", Attachment: computev1alpha1.NetworkAttachmentSource{ClassName: "unheard-of"}}},
		}}
		err := k8sClient.Create(ctx, m)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%v", err)
		Expect(err.Error()).To(ContainSubstring(`"unheard-of"`))

		m.Spec.Interfaces[0].Attachment.ClassName = "admitted"
		Expect(k8sClient.Create(ctx, m)).To(Succeed())

		m.Spec.Interfaces = append(m.Spec.Interfaces, computev1alpha1.MachineInterface{Name: "eth1", Attachment: computev1alpha1.NetworkAttachmentSource{ClassName: "unheard-of"}})
		Expect(apierrors.IsInvalid(k8sClient.Update(ctx, m))).To(BeTrue(), "an added interface's class must exist")

		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(m), m)).To(Succeed())
		m.Spec.Interfaces[0].Attachment.ClassName = "other"
		err = k8sClient.Update(ctx, m)
		Expect(apierrors.IsInvalid(err)).To(BeTrue(), "%v", err)
		Expect(err.Error()).To(ContainSubstring("immutable"))

		Expect(k8sClient.Delete(ctx, class)).To(Succeed())
		Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(m), m)).To(Succeed())
		m.Labels = map[string]string{"touched": "yes"}
		Expect(k8sClient.Update(ctx, m)).To(Succeed(), "a Machine whose class was deleted keeps being updatable")
	})

	It("tells the user of a field that an interface does not have, and never drops it without a word", func() {
		machine := func(name string) *unstructured.Unstructured {
			return &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": computev1alpha1.SchemeGroupVersion.String(), "kind": "Machine",
				"metadata": map[string]any{"namespace": ns.Name, "name": name},
				"spec": map[string]any{
					"machineClassRef": map[string]any{"name": "small"},
					"volumes":         []any{map[string]any{"name": "root", "volumeRef": map[string]any{"name": "root"}}},
					"interfaces": []any{map[string]any{"name": "eth0", "attachment": map[string]any{
						"className": "evpn", "parameters": map[string]any{"mtu": int64(9000)}}}},
				},
			}}
		}
		const field = "spec.interfaces[0].attachment.parameters"
		cfg := rest.CopyConfig(admin)
		warned := &warnings{}
		cfg.WarningHandlerWithContext = warned
		c, err := client.New(cfg, client.Options{})
		Expect(err).NotTo(HaveOccurred())

		By("kubectl asks for a strict check: it is refused, as by create or by apply")
		err = c.Create(ctx, machine("strict"), client.FieldValidation(metav1.FieldValidationStrict))
		Expect(apierrors.IsBadRequest(err)).To(BeTrue(), "%v", err)
		Expect(err).To(MatchError(ContainSubstring(`unknown field "` + field + `"`)))
		err = c.Apply(ctx, client.ApplyConfigurationFromUnstructured(machine("applied")), client.FieldOwner("test"))
		Expect(err).To(MatchError(ContainSubstring("attachment.parameters: field not declared in schema")))

		By("a client that does not ask gets the Machine without it, and a warning")
		Expect(warned.said).To(BeEmpty())
		m := machine("default")
		Expect(c.Create(ctx, m)).To(Succeed())
		Expect(warned.said).To(ConsistOf(`unknown field "` + field + `"`))
		interfaces, _, err := unstructured.NestedSlice(m.Object, "spec", "interfaces")
		Expect(err).NotTo(HaveOccurred())
		Expect(interfaces).To(ConsistOf(map[string]any{"name": "eth0", "attachment": map[string]any{"className": "evpn"}}))
	})
})

// warnings are those of the API server.
type warnings struct{ said []string }

func (w *warnings) HandleWarningHeaderWithContext(_ context.Context, _ int, _, text string) {
	w.said = append(w.said, text)
}
