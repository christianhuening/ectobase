// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

// Package testenv runs the ectobase apiserver for controller test suites:
// central aggregated under envtest (Start), and a cell standalone on an
// etcd of its own (StartCellClient, StartCell). Call its functions from a
// Ginkgo BeforeSuite.
package testenv

import (
	"context"

	"github.com/onsi/gomega"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	apiregistrationv1 "k8s.io/kube-aggregator/pkg/apis/apiregistration/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	ginkgo "github.com/ectobase/ectobase/internal/harness"

	computev1alpha1 "github.com/ectobase/ectobase/api/compute/v1alpha1"
	networkingv1alpha1 "github.com/ectobase/ectobase/api/networking/v1alpha1"
	runtimev1alpha1 "github.com/ectobase/ectobase/api/runtime/v1alpha1"
	storagev1alpha1 "github.com/ectobase/ectobase/api/storage/v1alpha1"
	computeac "github.com/ectobase/ectobase/client-go/applyconfigurations/compute/v1alpha1"
)

// Scheme returns a scheme with the client-go, apiregistration, compute,
// networking, runtime and storage types.
func Scheme() *runtime.Scheme {
	s := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(s))
	utilruntime.Must(apiregistrationv1.AddToScheme(s))
	utilruntime.Must(computev1alpha1.AddToScheme(s))
	utilruntime.Must(runtimev1alpha1.AddToScheme(s))
	utilruntime.Must(storagev1alpha1.AddToScheme(s))
	utilruntime.Must(networkingv1alpha1.AddToScheme(s))
	return s
}

// CreateNetworkClass creates the NetworkAttachmentClass name, served by
// plugin, live migration allowed: the class a suite's Machines name. It
// registers plugin (its NetworkPlugin, for an identity nobody has) unless
// it is already; a suite with a provider of it calls RegisterNetworkPlugin
// first.
// Suites name class "evpn" served by plugin "evpn", the provider their
// fake NetworkPlugins report and their networkprovider serves.
func CreateNetworkClass(ctx context.Context, c client.Client, name, plugin string) {
	gomega.Expect(client.IgnoreAlreadyExists(c.Create(ctx, &networkingv1alpha1.NetworkPlugin{
		ObjectMeta: metav1.ObjectMeta{Name: plugin},
		Spec:       networkingv1alpha1.NetworkPluginSpec{IdentityRef: networkingv1alpha1.ProviderIdentityReference{Name: "nobody", UID: "nobody"}},
	}))).To(gomega.Succeed())
	gomega.Expect(c.Create(ctx, &networkingv1alpha1.NetworkAttachmentClass{
		ObjectMeta: metav1.ObjectMeta{Name: name},
		Spec:       networkingv1alpha1.NetworkAttachmentClassSpec{Plugin: plugin, LiveMigration: true},
	})).To(gomega.Succeed())
}

// EvpnProfile is the network profile a suite's hand-made cells report:
// plugin evpn, the plugin of the class its Machines name, with device kind
// TAP.
func EvpnProfile() *computeac.CellNetworkProfileApplyConfiguration {
	return computeac.CellNetworkProfile().WithPlugins(computeac.CellNetworkPlugin().WithName("evpn").WithDeviceKinds("TAP"))
}

// RunManager starts mgr in the background and stops it when the suite ends.
func RunManager(mgr manager.Manager) {
	ctx, cancel := context.WithCancel(context.Background())
	ginkgo.DeferCleanup(cancel)
	go func() {
		defer ginkgo.GinkgoRecover()
		gomega.Expect(mgr.Start(ctx)).To(gomega.Succeed())
	}()
}
