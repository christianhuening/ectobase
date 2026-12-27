// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// DeviceKind is a kind of network device: TAP, VHOST_USER, VF, VDPA or MACVTAP.
type DeviceKind string

// NetworkPluginSelector is a condition that the network plugin of a host has to meet.
type NetworkPluginSelector struct {
	// CEL is an expression over the variable plugin that is true or false. plugin.name is
	// the name of the plugin. plugin.attributes is a map from the name of an attribute to
	// its value, in one of the fields string, int, bool and version. A version is a
	// semantic version.
	//
	// An expression that fails does not match. It fails if it reads an attribute that the
	// plugin does not have. If a plugin may lack one, ask for it first:
	//
	//	"k" in plugin.attributes && plugin.attributes["k"].string == "v"
	//
	// The expression is checked when the class is created or changed. One that would cost
	// too much to evaluate is refused.
	// +optional
	CEL *CELSelector `json:"cel,omitempty"`
}

// CELSelector is an expression in the Common Expression Language (CEL) that is true or
// false.
type CELSelector struct {
	// Expression is the text of it.
	Expression string `json:"expression"`
}

// NetworkAttachmentClassSpec says which network plugin serves the interfaces of the class,
// on which hosts, and how.
//
// A change affects only interfaces that are added to a Machine after it. An interface
// keeps what the class said when it got its first grant.
type NetworkAttachmentClassSpec struct {
	// Plugin is the name of the network plugin, as the hosts and the NetworkPlugin have
	// it: a DNS name of at most 63 characters. It never changes.
	Plugin string `json:"plugin"`
	// Selectors are conditions that the plugin on the host has to meet, all of them.
	// +optional
	// +listType=atomic
	Selectors []NetworkPluginSelector `json:"selectors,omitempty"`
	// LiveMigration allows a Machine to migrate live with an interface of the class. The
	// provider has to support it too.
	// +optional
	LiveMigration bool `json:"liveMigration,omitempty"`
	// DeviceKinds are the kinds of device that are allowed. Empty allows any that the
	// plugin and the host's machine runtime have in common.
	// +optional
	// +listType=set
	DeviceKinds []DeviceKind `json:"deviceKinds,omitempty"`
}

// +genclient
// +genclient:nonNamespaced
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// NetworkAttachmentClass is a kind of network interface that an operator offers. An
// interface of a Machine names it in attachment.className.
type NetworkAttachmentClass struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec NetworkAttachmentClassSpec `json:"spec,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// NetworkAttachmentClassList is a list of NetworkAttachmentClass objects.
type NetworkAttachmentClassList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []NetworkAttachmentClass `json:"items"`
}
