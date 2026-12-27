// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package envtest_test

import (
	"context"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	networkingv1alpha1 "github.com/ectobase/ectobase/api/networking/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	"github.com/ectobase/ectobase/eri/capability"
	"github.com/ectobase/ectobase/internal/teststorage"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// Every network provider has to be able to cut off a lost host: central's plugin evpn stops
// declaring subject-fencing.
var _ = Describe("host fencing", func() {
	ctx := context.Background()
	var ns *corev1.Namespace

	// ready waits until the NetworkPlugin is Ready, or refused with a reason.
	ready := func(want metav1.ConditionStatus, says string) {
		GinkgoHelper()
		Eventually(func(g Gomega) {
			p := &networkingv1alpha1.NetworkPlugin{}
			g.Expect(central.Get(ctx, client.ObjectKey{Name: network.Plugin}, p)).To(Succeed())
			g.Expect(meta.FindStatusCondition(p.Status.Conditions, networkingv1alpha1.ConditionNetworkPluginReady)).To(HaveValue(SatisfyAll(
				HaveField("Status", want), HaveField("Message", ContainSubstring(says)))))
		}).Should(Succeed())
	}
	subjectFencing := func(declared bool) {
		GinkgoHelper()
		if declared {
			network.Backend.SetCapability(capability.SubjectFencing, "true")
			ready(metav1.ConditionTrue, "")
			return
		}
		network.Backend.SetCapability(capability.SubjectFencing, "")
		ready(metav1.ConditionFalse, "cannot cut off a lost host")
	}

	BeforeEach(func() {
		ns = &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "host-fencing-"}}
		Expect(central.Create(ctx, ns)).To(Succeed())
		DeferCleanup(func() { subjectFencing(true) })
	})

	It("starts no Machine on a network that cannot cut off a lost host, and starts it once the network can", func() {
		subjectFencing(false)
		vol := teststorage.NewVolume(ctx, central, ns.Name, "data")
		m := machineWith(ns.Name, "refused", "small", vol, goldenOnly)
		releaseAtEnd(m, vol, goldenHosts)
		waits := func(g Gomega) {
			got := &computev1alpha1.Machine{}
			g.Expect(central.Get(ctx, client.ObjectKeyFromObject(m), got)).To(Succeed())
			g.Expect(got.Status.State).NotTo(Equal(computev1alpha1.MachineStateRunning))
			g.Expect(got.Status.Host).To(BeEmpty())
			g.Expect(meta.FindStatusCondition(got.Status.Conditions, computev1alpha1.ConditionDelegationReady)).To(HaveValue(SatisfyAll(
				HaveField("Status", metav1.ConditionFalse), HaveField("Reason", computev1alpha1.ReasonProviderUnavailable),
				HaveField("Message", And(ContainSubstring(network.Plugin), ContainSubstring("cannot cut off a lost host"))))))
		}
		Eventually(waits).Should(Succeed())
		Consistently(waits).WithTimeout(5 * time.Second).Should(Succeed())

		subjectFencing(true)
		waitRunning(m, 1)
	})

	It("starts a Machine nowhere else after the loss of its host while the network cannot cut that off, and does once it can", func() {
		vol := teststorage.NewVolume(ctx, central, ns.Name, "data")
		m := waitRunning(machineWith(ns.Name, "lost", "small", vol, goldenOnly), 1)
		releaseAtEnd(m, vol, goldenHosts)
		violation := atMostOneHolder(vol, goldenHosts)
		subjectFencing(false)
		lostHost := hostNamed(hosts, m.Status.Host)
		back := away(lostHost)

		waits := func(g Gomega) {
			f := &runtimev1alpha1.Fence{}
			g.Expect(fenceAt(golden, runKey(m, 1), f)).To(Succeed())
			g.Expect(runtimev1alpha1.Enforced(f, network.Plugin)).To(BeFalse())
			g.Expect(machineOn(g, otherHost(lostHost), m)).To(BeFalse())
		}
		Eventually(waits).WithTimeout(recoveryTimeout).Should(Succeed())
		Consistently(waits).WithTimeout(10 * time.Second).Should(Succeed())

		By("the network declaring it again")
		subjectFencing(true)
		m = waitRunning(m, 2)
		Expect(m.Status.Host).NotTo(Equal(lostHost.name))
		expectFenced(golden, runKey(m, 1), runtimev1alpha1.FenceReasonHostLost, lostHost.storageAddresses, network.Plugin, runtimev1alpha1.VolumePoolEnforcer(storage.Pool))

		back()
		Eventually(func(g Gomega) { g.Expect(machineOn(g, lostHost, m)).To(BeFalse()) }).WithTimeout(30 * time.Second).Should(Succeed())
		Expect(violation()).NotTo(HaveOccurred())
	})
})
