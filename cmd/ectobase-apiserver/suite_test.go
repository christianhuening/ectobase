// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package main_test

import (
	"context"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	networkingv1alpha1 "github.com/ectobase/ectobase/api/networking/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
	"github.com/ectobase/ectobase/internal/testenv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const (
	pollingInterval   = 50 * time.Millisecond
	eventuallyTimeout = 3 * time.Second
)

var (
	k8sClient client.Client
	// admin is k8sClient's config.
	admin *rest.Config
	// provider acts as testenv.TestProvider, the provider identity VolumePools
	// vpool-a and ceph-a and NetworkPlugin evpn register.
	provider client.Client
	// providerRef registers testenv.TestProvider on a VolumePool.
	providerRef *storagev1alpha1.ProviderIdentityReference
)

func TestAPIServer(t *testing.T) {
	SetDefaultEventuallyPollingInterval(pollingInterval)
	SetDefaultEventuallyTimeout(eventuallyTimeout)
	RegisterFailHandler(Fail)
	RunSpecs(t, "ectobase compute apiserver suite")
}

var _ = BeforeSuite(func() {
	logf.SetLogger(zap.New(zap.WriteTo(GinkgoWriter), zap.UseDevMode(true)))

	By("bootstrapping test environment")
	Expect(computev1alpha1.AddToScheme(scheme.Scheme)).To(Succeed())
	Expect(runtimev1alpha1.AddToScheme(scheme.Scheme)).To(Succeed())
	Expect(storagev1alpha1.AddToScheme(scheme.Scheme)).To(Succeed())
	Expect(networkingv1alpha1.AddToScheme(scheme.Scheme)).To(Succeed())

	k8sClient, admin = testenv.Start(scheme.Scheme)

	// The provider identity the specs write provider facts as (design §4.26).
	providerCfg := testenv.RegisterVolumePool(context.Background(), k8sClient, admin, "vpool-a", testenv.TestProvider)
	testenv.RegisterVolumePool(context.Background(), k8sClient, admin, "ceph-a", testenv.TestProvider)
	testenv.RegisterNetworkPlugin(context.Background(), k8sClient, admin, "evpn", testenv.TestProvider)
	provider = testenv.ProviderClient(providerCfg, scheme.Scheme)
	_, providerUID := testenv.ProviderIdentity(context.Background(), admin, testenv.TestProvider)
	providerRef = &storagev1alpha1.ProviderIdentityReference{Name: testenv.TestProvider, UID: providerUID}

	// The class the Machine specs name: admission rejects an interface whose
	// class does not exist.
	Expect(k8sClient.Create(context.Background(), &networkingv1alpha1.NetworkAttachmentClass{
		ObjectMeta: metav1.ObjectMeta{Name: "evpn"}, Spec: networkingv1alpha1.NetworkAttachmentClassSpec{Plugin: "evpn", LiveMigration: true},
	})).To(Succeed())
})
