// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// VolumePoolSpec registers the pool's provider.
type VolumePoolSpec struct {
	// IdentityRef is the ServiceAccount of the pool's volume provider, in the namespace
	// ectobase-providers. Central accepts the provider's reports and its word on a Fence
	// only from this identity. As long as it is not set, nobody can serve the pool. If it
	// is changed, the identity before is refused from then on.
	// +optional
	IdentityRef *ProviderIdentityReference `json:"identityRef,omitempty"`
}

// ProviderIdentityReference names a ServiceAccount in the namespace ectobase-providers. A
// ServiceAccount that is created again under the same name is another one.
type ProviderIdentityReference struct {
	// Name of the ServiceAccount.
	Name string `json:"name"`
	// UID of the ServiceAccount.
	UID types.UID `json:"uid"`
}

// VolumePoolStatus is what the volume provider reports of the pool.
type VolumePoolStatus struct {
	// Classes are the VolumeClasses that the pool serves.
	// +optional
	// +listType=map
	// +listMapKey=name
	Classes []VolumePoolClassStatus `json:"classes,omitempty"`
	// Capacity of the pool in bytes.
	// +optional
	Capacity VolumePoolCapacity `json:"capacity,omitempty"`
	// ReachableFrom selects the cells whose hosts can reach the pool, by the labels of the
	// ComputeCells.
	// +optional
	ReachableFrom *metav1.LabelSelector `json:"reachableFrom,omitempty"`
	// Capabilities are what the backend can do beyond plain volumes: oci-disk (fill a
	// Volume from a disk image in an OCI registry) and writer-handoff (pass a volume to
	// another host while the VM runs).
	// +optional
	// +listType=set
	Capabilities []string `json:"capabilities,omitempty"`
	// Conditions has Ready: whether the pool can be used.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

// VolumePoolClassStatus is a VolumeClass that the pool serves.
type VolumePoolClassStatus struct {
	// Name of the VolumeClass.
	Name string `json:"name"`
}

// VolumePoolCapacity is the capacity of a pool in bytes.
type VolumePoolCapacity struct {
	// Total is the capacity that the provider is configured with.
	Total resource.Quantity `json:"total"`
	// Allocated is the sum of the sizes of the Volumes on the pool, without the failed
	// ones.
	Allocated resource.Quantity `json:"allocated"`
	// Available is total minus allocated, and never negative.
	Available resource.Quantity `json:"available"`
}

// +genclient
// +genclient:nonNamespaced
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// VolumePool is a storage backend, or a part of one, that Volumes are placed on. An
// operator creates it, and one volume provider serves it. Its labels say where it is.
type VolumePool struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   VolumePoolSpec   `json:"spec,omitempty"`
	Status VolumePoolStatus `json:"status,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// VolumePoolList is a list of VolumePool objects.
type VolumePoolList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []VolumePool `json:"items"`
}
