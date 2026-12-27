// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	runtimeapi "github.com/ectobase/ectobase/api/runtime"
)

// CellIdentityName is the name of the one CellIdentity of a cell: local.
const CellIdentityName = runtimeapi.CellIdentityName

// +genclient
// +genclient:nonNamespaced
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// CellIdentity says which cell this is and to which central it belongs. There is one, with
// the name local, and only a cell has it. The cell agent creates it when the cell joins.
// Central has its UID on record in the ComputeCell (status.registration), so a cell that
// was set up anew is not taken for the old one.
type CellIdentity struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   CellIdentitySpec   `json:"spec,omitempty"`
	Status CellIdentityStatus `json:"status,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// CellIdentityList is a list of CellIdentity objects.
type CellIdentityList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []CellIdentity `json:"items"`
}

// CellIdentitySpec is set at creation and never changes.
type CellIdentitySpec struct {
	// ComputeCellRef is the ComputeCell in central that stands for this cell.
	ComputeCellRef CellObjectReference `json:"computeCellRef"`
	// Central is the central that this cell belongs to.
	Central CentralEndpoint `json:"central"`
}

// CellObjectReference names a ComputeCell in central.
type CellObjectReference struct {
	// Name of the ComputeCell.
	Name string `json:"name"`
	// UID of the ComputeCell.
	UID types.UID `json:"uid"`
}

// CentralEndpoint is the API server of central, and how the cell agent recognizes it.
type CentralEndpoint struct {
	// Server is its URL: https, the host in lower case, always with a port, and without a
	// slash at the end.
	Server string `json:"server"`
	// TrustAnchors are the fingerprints of the CAs that the certificate of central is
	// checked against: the SHA-256 of the public key (SubjectPublicKeyInfo) in lower-case
	// hex, sorted. This is the set from the creation. status.trustAnchors has the present
	// one.
	// +listType=set
	TrustAnchors []string `json:"trustAnchors"`
}

// CellRegistrationState is how far a cell is with joining central.
type CellRegistrationState string

const (
	// CellRegistrationPending: central has not confirmed it yet.
	CellRegistrationPending CellRegistrationState = "Pending"
	// CellRegistrationRegistered: central has this cell on record.
	CellRegistrationRegistered CellRegistrationState = "Registered"
)

// CellIdentityStatus is written by the cell agent.
type CellIdentityStatus struct {
	// Registration is Pending or Registered.
	// +optional
	Registration CellRegistrationState `json:"registration,omitempty"`
	// ConfirmedAt is when central confirmed it.
	// +optional
	ConfirmedAt *metav1.Time `json:"confirmedAt,omitempty"`
	// TrustAnchors are the fingerprints that the cell agent accepts for central now. It begins
	// with those of the spec. When the CA bundle of the cell agent changes, the cell agent takes
	// over the new ones after it has reached the same central with one of the old ones. If
	// the new bundle has none of the old ones, the cell agent stops with IdentityConflict.
	// +optional
	// +listType=set
	TrustAnchors []string `json:"trustAnchors,omitempty"`
	// TrustConfirmed is the number of the newest set of CAs that every host of the cell
	// that can migrate live has. A host that is behind it is not Ready. It never
	// decreases, and 0 means none yet. The ComputeCell in central shows it too.
	// +optional
	TrustConfirmed int64 `json:"trustConfirmed,omitempty"`
	// Conditions has IdentityConflict: whether the cell agent has stopped.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}
