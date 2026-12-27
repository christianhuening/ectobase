// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package storage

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
	IdentityRef *ProviderIdentityReference
}

// ProviderIdentityReference names a ServiceAccount in the namespace ectobase-providers. A
// ServiceAccount that is created again under the same name is another one.
type ProviderIdentityReference struct {
	Name string
	UID  types.UID
}

// VolumePoolStatus is what the volume provider reports of the pool.
type VolumePoolStatus struct {
	// Classes are the VolumeClasses that the pool serves.
	Classes []VolumePoolClassStatus
	// Capacity of the pool in bytes.
	Capacity VolumePoolCapacity
	// ReachableFrom selects the cells whose hosts can reach the pool, by the labels of the
	// ComputeCells.
	ReachableFrom *metav1.LabelSelector
	// Capabilities are what the backend can do beyond plain volumes: oci-disk (fill a
	// Volume from a disk image in an OCI registry) and writer-handoff (pass a volume to
	// another host while the VM runs).
	Capabilities []string
	Conditions   []metav1.Condition
}

// VolumePoolClassStatus is a VolumeClass that the pool serves.
type VolumePoolClassStatus struct {
	Name string
}

// VolumePoolCapacity is the capacity of a pool in bytes.
type VolumePoolCapacity struct {
	// Total is the capacity that the provider is configured with.
	Total resource.Quantity
	// Allocated is the sum of the sizes of the Volumes on the pool, without the failed
	// ones.
	Allocated resource.Quantity
	// Available is total minus allocated, and never negative.
	Available resource.Quantity
}

// +genclient
// +genclient:nonNamespaced
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// VolumePool is a storage backend, or a part of one, that Volumes are placed on. An
// operator creates it, and one volume provider serves it. Its labels say where it is.
type VolumePool struct {
	metav1.TypeMeta
	metav1.ObjectMeta

	Spec   VolumePoolSpec
	Status VolumePoolStatus
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// VolumePoolList is a list of VolumePool objects.
type VolumePoolList struct {
	metav1.TypeMeta
	metav1.ListMeta

	Items []VolumePool
}
