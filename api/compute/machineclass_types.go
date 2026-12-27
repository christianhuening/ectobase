// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package compute

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// MachineClassMigration says how Machines of a class may migrate.
type MachineClassMigration struct {
	// Modes are the modes that are allowed, Live and Offline. An empty list means that the
	// Machines never migrate.
	Modes []MigrationMode
}

// MachineClassSpec is what every Machine of the class gets.
type MachineClassSpec struct {
	// Resources are the cpu and memory of the VM.
	Resources corev1.ResourceList
	// Migration says how the Machines may migrate. Unset allows Live and Offline.
	Migration *MachineClassMigration
}

// +genclient
// +genclient:nonNamespaced
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// MachineClass is a size of Machine, which an operator defines.
type MachineClass struct {
	metav1.TypeMeta
	metav1.ObjectMeta

	Spec MachineClassSpec
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// MachineClassList is a list of MachineClass objects.
type MachineClassList struct {
	metav1.TypeMeta
	metav1.ListMeta

	Items []MachineClass
}
