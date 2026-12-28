// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package compute

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// CellLifecycle is what an operator wants done with a cell.
type CellLifecycle string

const (
	CellActive   CellLifecycle = "Active"
	CellCordoned CellLifecycle = "Cordoned"
	CellDraining CellLifecycle = "Draining"
	CellRetired  CellLifecycle = "Retired"
)

// ComputeCellSpec is written by an operator. What a cell is placed by are the labels of
// the ComputeCell: a Machine's cellSelector, a volume pool's reachableFrom and the
// topology of a grant select over them.
type ComputeCellSpec struct {
	// Lifecycle is Active, Cordoned, Draining or Retired. A cell is created Active (the
	// default) or Cordoned. From then on it moves one step at a time, in either direction:
	// Active, Cordoned, Draining, Retired.
	//
	// A retired cell can go back to Draining only while something is still in it. Once the
	// condition Retired is True, the cell is empty and Retired is final.
	Lifecycle CellLifecycle
	// Revoked shuts the cell out of central at once, for an emergency. Its VMs run on.
	Revoked bool
	// CredentialGeneration is the number in the name of the cell's certificate for
	// central. To raise it makes every certificate issued until then useless at once. The
	// cell then has to join again, and keeps its registration. It is never lowered.
	CredentialGeneration int64
	// FailureDomain is where the cell runs. It is for people: nothing is placed by it.
	FailureDomain CellFailureDomain
	// HostRanges are the address ranges (CIDRs) that the storage addresses of the cell's
	// hosts are in. Central cuts a lost host of the cell off only at addresses in them, so
	// no cell can have a host of another cell cut off. Without any, central cuts no host
	// of the cell off by address.
	//
	// They are set at creation, never change, and overlap no other cell's.
	// +optional
	// +listType=atomic
	HostRanges []string
}

// CellFailureDomain is where a cell runs.
type CellFailureDomain struct {
	Zone string
}

// ComputeCellStatus is what the cell reports and what central makes of it. The cell's
// agent writes all but the providers and central's conditions.
type ComputeCellStatus struct {
	Registration *CellRegistration
	Health       *CellHealth
	// Classes are how much room the cell has for each MachineClass.
	Classes []CellClassStatus
	// NetworkProfiles are the combinations of network plugins that live hosts of the cell
	// have, each once. A Machine goes only to a cell with a profile that can realize all
	// its interfaces. How many interfaces a host takes is not in it.
	NetworkProfiles []CellNetworkProfile
	// Conditions are written by central (Registered, Connected, HealthReported, Trusted,
	// Lost, Retired) and by the cell (the others). An operator clears Lost.
	Conditions []metav1.Condition
	// Providers are the storage and network providers that have something to do with the
	// cell: they can be reached from it, or have a grant in it, or a Fence to carry out
	// for it. Central writes them. They say nothing about whether a provider is ready.
	Providers []CellProvider
	// Hosts are the cell's hosts, by the name and UID of their present registration.
	// Central has no other object for a host.
	Hosts []CellHost
	// Endpoint is where the cell's API server is, and which CAs it has. Providers that
	// serve the cell connect to it, and other cells get the CAs. A cell without one gets
	// no Machine (Trusted).
	Endpoint *CellEndpoint
	// ServingProviders are the providers that serve the cell right now and are well on at
	// least one of its healthy hosts. A Machine goes only to a cell where every provider
	// of its volumes and interfaces is one of them.
	ServingProviders []CellServingProvider
	// TrustConfirmed is the number of the newest set of CAs (central's ConfigMap
	// ectobase-trust) that the cell and all its hosts have. 0: none yet.
	TrustConfirmed int64
}

// CellEndpoint is where a cell's API is.
type CellEndpoint struct {
	// Server is its URL: https, a host and maybe a port, and nothing else.
	Server string
	// CABundle are the CAs of the cell's certificates, in PEM. There are two while the
	// cell changes its CA.
	CABundle []byte
}

// CellServingProvider names a provider that serves a cell.
type CellServingProvider struct {
	// Kind is VolumePool or NetworkPlugin.
	Kind string
	Name string
}

// CellHost is a host of a cell.
type CellHost struct {
	Name      string
	UID       types.UID
	Addresses []string
	// Generation is the name of the host's present generation. Empty until its computelet
	// took one.
	Generation string
	// MigrationGroup is the host's migration group, empty if it has none.
	// If unset, the group is unknown.
	MigrationGroup *string
	// Lost is set once the cell declared the host lost.
	Lost bool
}

// CellProvider names a provider that has something to do with a cell.
type CellProvider struct {
	// Kind is VolumePool or NetworkPlugin.
	Kind string
	Name string
	UID  types.UID
}

// CellRegistration ties a ComputeCell to one cell. A second cell that tries to join under
// the same name has another CellIdentity, and is refused.
type CellRegistration struct {
	// CellIdentityUID is the UID of the cell's CellIdentity.
	CellIdentityUID types.UID
	RegisteredAt    metav1.Time
}

// CellHealth is a health report of a cell.
type CellHealth struct {
	// Sequence goes up by one with every report. Central sees by it that the cell still
	// reports.
	Sequence int64
	// ReportedAt is when the report was made, by the cell's clock. Nothing is decided by
	// it.
	ReportedAt metav1.Time
	Hosts      CellHostCounts
}

// CellHostCounts counts the hosts of a cell. A host can be in several of the counts, lost
// and quarantined for example.
type CellHostCounts struct {
	Total, Ready, Lost, Unavailable, Draining, Quarantined, Schedulable int32
}

// +genclient
// +genclient:nonNamespaced
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// ComputeCell is a cell, registered with central: a group of hosts with an API server of
// its own. Central picks the cell for a Machine, and the cell picks the host.
type ComputeCell struct {
	metav1.TypeMeta
	metav1.ObjectMeta

	Spec   ComputeCellSpec
	Status ComputeCellStatus
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// ComputeCellList is a list of ComputeCell objects.
type ComputeCellList struct {
	metav1.TypeMeta
	metav1.ListMeta

	Items []ComputeCell
}

// CellClassStatus is the room of a cell for one MachineClass.
type CellClassStatus struct {
	// Name of the MachineClass.
	Name string
	// Allocatable is how many more VMs of the class fit on the cell's hosts.
	Allocatable int64
	// Allocated is how many VMs of the class are already taken into account in
	// allocatable.
	Allocated int64
}

// CellNetworkProfile is a set of network plugins that a live host of the cell has.
type CellNetworkProfile struct {
	Plugins []CellNetworkPlugin
}

// CellNetworkPlugin is a network plugin of a host.
type CellNetworkPlugin struct {
	Name       string
	Attributes map[string]NetworkPluginAttribute
	// DeviceKinds are the kinds of device that a VM can get through the plugin.
	DeviceKinds []DeviceKind
}

// DeviceKind is a kind of network device: TAP, VHOST_USER, VF, VDPA or
// MACVTAP (one of capability.DeviceKindNames).
type DeviceKind string

// NetworkPluginAttribute is a value with a type. Exactly one of its fields is set.
type NetworkPluginAttribute struct {
	String  *string
	Int     *int64
	Bool    *bool
	Version *string
}
