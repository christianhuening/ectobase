// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package networking

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// ConditionNetworkPluginReady reports whether the network provider can reach its backend
// and passed its check.
const ConditionNetworkPluginReady = "Ready"

// NetworkPluginSpec says who the provider is. How the provider works is configured in its
// own API.
type NetworkPluginSpec struct {
	// IdentityRef is the ServiceAccount of the network provider, in the namespace
	// ectobase-providers. All of its replicas share it. Central accepts the provider's
	// reports and its word on a Fence only from this identity. If it is changed, the
	// identity before is refused from then on.
	IdentityRef ProviderIdentityReference
}

// ProviderIdentityReference names a ServiceAccount in the namespace ectobase-providers. A
// ServiceAccount that is created again under the same name is another one.
type ProviderIdentityReference struct {
	Name string
	UID  types.UID
}

// NetworkPluginStatus is written by the provider.
type NetworkPluginStatus struct {
	// Conditions has Ready: whether the provider can reach its backend.
	Conditions []metav1.Condition
}

// +genclient
// +genclient:nonNamespaced
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// NetworkPlugin registers a network provider with central. Its name is the name of the
// plugin, as the hosts report it and as a NetworkAttachmentClass names it. A plugin that
// is registered again under the same name is another one: existing grants belong to the
// earlier one.
type NetworkPlugin struct {
	metav1.TypeMeta
	metav1.ObjectMeta

	Spec   NetworkPluginSpec
	Status NetworkPluginStatus
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// NetworkPluginList is a list of NetworkPlugin objects.
type NetworkPluginList struct {
	metav1.TypeMeta
	metav1.ListMeta

	Items []NetworkPlugin
}
