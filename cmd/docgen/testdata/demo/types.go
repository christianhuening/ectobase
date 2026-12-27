// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

// Package demo is what the tests of docgen render.
package demo

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ConditionReady says, on a Pool, whether somebody serves it (demo spec §3.4).
const ConditionReady = "Ready"

// Reasons of ConditionReady.
const (
	// ReasonServed (Ready True): a server took it, and set spec.size=1.
	ReasonServed   = "Served"
	ReasonUnserved = "Unserved"
)

// LabelOwner carries the owner of a Pool.
const LabelOwner = "demo.ectobase.dev/owner"

// Mode is how a Pool is shared.
type Mode string

const (
	// ModeShared lets everybody in: {{ this }} is no template, and a|b no table.
	ModeShared Mode = "Shared"
	ModeAlone  Mode = "Alone"
)

// PoolSpec is what a user asks for.
type PoolSpec struct {
	// Size is the number of <things>, set with UserName. It has a list:
	//
	//   - one per Slot
	//   - none if DisplayName is empty
	Size int32 `json:"size"`
	// DisplayName names it.
	// +optional
	DisplayName string `json:"displayName,omitempty"`
	// +kubebuilder:default=Shared
	// +optional
	Mode Mode `json:"mode,omitempty"`
	// +optional
	// +listType=map
	// +listMapKey=name
	Slots []Slot `json:"slots,omitempty"`
	// +optional
	Selector *metav1.LabelSelector `json:"selector,omitempty"`
	// +optional
	Resources corev1.ResourceList `json:"resources,omitempty"`
}

// Slot is one part of a Pool.
type Slot struct {
	Name string `json:"name"`
}

// +genclient
// +genclient:nonNamespaced

// Pool is a thing of the tests.
type Pool struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec PoolSpec `json:"spec,omitempty"`
}
