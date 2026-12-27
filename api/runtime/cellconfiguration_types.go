// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// CellConfigurationName is the name of the one CellConfiguration of a cell: local.
const CellConfigurationName = "local"

// +genclient
// +genclient:nonNamespaced
// +genclient:noStatus
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// CellConfiguration has the settings of a cell. There is one, with the name local, and
// only a cell has it. The installation creates it, and an administrator of the cell
// changes it. Without it nothing in the cell is reconciled.
type CellConfiguration struct {
	metav1.TypeMeta
	metav1.ObjectMeta

	Spec CellConfigurationSpec
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// CellConfigurationList is a list of CellConfiguration objects.
type CellConfigurationList struct {
	metav1.TypeMeta
	metav1.ListMeta

	Items []CellConfiguration
}

// CellConfigurationSpec has the settings.
type CellConfigurationSpec struct {
	// HostGracePeriod is how long the Lease of a host has to stay expired before the host
	// counts as lost. It has to be longer than maxClockSkew.
	HostGracePeriod metav1.Duration
	// MaxClockSkew is how far the clocks of any two machines of the cell may be apart. At
	// most one minute.
	MaxClockSkew metav1.Duration
	// Restore is there while the cell's etcd is being restored from a backup. Every
	// HostAllocation that is created meanwhile gets restorePending.
	Restore *CellRestore
}

// CellRestorePhase is how far a restore is.
type CellRestorePhase string

const (
	// CellRestoreEstablishing: the restore is still marking the allocation records of all
	// hosts. The cell agent copies nothing in either direction.
	CellRestoreEstablishing CellRestorePhase = "Establishing"
	// CellRestoreEstablished: the allocation record of every host has restorePending. The
	// cell agent works again, and each host stays closed until its record was checked.
	CellRestoreEstablished CellRestorePhase = "Established"
)

// CellRestore says that a restore is under way.
type CellRestore struct {
	Phase     CellRestorePhase
	StartedAt metav1.Time
	Reason    string
}
