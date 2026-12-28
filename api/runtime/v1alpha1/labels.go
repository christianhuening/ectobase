// Copyright ectobase contributors
// SPDX-License-Identifier: Apache-2.0

package v1alpha1

import runtimeapi "github.com/ectobase/ectobase/api/runtime"

const (
	// LabelMachineUID has the UID of the Machine that a runtime object belongs to.
	LabelMachineUID = runtimeapi.LabelMachineUID
	// LabelMachine has the name of that Machine, in the same namespace.
	LabelMachine = "runtime.ectobase.dev/machine"
	// LabelEpoch has the epoch of the Machine that the object is for.
	LabelEpoch = "runtime.ectobase.dev/epoch"
	// LabelProvider has the network plugin of a NetworkAttachment. The network provider
	// selects its grants by it.
	LabelProvider = "runtime.ectobase.dev/provider"
	// LabelCell has the name of the cell that an instance or grant is placed on. The
	// agent of the cell selects by it.
	LabelCell = runtimeapi.LabelCell
	// LabelCentralUID, on a copy in a cell, has the UID of its original in central.
	LabelCentralUID = runtimeapi.LabelCentralUID
	// LabelHost, on an object in a cell, has the host that it is bound to. The computelet
	// of the host selects by it.
	LabelHost = runtimeapi.LabelHost
)

// FinalizerGrants keeps a MachineInstance in central, once it is deleted, until none of
// its grants is left. Until then it shows which host still has to let go, and whether that
// host is lost. An assignment has runtime.ectobase.dev/delegation instead.
const FinalizerGrants = "runtime.ectobase.dev/grants"

// FinalizerCellAgent keeps a grant in central until its copy is gone from the cell. So
// central never gives the volume or interface to another holder while the cell may still
// use it.
//
// It also keeps the copy of a VolumeAttachment in the cell until the cell has let go of
// the volume.
const FinalizerCellAgent = "runtime.ectobase.dev/cell-agent"

// AnnotationClearingVolume, on an assignment in central, names the last Volume
// whose holder the instance controller set out to clear, by UID and attachment
// epoch. Writing it makes a late addition to the record lose. The Volume itself
// says whether the holder was cleared.
const AnnotationClearingVolume = "runtime.ectobase.dev/clearing-volume"

// AnnotationReleaseStatement, followed by the revision of a host binding, has what the
// host of that binding said when it let go of the volume. It is signed, so whoever passes
// it on cannot forge it. Only the storage backend judges it.
//
// The computelet writes it once per revision, on the grant of an execution. The host never
// uses the volume at that revision again. The volume provider passes every statement on to
// the backend.
//
// There is none if the backend needs none, or if the host is lost.
const AnnotationReleaseStatement = "runtime.ectobase.dev/release-statement."

// AnnotationHostExclusionConfirmed, on a Fence with hostExclusionRequired, is an
// operator's word that the lost host is off or was restarted since, so that nothing that
// ran there still runs. Its value is the evidence for that.
//
// A host that is only disconnected may come back with its VMs, so that is not enough.
// Switch it off, or force the end with runtime.ectobase.dev/force-lift.
//
// The annotation completes the Fence. What still blocks the host is lifted once somebody
// deletes the Fence. On a Fence of central an operator of central sets it, on a Fence of a
// cell an administrator of that cell. Nothing in ectobase sets it by itself.
const AnnotationHostExclusionConfirmed = "runtime.ectobase.dev/host-exclusion-confirmed"

// AnnotationForceLift, on a Fence that is being deleted, orders that everything the Fence
// still blocks is lifted, whatever the host does. Its value is the Fence's spec.epoch, so
// that it cannot hit another one by mistake.
//
// It is for disaster recovery. It confirms nothing about the host: if the old VM still
// runs there, it can write to a disk that another host uses, which destroys the data.
//
// A Fence that is not Complete becomes Complete by it. The backends keep the epoch on
// record as fenced, but block nobody. In central it needs the verb recover on fences.
const AnnotationForceLift = "runtime.ectobase.dev/force-lift"

// AnnotationForceLiftBy names who set runtime.ectobase.dev/force-lift. The API server
// writes it.
const AnnotationForceLiftBy = runtimeapi.AnnotationForceLiftBy

// AnnotationForceDelete, on a Host, is an administrator's order that the Host can be
// deleted although something still depends on it. Its value is the Host's metadata.uid, so
// that it cannot hit another Host of the same name by mistake.
//
// From the deletion on the host counts as lost for good, and everything it had is fenced
// as after any loss. The Host stays until that is done, because only it has the addresses
// that this may need.
const AnnotationForceDelete = runtimeapi.AnnotationForceDelete

// FinalizerHost keeps a Host that was deleted by force until everything it had is fenced.
// The API server of the cell sets it.
const FinalizerHost = runtimeapi.FinalizerHost

// FinalizerComputelet keeps an instance and its grants in the cell until the host has let
// go of them: the VM is gone, the interface detached, the disk unplugged. Only the
// computelet of the host removes it.
//
// If the Host is deleted, the cell removes it in its place. On a NetworkAttachment it does
// so only once the interface is fenced or the grant in central is gone.
const FinalizerComputelet = "runtime.ectobase.dev/computelet"

// FinalizerNetworkProvider keeps a NetworkAttachment until its network provider has
// withdrawn it from its backend.
const FinalizerNetworkProvider = "runtime.ectobase.dev/networkprovider"

// FinalizerDelegation keeps the record of what a cell was given for a Machine complete
// (the subjects in the status of an assignment). It is on two kinds of object.
//
// On an assignment, in central and in the cell: the record is on that object and nowhere
// else. It is removed in central once the delegation is Revoked, and in the cell once the
// record is empty and no execution is left.
//
// On a grant, next to the finalizer of its provider: once the provider has removed its
// own, the backend has released the grant. The volume or interface is then taken off the
// record, and this finalizer after that. So a volume on record without a grant is one
// whose grant was never created.
const FinalizerDelegation = runtimeapi.FinalizerDelegation

// DefaultHostLeaseNamespace is the namespace in a cell in which each host renews its
// Lease. The Lease has the name of the Host.
const DefaultHostLeaseNamespace = "ectobase-system"

// DefaultElectionNamespace is the namespace in a cell for the Leases of leader elections.
// It is separate from the hosts' Leases, so that no host can touch one of them, whatever
// its name is.
const DefaultElectionNamespace = "ectobase-election"

// LabelLiveMigration, on a Host, is "true" if its machine runtime supports live migration.
// The computelet sets it.
const LabelLiveMigration = "runtime.ectobase.dev/live-migration"

// LabelMigrationGroup, on a Host, has the migration group that its machine runtime
// reports. A VM can migrate live only between hosts of the same group. The computelet sets
// it.
const LabelMigrationGroup = "runtime.ectobase.dev/migration-group"

// HostCapabilityLiveMigration, in status.hostCapabilities of an instance in central, says
// that its host supports live migration.
const HostCapabilityLiveMigration = "live-migration"

// AnnotationRejectedHosts, on an instance in a cell, lists the hosts that had no room for
// it after all, sorted and separated by commas. The host scheduler never binds the
// instance to one of them again.
const AnnotationRejectedHosts = "runtime.ectobase.dev/rejected-hosts"

// DefaultProviderLeaseNamespace is the namespace in central in which every storage and
// network provider renews its Lease.
const DefaultProviderLeaseNamespace = "ectobase-system"

// ProviderLeaseName is the name of the Lease of the network provider that serves plugin:
// "network-plugin.<plugin>".
func ProviderLeaseName(plugin string) string { return "network-plugin." + plugin }

// VolumeProviderLeaseName is the name of the Lease of the volume provider that serves
// pool: "volume-pool.<pool>".
func VolumeProviderLeaseName(pool string) string { return "volume-pool." + pool }

// AnnotationAssessmentSequence, on the Lease of a provider, is a number that the provider
// raises by one after every completed round of host assessments. It never decreases.
//
// A provider can renew its Lease while its assessments hang. This number then stands
// still, central notices that, and no longer trusts the last assessments.
const AnnotationAssessmentSequence = "runtime.ectobase.dev/assessment-sequence"

// FieldManagerHostScheduler is the field manager under which the host scheduler of a cell
// writes.
const FieldManagerHostScheduler = "ectobase-hostscheduler"

// AnnotationPlacedAt is the time at which central's scheduler placed an instance on its
// cell (RFC 3339). It is written together with spec.cellRef and never changes. Central
// compares it with the time at which a cell was lost.
const AnnotationPlacedAt = runtimeapi.AnnotationPlacedAt

// AnnotationHostUID, on a grant or a Fence in a cell, has the UID of the Host that the
// label runtime.ectobase.dev/host names. Both are set and removed together.
const AnnotationHostUID = runtimeapi.AnnotationHostUID

// AnnotationJournal, on the Lease of a host, names the operation journal that the host is
// expected to have, as <journalID>/<generation>. So a lost journal is noticed. The host
// sets it if there is none, and raises its generation. Only an administrator of the cell
// removes it or changes the journal.
const AnnotationJournal = "runtime.ectobase.dev/journal"

// AnnotationLost, on the Lease of a host, says that the host is lost. The cell controller
// manager sets it, as <hostUID>/<sessionUID>@<resourceVersion>: who held the Lease, and
// the version of the Lease at which it was seen expired.
//
// It is accepted only while the Lease is still at that version. So either the host renews
// its Lease in time, or it is lost, never both. From then on the host can no longer write
// to the Lease.
//
// A host that has returned repeats the value on its Host (status.returnedFrom). The cell
// controller manager then removes it, once the Host is no longer Lost.
const AnnotationLost = "runtime.ectobase.dev/lost"

// AnnotationMissingWritesReported, on the cell's copy of an assignment that is being
// deleted, says that central has read the last status.execution.missingWrites, or no
// longer exists. The copy stays until then, since nothing else says that a volume lacks
// its last writes.
const AnnotationMissingWritesReported = "runtime.ectobase.dev/missing-writes-reported"

// ProviderNamespace is the namespace in central for the ServiceAccounts of the providers.
// The spec.identityRef of a VolumePool or a NetworkPlugin names one of them.
const ProviderNamespace = "ectobase-providers"
