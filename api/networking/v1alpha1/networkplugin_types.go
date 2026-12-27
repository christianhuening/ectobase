// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// ConditionNetworkPluginReady reports whether the network provider can reach its backend
// and passed its check.
const ConditionNetworkPluginReady = "Ready"

const (
	// ReasonReady: the backend answers and passed its check.
	ReasonReady = "Ready"
	// ReasonEndpointsUnavailable: the backend does not answer, or failed its check.
	ReasonEndpointsUnavailable = "EndpointsUnavailable"
)

// NetworkPluginSpec says who the provider is. How the provider works is configured in its
// own API.
type NetworkPluginSpec struct {
	// IdentityRef is the ServiceAccount of the network provider, in the namespace
	// ectobase-providers. All of its replicas share it. Central accepts the provider's
	// reports and its word on a Fence only from this identity. If it is changed, the
	// identity before is refused from then on.
	IdentityRef ProviderIdentityReference `json:"identityRef"`
}

// ProviderIdentityReference names a ServiceAccount in the namespace ectobase-providers. A
// ServiceAccount that is created again under the same name is another one.
type ProviderIdentityReference struct {
	// Name of the ServiceAccount.
	Name string `json:"name"`
	// UID of the ServiceAccount.
	UID types.UID `json:"uid"`
}

// NetworkPluginStatus is written by the provider.
type NetworkPluginStatus struct {
	// Conditions has Ready: whether the provider can reach its backend.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// +genclient
// +genclient:nonNamespaced
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// NetworkPlugin registers a network provider with central. Its name is the name of the
// plugin, as the hosts report it and as a NetworkAttachmentClass names it. A plugin that
// is registered again under the same name is another one: existing grants belong to the
// earlier one.
type NetworkPlugin struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec NetworkPluginSpec `json:"spec"`
	// +optional
	Status NetworkPluginStatus `json:"status,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// NetworkPluginList is a list of NetworkPlugin objects.
type NetworkPluginList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []NetworkPlugin `json:"items"`
}
