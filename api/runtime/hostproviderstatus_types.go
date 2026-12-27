// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package runtime

import (
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// ProviderKind is a kind of provider that a host needs.
type ProviderKind string

const (
	// ProviderVolumePool: the storage provider of a VolumePool.
	ProviderVolumePool ProviderKind = "VolumePool"
	// ProviderNetworkPlugin: the network provider of a NetworkPlugin.
	ProviderNetworkPlugin ProviderKind = "NetworkPlugin"
	// ProviderMachineRuntime: the machine runtime on the host itself.
	ProviderMachineRuntime ProviderKind = "MachineRuntime"
)

// ProviderKinds are every ProviderKind.
var ProviderKinds = []ProviderKind{ProviderVolumePool, ProviderNetworkPlugin, ProviderMachineRuntime}

// The conditions of a HostProviderStatus and their reasons.
const (
	// ConditionProviderReady reports whether the provider can serve the host now.
	ConditionProviderReady = "Ready"
	// ConditionFenceIntegrityHealthy reports whether the provider is sure that it can keep
	// this host out once it is fenced.
	ConditionFenceIntegrityHealthy = "FenceIntegrityHealthy"
)

// Reasons of a HostProviderStatus's conditions.
const (
	// ReasonOutstandingHostFence (Ready False): the provider still has the host cut off as
	// a whole, because of a Fence.
	ReasonOutstandingHostFence = "OutstandingHostFence"
	// ReasonProviderUnavailable (Ready=False or Ready=Unknown): the provider does not answer, or
	// its backend serves nobody at the moment.
	//
	// On a grant that is not Ready yet: its provider is not ready to serve it.
	ReasonProviderUnavailable = "ProviderUnavailable"
	// ReasonAssessmentUnimplemented (Ready False): the provider does not implement the
	// call by which it would report on hosts, so nothing says that it serves this one.
	ReasonAssessmentUnimplemented = "AssessmentUnimplemented"
	// ReasonReflectionLost (Ready Unknown, only in a cell): the cell agent cannot reach
	// central, so the report may be out of date.
	ReasonReflectionLost = "ReflectionLost"
	// ReasonFenceIncident (FenceIntegrityHealthy False): an open integrity incident covers
	// the host. The message names it.
	ReasonFenceIncident = "FenceIncident"
)

// IncidentScope is what an integrity incident blocks. In an incident the provider found
// that something it had cut off may still have access.
type IncidentScope string

const (
	// IncidentScopeVolume: one volume gets no new holder, on any host.
	IncidentScopeVolume IncidentScope = "Volume"
	// IncidentScopeHost: nothing that needs the provider is placed on this host.
	IncidentScopeHost IncidentScope = "Host"
	// IncidentScopeProvider: nothing that needs the provider is placed on any host that
	// has the incident.
	IncidentScopeProvider IncidentScope = "Provider"
)

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// HostProviderStatus is the report of one provider on one host: whether it can serve that
// host. An instance is placed on a host only if each provider that it needs has a current
// report with Ready and FenceIntegrityHealthy True. The latter does not count for a
// provider that declares NotProvided in exclusionGuarantee.
//
// The storage and network providers report in central, and the cell agent copies the report
// into the cell. A host reports on its own machine runtime in the cell, and the cell agent
// copies that to central.
//
// The name is <cell UID>.<host UID>.<kind of provider in lower case>.<provider UID>.
type HostProviderStatus struct {
	metav1.TypeMeta
	metav1.ObjectMeta

	Spec   HostProviderStatusSpec
	Status HostProviderStatusStatus
}

// HostProviderStatusSpec says which provider and which host the report is about. The
// cell agent writes it. Neither ever changes, except for the host's generation.
type HostProviderStatusSpec struct {
	HostRef     HostReference
	ProviderRef ProviderReference
	// Addresses are the storage addresses of the host. The provider looks by them whether
	// it has the host cut off.
	Addresses []string
	// LivenessEpoch is raised by central when the provider has stopped working: its Lease
	// has expired, or its assessments no longer progress. That makes its last report
	// outdated, and nothing is placed by it until the provider reports again. It is no
	// epoch of a Machine or Volume.
	LivenessEpoch int64
}

// ProviderReference names a provider.
type ProviderReference struct {
	Kind ProviderKind
	Name string
	UID  types.UID
}

// HostProviderStatusStatus is what the provider reports.
type HostProviderStatusStatus struct {
	// ObservedHostUID is the UID of the Host that the provider looked at.
	ObservedHostUID types.UID
	// ObservedGeneration is the metadata.generation that the provider looked at. If it is
	// not the present one, the report is outdated.
	ObservedGeneration int64
	// Conditions are Ready and FenceIntegrityHealthy.
	Conditions []metav1.Condition
	// Incidents are the open integrity incidents of the provider that cover the host.
	Incidents []ProviderIncident
	// ExclusionGuarantee is what the provider declares: Provided or NotProvided. As long
	// as it is not set, nothing that needs the provider is placed on the host. A provider
	// that still has something cut off, or still serves grants, cannot take Provided back.
	ExclusionGuarantee ExclusionGuarantee
}

// ExclusionGuarantee is whether a provider can cut a host off.
type ExclusionGuarantee string

const (
	// ExclusionProvided: it can. FenceIntegrityHealthy then counts for the placement.
	ExclusionProvided ExclusionGuarantee = "Provided"
	// ExclusionNotProvided: it cannot, and FenceIntegrityHealthy does not count.
	ExclusionNotProvided ExclusionGuarantee = "NotProvided"
)

// ExclusionGuarantees are every declared ExclusionGuarantee.
var ExclusionGuarantees = []ExclusionGuarantee{ExclusionProvided, ExclusionNotProvided}

// ProviderIncident is an open integrity incident.
type ProviderIncident struct {
	ID    string
	Scope IncidentScope
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// HostProviderStatusList is a list of HostProviderStatus objects.
type HostProviderStatusList struct {
	metav1.TypeMeta
	metav1.ListMeta

	Items []HostProviderStatus
}

// HostProviderStatusName is the name of the report on a provider for a host.
func HostProviderStatusName(cellUID, hostUID types.UID, kind ProviderKind, providerUID types.UID) string {
	return string(cellUID) + reportSuffix(hostUID, kind, providerUID)
}

// reportSuffix is what follows the cell UID in a report's name.
func reportSuffix(hostUID types.UID, kind ProviderKind, providerUID types.UID) string {
	return "." + string(hostUID) + "." + strings.ToLower(string(kind)) + "." + string(providerUID)
}
