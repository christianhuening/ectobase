---
title: "The computelet and ERI"
description: "The agent on each host, and the contract through which it drives machines, disks and networks"
---

# The computelet and ERI

The computelet is a host-scoped, kubelet-inspired reconciler, not a fleet scheduler. It manages local VM lifecycle and hardware operations for accepted assignments. It connects outward to the cell-apiserver over mutual TLS. Choose host-scoped Kubernetes LIST/WATCH and status updates for the initial management API, rather than inventing a separate gRPC control protocol. Local runtime, networking, storage and device plugin interfaces remain gRPC-based. Persistent watches, bounded queues, reconnect jitter and backpressure avoid coordinated reconnect storms.

```mermaid
flowchart TB
  api["cell-apiserver"]:::cell
  i["Scoped API client / informer"]:::cell
  ds["Durable accepted assignments"]:::neutral
  rs["Runtime observer"]:::neutral
  rec["Instance reconciler<br/>Ownership + activation gates"]:::host
  j["Operation journal / resource manager"]:::neutral
  vm["Hypervisor runtime"]:::host
  api -->|"LIST/WATCH + status"| i
  i -->|"checkpoint"| ds
  ds -->|"desired"| rec
  rs -->|"observed"| rec
  rec -->|"persist steps"| j
  rec -->|"execute"| vm
  vm -->|"inspect"| rs
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 10. Computelet reconciles only assigned Instances using durable desired state and observed runtime state.*

Maintain a durable checkpoint of accepted assignments, UID, desired generation, activation gate and ownership epochs. An informer cache alone is insufficient if the computelet restarts while the cell API is unavailable. Rebuild runtime observations from the hypervisor, then reconcile the last accepted assignment against runtime state. Explicit deletion/tombstone operations, rather than missing list results, authorize destructive actions. A disconnected host must not promote a shadow instance or resume a suspended source with stale authority.

Enroll each host with a scoped certificate identity (e.g. system:hypervisor:hv-042). A dedicated Host authorizer enforces host ownership for GET/LIST/WATCH and status/Lease writes, including server-side scope for collection subscriptions. It may read its assigned Instances and attachment references, report its own device inventory and renew its heartbeat; it cannot assign itself workloads, alter public VM intent, bump epochs, claim unassigned devices, view other tenants or issue arbitrary deletes. Client-side label/field selectors alone are not authorization. Persisted status is event-driven; host health heartbeats do not expire committed VMs.

```mermaid
flowchart TB
  c["Computelet · desired-state reconciler"]:::cell
  r["Runtime plugin"]:::central
  n["Network plugin"]:::central
  s["Storage plugin"]:::central
  d["Device plugin"]:::central
  rr["KVM / Cloud Hypervisor"]:::host
  nn["SDN / OVS"]:::host
  ss["Storage fabric"]:::host
  dd["GPU / PCI / FPGA"]:::host
  c -->|"gRPC"| r
  c -->|"gRPC"| n
  c -->|"gRPC"| s
  c -->|"gRPC"| d
  r --> rr
  n --> nn
  s --> ss
  d --> dd
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 11. A common computelet owns execution; gRPC plugins encapsulate runtime, network, storage and devices.*

Provider controllers allocate the network resources their model requires, provision volumes and authorize attachments; host-side operations bind ports, stage/attach volumes and prepare runtime configuration. Add a device plugin abstraction for inventory, health and preparation:

```protobuf
service DevicePlugin {
  rpc ListDevices(ListDevicesRequest)
      returns (ListDevicesResponse);
  rpc WatchDevices(WatchDevicesRequest)
      returns (stream DeviceEvent);
  rpc PrepareDevice(PrepareDeviceRequest)
      returns (PrepareDeviceResponse);
  rpc UnprepareDevice(UnprepareDeviceRequest)
      returns (UnprepareDeviceResponse);
  rpc GetDeviceHealth(GetDeviceHealthRequest)
      returns (GetDeviceHealthResponse);
}
```

This is an illustrative contract; message fields, permissions and error semantics must be specified. Each operation carries a resource UID, allocation ID, ownership epoch and idempotency key. Capability/version negotiation, deadlines and retryable versus terminal error codes are mandatory. Drivers must discover existing state after restart and never clean up resources merely because a controller connection vanished.

VM creation typically prepares devices, storage and network before boot. Reverse cleanup is explicit and reconciled; attachment credentials and single-writer ownership must be validated before reuse. No cross-plugin distributed transaction is assumed; use durable step state and compensating actions.

## ERI today

The runtime API persists desired work and observed results. ERI is the gRPC contract for executing steps. The [protobuf definitions](https://github.com/ectobase/ectobase/blob/main/eri/proto/ectobase/eri) and [conformance suites](https://github.com/ectobase/ectobase/blob/main/eri/conformance) are the implementation reference. All services below use `ectobase.eri.<package>.v1alpha1`.

| Service | Caller and responsibility | RPCs |
|---|---|---|
| Identity | Every endpoint exposes provider, contract version, services, capabilities and readiness | `GetInfo`, `Probe` |
| MachineRuntime | Computelet to VMM provider for a single execution attempt | `CreateMachine`, `GetMachine`, `ListMachines`, `UpdatePower`, `DeleteMachine`, `AttachInterface`, `DetachInterface`, `AttachVolume`, `DetachVolume`, `PrepareMigration`, `Migrate`, `CancelMigration`, `Promote`, streaming `Exec` |
| NetworkPlugin | Computelet to the network host agent for a compatible network device. Its requests name the host | `Attach`, `Promote`, `Detach` |
| NetworkRuntime | [The network provider library](https://github.com/ectobase/ectobase/blob/main/pkg/networkprovider/doc.go) to provider authority for delegation, after host binding, during transfer and at release, and per-host readiness | `Delegate`, `Commit`, `Withdraw`, `Promote`, `Fence`, `AssessHosts` |
| VolumePlugin | Computelet to the storage host agent for a usable disk. Its requests name the host | `Stage`, `Promote`, `Unstage` |
| VolumeRuntime | [The volume provider library](https://github.com/ectobase/ectobase/blob/main/pkg/volumeprovider/doc.go) to storage authority for durable data and grants, and per-host readiness | `CreateVolume`, `ExpandVolume`, `DeleteVolume`, `Delegate`, `Publish`, `AuthorizeHost`, `Unpublish`, `Promote`, `Fence`, `Unfence`, `AssessHosts` |
| KeyManagement | Draft, for encrypted volumes later: wrapped keys and their holders. Neither core nor any provider uses it yet | `WrapKey`, `UnwrapKey`, `Promote`, `ReleaseKey`, `Fence`, `Unfence` |

**Identity across retries.** [Computelet requests](https://github.com/ectobase/ectobase/blob/main/pkg/computelet/requests.go) use the central MachineInstance UID for the runtime ID and the Machine UID for stable identity. Attachment IDs are original grant UIDs. The network subject is (Machine UID, interface name) at the Machine epoch. The storage subject is the Volume UID with a [separately allocated attachment epoch](https://github.com/ectobase/ectobase/blob/main/internal/controllers/instance/allocate.go). A disk can outlive a Machine. Never order disk access by comparing epochs from different Machines. Keep the same IDs on retries, reject conflicting reuse and retain stale-holder tombstones across restarts. `Unfence` must never resurrect a retired holder.

**Identity lifetimes.** Each identity in the contract names one thing for one lifetime. None stands in for another.

| Identity | Names | Ends when | Carried by |
|---|---|---|---|
| Provider registration UID | One logical provider installation | Its `VolumePool` or `NetworkPlugin` is deleted. Registered again under the name, it is another provider | `spec.storageProviderRef`, `spec.pluginRef`, a report's `spec.providerRef` |
| Provider process instance ID | One process lifetime of an endpoint | The process exits | `GetInfoResponse.instance_id`, `ProbeResponse.instance_id` |
| Host UID | One host incarnation | The `Host` is deleted. A host recreated under its name and address is another one | `hostRef.uid`, `HostIncarnation.uid` |
| Attachment ID | One logical attachment: the central grant's UID | The grant is released | `attachment_id` |
| Binding revision | One committed binding of an attachment to a host | Never reused: another binding takes a higher revision | `status.hostBinding.revision`, `authorization.bindingRevision`, `binding_revision` |

A provider process restart invalidates no attachment, binding or authorization, so none of them is keyed on an instance ID or compared with one. An instance ID has two uses: a caller that cached a `GetInfo` answer reads it again, and an operator sees that a process restarted.

**Capability, readiness, authorization.** These are three separate answers, and no field gives two of them. A capability (Identity capabilities, `status.capabilities`, a plugin's drivers) is what an implementation supports, and losing a backend never removes one. Readiness (`Probe`, `AssessHosts`, a `Ready` condition) is whether it can provide that now. An authorization (`AuthorizeHost`, the `Authorized` condition, the host-scoped refusals) is whether one operation is permitted. A provider that is not ready may refuse an operation for that reason, but a refusal makes the provider neither unready nor less capable. A placement needs every provider it uses to be ready for the host, the host's MachineRuntime included; a running instance is not disturbed when one is lost ([Provider readiness and placement](../operate/providers.md#provider-readiness-and-placement)).

**Plugin discovery.** The computelet scans one directory (`--plugin-dir`) at every heartbeat. A socket says by its `Identity` which network or volume plugin it is and what it supports. A volume goes to the one plugin that lists its connection's driver; a driver that two plugins list goes to neither. The journal records the plugin that staged a volume, and only that one is asked to promote or unstage it: a replacement that lists the same driver inherits nothing.

**Host-scoped authorization.** The contract separates preparing a volume grant from permitting its use. `Publish` prepares it and returns no credential: core refuses a connection that carries one. The cell commits the execution to a host and records that on its grant as `status.hostBinding`, with a revision that increases with every other binding. The volume provider then calls `AuthorizeHost` for exactly that binding, and stores the answer as `status.authorization` only while the grant still shows the binding it asked for. The API server refuses any other write, so a delayed answer cannot replace a newer binding's.

| `AuthorizeHost` request, against the provider's record | Answer |
|---|---|
| Same revision, host and intent | The same credential |
| Older revision | `STALE_BINDING_REVISION` |
| Same revision, another host or intent | `BINDING_REVISION_CONFLICT` |
| Newer revision, previous credential revoked and its sessions excluded | A new credential |
| Newer revision, before that | `PREVIOUS_BINDING_NOT_REVOKED`, and the caller repeats |

A provider also refuses for a host-wide fence (`HOST_NOT_AUTHORIZED`), an earlier incarnation of the host (`STALE_HOST_INCARNATION`), its own readiness (`PROVIDER_NOT_READY`) and an open integrity incident (`INTEGRITY_INCIDENT`). A refusal removes `status.authorization` and shows on the grant's `Authorized` condition, the Machine's `VolumesAuthorized` and in the message of its `InstanceReady`; the grant stays Ready. A provider may refuse the `Publish` itself under an incident. A grant that was not Ready before then shows `Ready=False/IntegrityIncident`, no host is chosen, and the Machine shows `HostScheduled=False/IntegrityIncident`. Core repeats the call until the cause is gone, except after a stale revision, a revision conflict or a stale incarnation, which only another binding changes. A call without an answer changes nothing.

The request carries the Machine epoch and the volume epoch as separate fields, each compared only with its own resource. The provider reads the committed binding in the cell, and trusts the cell for its own hosts. A backend that scopes a credential by network address (Ceph's `/32` or `/128`) scopes a source and not a Host UID: it cannot tell two incarnations at one address apart. Credentials are therefore unique per attachment and binding, a rebind revokes and excludes the previous one first, and the cell authorizer delivers one only to the incarnation it was given for. A credential that may have been used needs the backend's exclusion before the volume is reassigned; a refusal alone never interrupts a running workload. The [conformance suite](https://github.com/ectobase/ectobase/blob/main/eri/conformance) holds a VolumeRuntime to these answers. How Ceph implements them is documented with the [Ceph provider](https://github.com/ectobase/ectobase-provider-ceph#readme).

**Device negotiation.** Compare Identity capabilities with the actual grant and host. ERI can describe TAP, vhost-user, VF, vDPA and macvtap, plus block paths, vhost-user block sockets, native storage connections and empty disks. The [Cloud Hypervisor provider](https://github.com/ectobase/ectobase-provider-cloud-hypervisor#readme) supports a subset. Its Ceph path uses [krbd](https://github.com/ectobase/ectobase-provider-ceph#readme) block devices. Exclude unsupported combinations before binding and handle `UNSUPPORTED` at execution. The DevicePlugin sketch above is an extension.

**Gates before every activating call.** Before `AttachInterface`, `Stage`, `CreateMachine`, a power-on, `PrepareMigration` or `Promote`, the [computelet](https://github.com/ectobase/ectobase/blob/main/pkg/computelet/allocation.go) re-reads its instance copy past every cache, and requires a reserved allocation entry at the instance's UID and epoch, a known role, and every grant copy Ready at that epoch and of that instance. A `Stage` also needs the volume's authorization for exactly this host incarnation, on the grant copy re-read the same way; until then the instance reports `Ready=False/WaitingForAuthorization`. An execution, the instance a cell makes itself for a Machine assigned to it, needs its volumes authorized for exactly this host and binding revision, checked again right before its machine is started, and one without a volume is never started. None of this asks central. Keeping a running guest, adopting it and cleanup pass no gate, and a volume in use is kept when its authorization goes. A call whose outcome it does not know is journaled; unless the provider lists the operation in `eri.ectobase.dev/safe-retry`, the host stays quarantined until the outcome is known.

**Sensitive data.** The volume credential is in `status.authorization` of the execution's grant in the cell, never in central and never in the connection context. In the cell, the cell's controllers, the provider of the grant's pool and the host that the execution is bound to read it. Treat reads, watches, snapshots and backups as secret access, encrypt at rest and redact before logging. Prefer scoped redemption handles when the authority can remain available locally. Keep key material out of public objects. Require a tested key renewal path before advertising offline encrypted recovery.

## Independent network APIs

Keep the Machine interface small. `attachment.className` selects the implementation, `ref` identifies a same-namespace object by group, kind and name, and `parameters` conveys opaque provider input. The provider defines valid combinations. Core reconciles a `NetworkAttachment` per execution attempt. An independently versioned provider API owns the long-lived intent, any address allocation, policy, routing and cleanup. A class can also offer an ephemeral interface without any tenant network object.

| Provider | Tenant contract | What survives a host change | Eligibility constraint |
|---|---|---|---|
| [EVPN today](https://github.com/ectobase/ectobase-provider-evpn#readme) | `evpn.ectobase.dev/v1alpha1 Network` with IPv4 CIDR and optional MTU | Provider NetworkLease holds IP and MAC per Machine interface and Network. VNI and address claims stay private | Same reachable fabric, guarded TAP and valid route originator |
| Routed IPv6 example | Class with provider parameters requesting a delegated prefix | Provider retains prefix allocation and moves the next hop | Destination can advertise that prefix and suppress the old path |
| VPC example | Typed reference to a provider-owned port | Provider retains port ID, addresses and policy | Destination can enforce the same policy and transfer ownership |
| Direct VF example | Reference to a provider allocation | Only properties the provider explicitly guarantees | Reserve a compatible VF once through the cell allocator. Default to offline moves unless device state and isolation can transfer |

### Classes, plugins and bindings

**Class and plugin.** An operator registers each network provider as a `NetworkPlugin` and offers it through a `NetworkAttachmentClass`, which names the plugin, selects among the attributes that hosts' plugins advertise, and sets the device kinds and `liveMigration`. A tenant names only the class. A grant pins the plugin by name and UID and the rest of the class as it was, so an edit affects new grants only. Central places an instance only on a cell with a host profile that serves **all** its interfaces, and the cell binds it only to a host whose ready plugins do. Nothing falls back to a default: an unknown class, or a plugin whose provider does not run, shows on the Machine. A `NetworkPlugin` registered again under its name is another provider, and gets no call for its predecessor's grants.

**Opaque binding.** `NetworkPlugin.Attach` returns the guest's device, with an optional MAC and MTU, and a binding of at most 4096 bytes that only the provider's own backend reads. The computelet writes it to `status.binding`, and core passes it to `NetworkRuntime.Commit` together with the host recorded for the grant. Core compares bindings byte by byte and nothing more: for one attachment on one host a plugin must return the same bytes every time, also after a restart.

**Host fencing.** Every network provider can cut off a lost host: a Fence cuts off the interface on whatever host holds it, and the Machine starts elsewhere only after that. The backend declares it as the capability `eri.ectobase.dev/subject-fencing`. That is a duty and no choice: the NetworkPlugin of a backend that does not declare it is not Ready and says why, no interface of it is prepared, and it enforces no Fence. So nothing runs on such a network, and no recovery goes on without the cut ([Host fencing at the network](../operate/providers.md#host-fencing-at-the-network)).

Class revisions that drain, and a schema for `parameters`, are not built.

The [network provider library](https://github.com/ectobase/ectobase/blob/main/pkg/networkprovider) already offers provider hooks for constraining, preparing and releasing grants. Keep provider-specific Kubernetes clients there or in the provider controller. Validate tenant permission to use the referenced resource, pin its resolved UID and reject replacement under the same name. The provider should retain allocations needed for recovery while denying new uses of a deleting object. Cross-namespace access stays disabled. If introduced, require explicit approval from the target namespace, following the [Gateway API ReferenceGrant model](https://gateway-api.sigs.k8s.io/reference/api-types/referencegrant/).

The host supplies evidence about local setup. Core does not judge a binding's content, and tells the provider the committed host so that it can. For the target, check host identity against independently registered fabric identities and the provider’s lease before accepting a binding. Only that provider may confirm commit, promotion or fencing for its subject. Persist evidence of the provider revision and cutover outcome so an old Withdraw cannot erase a newer binding.

**Why this boundary fits.** [Neutron ML2](https://docs.openstack.org/neutron/latest/admin/config-ml2.html) demonstrates how drivers can use agents or external controllers. Ectobase also needs different tenant object models, so the common layer ends at the attachment lifecycle. The [CSI controller and node split](https://github.com/container-storage-interface/spec/blob/master/spec.md) provides a precedent for separating authority from host preparation. ERI adds explicit migration roles and fencing. Neither precedent establishes the safety of a particular provider.
