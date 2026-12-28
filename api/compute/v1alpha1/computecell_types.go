// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// CellLifecycle is what an operator wants done with a cell.
type CellLifecycle string

const (
	// CellActive: the cell takes new Machines.
	CellActive CellLifecycle = "Active"
	// CellCordoned: the cell takes no new Machines. Those that it has stay.
	CellCordoned CellLifecycle = "Cordoned"
	// CellDraining: the cell takes no new Machines, and is to become empty. Its Machines
	// are not moved by it: migrate or delete them.
	CellDraining CellLifecycle = "Draining"
	// CellRetired: the cell is over. It is final once the condition Retired is True, which
	// says that the cell is empty.
	CellRetired CellLifecycle = "Retired"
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
	// +optional
	// +kubebuilder:default=Active
	Lifecycle CellLifecycle `json:"lifecycle,omitempty"`
	// Revoked shuts the cell out of central at once, for an emergency. Its VMs run on.
	// +optional
	Revoked bool `json:"revoked,omitempty"`
	// CredentialGeneration is the number in the name of the cell's certificate for
	// central. To raise it makes every certificate issued until then useless at once. The
	// cell then has to join again, and keeps its registration. It is never lowered.
	// +optional
	CredentialGeneration int64 `json:"credentialGeneration,omitempty"`
	// FailureDomain is where the cell runs. It is for people: nothing is placed by it.
	// +optional
	FailureDomain CellFailureDomain `json:"failureDomain,omitempty"`
	// HostRanges are the address ranges (CIDRs) that the storage addresses of the cell's
	// hosts are in. Central cuts a lost host of the cell off only at addresses in them, so
	// no cell can have a host of another cell cut off. Without any, central cuts no host
	// of the cell off by address.
	//
	// They are set at creation, never change, and overlap no other cell's.
	// +optional
	// +listType=atomic
	HostRanges []string `json:"hostRanges,omitempty"`
}

// CellFailureDomain is where a cell runs.
type CellFailureDomain struct {
	// Zone is the name of a zone or site.
	// +optional
	Zone string `json:"zone,omitempty"`
}

// ComputeCellStatus is what the cell reports and what central makes of it. The cell's
// agent writes all but the providers and central's conditions.
type ComputeCellStatus struct {
	// Registration is which cell joined under this ComputeCell.
	// +optional
	Registration *CellRegistration `json:"registration,omitempty"`
	// Health is the last health report of the cell.
	// +optional
	Health *CellHealth `json:"health,omitempty"`
	// Classes are how much room the cell has for each MachineClass.
	// +optional
	// +listType=map
	// +listMapKey=name
	Classes []CellClassStatus `json:"classes,omitempty"`
	// NetworkProfiles are the combinations of network plugins that live hosts of the cell
	// have, each once. A Machine goes only to a cell with a profile that can realize all
	// its interfaces. How many interfaces a host takes is not in it.
	// +optional
	// +listType=atomic
	NetworkProfiles []CellNetworkProfile `json:"networkProfiles,omitempty"`
	// Conditions are written by central (Registered, Connected, HealthReported, Trusted,
	// Lost, Retired) and by the cell (the others). An operator clears Lost.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// Providers are the storage and network providers that have something to do with the
	// cell: they can be reached from it, or have a grant in it, or a Fence to carry out
	// for it. Central writes them. They say nothing about whether a provider is ready.
	// +optional
	// +listType=atomic
	Providers []CellProvider `json:"providers,omitempty"`
	// Hosts are the cell's hosts, by the name and UID of their present registration.
	// Central has no other object for a host.
	// +optional
	// +listType=atomic
	Hosts []CellHost `json:"hosts,omitempty"`
	// Endpoint is where the cell's API server is, and which CAs it has. Providers that
	// serve the cell connect to it, and other cells get the CAs. A cell without one gets
	// no Machine (Trusted).
	// +optional
	Endpoint *CellEndpoint `json:"endpoint,omitempty"`
	// ServingProviders are the providers that serve the cell right now and are well on at
	// least one of its healthy hosts. A Machine goes only to a cell where every provider
	// of its volumes and interfaces is one of them.
	// +optional
	// +listType=atomic
	ServingProviders []CellServingProvider `json:"servingProviders,omitempty"`
	// TrustConfirmed is the number of the newest set of CAs (central's ConfigMap
	// ectobase-trust) that the cell and all its hosts have. 0: none yet.
	// +optional
	TrustConfirmed int64 `json:"trustConfirmed,omitempty"`
}

// CellEndpoint is where a cell's API is.
type CellEndpoint struct {
	// Server is its URL: https, a host and maybe a port, and nothing else.
	Server string `json:"server"`
	// CABundle are the CAs of the cell's certificates, in PEM. There are two while the
	// cell changes its CA.
	CABundle []byte `json:"caBundle"`
}

// CellServingProvider names a provider that serves a cell.
type CellServingProvider struct {
	// Kind is VolumePool or NetworkPlugin.
	Kind string `json:"kind"`
	// Name of the VolumePool or NetworkPlugin.
	Name string `json:"name"`
}

// CellHost is a host of a cell.
type CellHost struct {
	// Name of the Host object in the cell.
	Name string `json:"name"`
	// UID of the Host object. A host that is registered again under its name has another
	// one.
	UID types.UID `json:"uid"`
	// Addresses are the addresses at which the host uses the storage. A lost host is cut
	// off at them.
	// +optional
	// +listType=atomic
	Addresses []string `json:"addresses,omitempty"`
	// Generation is the name of the host's present generation. Empty until its computelet
	// took one.
	// +optional
	Generation string `json:"generation,omitempty"`
	// MigrationGroup is the host's migration group, empty if it has none.
	// If unset, the group is unknown. Central uses it only to tell
	// whether another host of the group exists. The cell checks the host
	// again before it takes a live migration.
	// +optional
	MigrationGroup *string `json:"migrationGroup,omitempty"`
	// Lost is set once the cell declared the host lost.
	// +optional
	Lost bool `json:"lost,omitempty"`
}

// CellProvider names a provider that has something to do with a cell.
type CellProvider struct {
	// Kind is VolumePool or NetworkPlugin.
	Kind string `json:"kind"`
	// Name of the VolumePool or NetworkPlugin.
	Name string `json:"name"`
	// UID of the VolumePool or NetworkPlugin.
	UID types.UID `json:"uid"`
}

// CellRegistration ties a ComputeCell to one cell. A second cell that tries to join under
// the same name has another CellIdentity, and is refused.
type CellRegistration struct {
	// CellIdentityUID is the UID of the cell's CellIdentity.
	CellIdentityUID types.UID `json:"cellIdentityUID"`
	// RegisteredAt is when the cell joined.
	RegisteredAt metav1.Time `json:"registeredAt"`
}

// CellHealth is a health report of a cell.
type CellHealth struct {
	// Sequence goes up by one with every report. Central sees by it that the cell still
	// reports.
	Sequence int64 `json:"sequence"`
	// ReportedAt is when the report was made, by the cell's clock. Nothing is decided by
	// it.
	ReportedAt metav1.Time `json:"reportedAt"`
	// Hosts counts the cell's hosts.
	Hosts CellHostCounts `json:"hosts"`
}

// CellHostCounts counts the hosts of a cell. A host can be in several of the counts, lost
// and quarantined for example.
type CellHostCounts struct {
	// Total is the number of all hosts.
	Total int32 `json:"total"`
	// Ready are the hosts whose condition Ready is True.
	Ready int32 `json:"ready"`
	// Lost are the hosts that the cell declared lost.
	Lost int32 `json:"lost"`
	// Unavailable are the hosts that are not Ready or do not renew their Lease, but are
	// not lost.
	Unavailable int32 `json:"unavailable"`
	// Draining are the hosts that an operator drains.
	Draining int32 `json:"draining"`
	// Quarantined are the hosts that take nothing new, because their HostAllocation is
	// quarantined.
	Quarantined int32 `json:"quarantined"`
	// Schedulable are the hosts that take a new VM, as far as they have room.
	Schedulable int32 `json:"schedulable"`
}

// +genclient
// +genclient:nonNamespaced
// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// ComputeCell is a cell, registered with central: a group of hosts with an API server of
// its own. Central picks the cell for a Machine, and the cell picks the host.
type ComputeCell struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   ComputeCellSpec   `json:"spec,omitempty"`
	Status ComputeCellStatus `json:"status,omitempty"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// ComputeCellList is a list of ComputeCell objects.
type ComputeCellList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []ComputeCell `json:"items"`
}

// CellClassStatus is the room of a cell for one MachineClass.
type CellClassStatus struct {
	// Name of the MachineClass.
	Name string `json:"name"`
	// Allocatable is how many more VMs of the class fit on the cell's hosts.
	Allocatable int64 `json:"allocatable"`
	// Allocated is how many VMs of the class are already taken into account in
	// allocatable.
	Allocated int64 `json:"allocated"`
}

// CellNetworkProfile is a set of network plugins that a live host of the cell has.
type CellNetworkProfile struct {
	// Plugins are the network plugins.
	// +listType=map
	// +listMapKey=name
	Plugins []CellNetworkPlugin `json:"plugins"`
}

// CellNetworkPlugin is a network plugin of a host.
type CellNetworkPlugin struct {
	// Name of the plugin.
	Name string `json:"name"`
	// Attributes are what a NetworkAttachmentClass selects the plugin by.
	// +optional
	Attributes map[string]NetworkPluginAttribute `json:"attributes,omitempty"`
	// DeviceKinds are the kinds of device that a VM can get through the plugin.
	// +optional
	// +listType=set
	DeviceKinds []DeviceKind `json:"deviceKinds,omitempty"`
}

// DeviceKind is a kind of network device: TAP, VHOST_USER, VF, VDPA or
// MACVTAP.
type DeviceKind string

// NetworkPluginAttribute is a value with a type. Exactly one of its fields is set.
// +structType=atomic
type NetworkPluginAttribute struct {
	// String is a text.
	// +optional
	String *string `json:"string,omitempty"`
	// Int is a whole number.
	// +optional
	Int *int64 `json:"int,omitempty"`
	// Bool is true or false.
	// +optional
	Bool *bool `json:"bool,omitempty"`
	// Version is a semantic version (semver), and compares as one.
	// +optional
	Version *string `json:"version,omitempty"`
}
