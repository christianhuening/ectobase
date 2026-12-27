// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// MachineClassMigration says how Machines of a class may migrate.
type MachineClassMigration struct {
	// Modes are the modes that are allowed, Live and Offline. An empty list means that the
	// Machines never migrate.
	// +optional
	// +listType=set
	Modes []MigrationMode `json:"modes,omitempty"`
}

// MachineClassSpec is what every Machine of the class gets.
type MachineClassSpec struct {
	// Resources are the cpu and memory of the VM.
	Resources corev1.ResourceList `json:"resources"`
	// Migration says how the Machines may migrate. Unset allows Live and Offline.
	// +optional
	Migration *MachineClassMigration `json:"migration,omitempty"`
}

// +genclient
// +genclient:nonNamespaced
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// MachineClass is a size of Machine, which an operator defines.
type MachineClass struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec MachineClassSpec `json:"spec,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// MachineClassList is a list of MachineClass objects.
type MachineClassList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []MachineClass `json:"items"`
}
