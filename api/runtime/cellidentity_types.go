// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// CellIdentityName is the name of the one CellIdentity of a cell: local.
const CellIdentityName = "local"

// +genclient
// +genclient:nonNamespaced
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// CellIdentity says which cell this is and to which central it belongs. There is one, with
// the name local, and only a cell has it. The cell agent creates it when the cell joins.
// Central has its UID on record in the ComputeCell (status.registration), so a cell that
// was set up anew is not taken for the old one.
type CellIdentity struct {
	metav1.TypeMeta
	metav1.ObjectMeta

	Spec   CellIdentitySpec
	Status CellIdentityStatus
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// CellIdentityList is a list of CellIdentity objects.
type CellIdentityList struct {
	metav1.TypeMeta
	metav1.ListMeta

	Items []CellIdentity
}

// CellIdentitySpec is set at creation and never changes.
type CellIdentitySpec struct {
	// ComputeCellRef is the ComputeCell in central that stands for this cell.
	ComputeCellRef CellObjectReference
	// Central is the central that this cell belongs to.
	Central CentralEndpoint
}

// CellObjectReference names a ComputeCell in central.
type CellObjectReference struct {
	Name string
	UID  types.UID
}

// CentralEndpoint is the API server of central, and how the cell agent recognizes it.
type CentralEndpoint struct {
	// Server is its URL: https, the host in lower case, always with a port, and without a
	// slash at the end.
	Server string
	// TrustAnchors are the fingerprints of the CAs that the certificate of central is
	// checked against: the SHA-256 of the public key (SubjectPublicKeyInfo) in lower-case
	// hex, sorted. This is the set from the creation. status.trustAnchors has the present
	// one.
	TrustAnchors []string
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
	Registration CellRegistrationState
	// ConfirmedAt is when central confirmed it.
	ConfirmedAt *metav1.Time
	// TrustAnchors are the fingerprints that the cell agent accepts for central now. It begins
	// with those of the spec. When the CA bundle of the cell agent changes, the cell agent takes
	// over the new ones after it has reached the same central with one of the old ones. If
	// the new bundle has none of the old ones, the cell agent stops with IdentityConflict.
	TrustAnchors []string
	// TrustConfirmed is the number of the newest set of CAs that every host of the cell
	// that can migrate live has. A host that is behind it is not Ready. It never
	// decreases, and 0 means none yet. The ComputeCell in central shows it too.
	TrustConfirmed int64
	// Conditions has IdentityConflict: whether the cell agent has stopped.
	Conditions []metav1.Condition
}
