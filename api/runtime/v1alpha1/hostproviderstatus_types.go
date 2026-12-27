// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"

	runtimeapi "github.com/ectobase/ectobase/api/runtime"
)

// ProviderKind is a kind of provider that a host needs.
type ProviderKind string

const (
	// ProviderVolumePool: the storage provider of a VolumePool.
	ProviderVolumePool ProviderKind = ProviderKind(runtimeapi.ProviderVolumePool)
	// ProviderNetworkPlugin: the network provider of a NetworkPlugin.
	ProviderNetworkPlugin ProviderKind = ProviderKind(runtimeapi.ProviderNetworkPlugin)
	// ProviderMachineRuntime: the machine runtime on the host itself.
	ProviderMachineRuntime ProviderKind = ProviderKind(runtimeapi.ProviderMachineRuntime)
)

// MachineRuntimeProvider is the name of a host's machine runtime in spec.providerRef. The
// UID there is the Host's.
const MachineRuntimeProvider = "machineruntime"

// The conditions of a HostProviderStatus and their reasons.
const (
	// ConditionProviderReady reports whether the provider can serve the host now.
	ConditionProviderReady = runtimeapi.ConditionProviderReady
	// ConditionFenceIntegrityHealthy reports whether the provider is sure that it can keep
	// this host out once it is fenced.
	ConditionFenceIntegrityHealthy = runtimeapi.ConditionFenceIntegrityHealthy
	// ReasonOutstandingHostFence (Ready False): the provider still has the host cut off as
	// a whole, because of a Fence.
	ReasonOutstandingHostFence = runtimeapi.ReasonOutstandingHostFence
	// ReasonProviderUnavailable (Ready=False or Ready=Unknown): the provider does not answer, or
	// its backend serves nobody at the moment.
	//
	// On a grant that is not Ready yet: its provider is not ready to serve it.
	ReasonProviderUnavailable = runtimeapi.ReasonProviderUnavailable
	// ReasonReflectionLost (Ready Unknown, only in a cell): the cell agent cannot reach
	// central, so the report may be out of date.
	ReasonReflectionLost = runtimeapi.ReasonReflectionLost
	// ReasonAssessmentUnimplemented (Ready False): the provider does not implement the
	// call by which it would report on hosts, so nothing says that it serves this one.
	ReasonAssessmentUnimplemented = runtimeapi.ReasonAssessmentUnimplemented
	// ReasonFenceIncident (FenceIntegrityHealthy False): an open integrity incident covers
	// the host. The message names it.
	ReasonFenceIncident = runtimeapi.ReasonFenceIncident
)

// IncidentScope is what an integrity incident blocks. In an incident the provider found
// that something it had cut off may still have access.
type IncidentScope string

const (
	// IncidentScopeVolume: one volume gets no new holder, on any host.
	IncidentScopeVolume IncidentScope = IncidentScope(runtimeapi.IncidentScopeVolume)
	// IncidentScopeHost: nothing that needs the provider is placed on this host.
	IncidentScopeHost IncidentScope = IncidentScope(runtimeapi.IncidentScopeHost)
	// IncidentScopeProvider: nothing that needs the provider is placed on any host that
	// has the incident.
	IncidentScopeProvider IncidentScope = IncidentScope(runtimeapi.IncidentScopeProvider)
)

// HostProviderStatusName is the name of the report on a provider for a host.
func HostProviderStatusName(cellUID, hostUID types.UID, kind ProviderKind, providerUID types.UID) string {
	return runtimeapi.HostProviderStatusName(cellUID, hostUID, runtimeapi.ProviderKind(kind), providerUID)
}

// +genclient
// +genclient:nonNamespaced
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
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec HostProviderStatusSpec `json:"spec"`
	// +optional
	Status HostProviderStatusStatus `json:"status,omitempty"`
}

// HostProviderStatusSpec says which provider and which host the report is about. The
// cell agent writes it. Neither ever changes, except for the host's generation.
type HostProviderStatusSpec struct {
	// HostRef is the host.
	HostRef HostReference `json:"hostRef"`
	// ProviderRef is the provider.
	ProviderRef ProviderReference `json:"providerRef"`
	// Addresses are the storage addresses of the host. The provider looks by them whether
	// it has the host cut off.
	// +optional
	// +listType=atomic
	Addresses []string `json:"addresses,omitempty"`
	// LivenessEpoch is raised by central when the provider has stopped working: its Lease
	// has expired, or its assessments no longer progress. That makes its last report
	// outdated, and nothing is placed by it until the provider reports again. It is no
	// epoch of a Machine or Volume.
	// +optional
	LivenessEpoch int64 `json:"livenessEpoch,omitempty"`
}

// ProviderReference names a provider.
type ProviderReference struct {
	// Kind is VolumePool, NetworkPlugin or MachineRuntime.
	Kind ProviderKind `json:"kind"`
	// Name of the VolumePool or NetworkPlugin, or machineruntime.
	Name string `json:"name"`
	// UID of the VolumePool or NetworkPlugin. For a machine runtime it is the UID of the
	// Host.
	UID types.UID `json:"uid"`
}

// HostProviderStatusStatus is what the provider reports.
type HostProviderStatusStatus struct {
	// ObservedHostUID is the UID of the Host that the provider looked at.
	// +optional
	ObservedHostUID types.UID `json:"observedHostUID,omitempty"`
	// ObservedGeneration is the metadata.generation that the provider looked at. If it is
	// not the present one, the report is outdated.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// Conditions are Ready and FenceIntegrityHealthy.
	// +optional
	// +listType=map
	// +listMapKey=type
	Conditions []metav1.Condition `json:"conditions,omitempty"`
	// Incidents are the open integrity incidents of the provider that cover the host.
	// +optional
	// +listType=map
	// +listMapKey=id
	Incidents []ProviderIncident `json:"incidents,omitempty"`
	// ExclusionGuarantee is what the provider declares: Provided or NotProvided. As long
	// as it is not set, nothing that needs the provider is placed on the host. A provider
	// that still has something cut off, or still serves grants, cannot take Provided back.
	// +optional
	ExclusionGuarantee ExclusionGuarantee `json:"exclusionGuarantee,omitempty"`
}

// ExclusionGuarantee is whether a provider can cut a host off.
type ExclusionGuarantee string

const (
	// ExclusionProvided: it can. FenceIntegrityHealthy then counts for the placement.
	ExclusionProvided ExclusionGuarantee = ExclusionGuarantee(runtimeapi.ExclusionProvided)
	// ExclusionNotProvided: it cannot, and FenceIntegrityHealthy does not count.
	ExclusionNotProvided ExclusionGuarantee = ExclusionGuarantee(runtimeapi.ExclusionNotProvided)
)

// ProviderIncident is an open integrity incident.
type ProviderIncident struct {
	// ID of the incident at the provider. It never changes.
	ID string `json:"id"`
	// Scope is what it blocks.
	Scope IncidentScope `json:"scope"`
}

// +k8s:deepcopy-gen:interfaces=k8s.io/apimachinery/pkg/runtime.Object

// HostProviderStatusList is a list of HostProviderStatus objects.
type HostProviderStatusList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`

	Items []HostProviderStatus `json:"items"`
}
