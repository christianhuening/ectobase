// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package storage

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// VolumeClassSpec says how the Volumes of the class are made.
type VolumeClassSpec struct {
	// Provisioner is the name of the storage backend's software. The volume providers that
	// are configured with it serve the class.
	Provisioner string
	// Parameters are passed to the backend unchanged when it creates a volume.
	Parameters map[string]string
	// AllowExpansion lets the Volumes of the class grow.
	AllowExpansion bool
	// LiveMigration allows a Machine to migrate live with a Volume of the class. The
	// backend has to be capable of it too (writer-handoff in the capabilities of the
	// VolumePool).
	LiveMigration bool
}

// +genclient
// +genclient:nonNamespaced
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// VolumeClass is a kind of Volume that an operator offers.
type VolumeClass struct {
	metav1.TypeMeta
	metav1.ObjectMeta

	Spec VolumeClassSpec
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// VolumeClassList is a list of VolumeClass objects.
type VolumeClassList struct {
	metav1.TypeMeta
	metav1.ListMeta

	Items []VolumeClass
}
