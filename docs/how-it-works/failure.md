---
title: "Failure, fencing and recovery"
description: "What happens when a host, a cell or central is lost, and what keeps a disk from two writers"
---

# Failure, fencing and recovery

**Runtime continuity is distinct from workload HA.** An isolated host may continue running indefinitely; restoring an instance elsewhere requires a safe proof that its previous owner cannot still execute or write.

| Scenario | Existing VMs | New operations / recovery |
|---|---|---|
| Central IaaS API unavailable | Continue | Pause new placements and ownership transfers. Cells may act only within existing authority |
| Central kube-apiserver or IaaS etcd quorum lost | Continue | Public API may fail; cells reconcile accepted work |
| Central-to-cell partition | Continue | Stop new upstream placements to that cell; continue delegated local work |
| Cell DB quorum lost | Continue | Freeze new allocation/failover until safe consistency restored |
| Computelet restart | Continue | Inspect/adopt runtime; resume journal |
| Hypervisor failure | Affected VMs stop | Cell HA only after reliable fencing and accessible storage |
| Network/storage controller outage | Established paths continue if designed accordingly | New attach/config operations may wait |
| Data-plane fabric failure | May interrupt workloads | Separate network/storage redundancy and recovery required |
| Erroneous central delete or rollout | Potentially affected | Rate limits, scoped authority, safeguards and phased rollout |

## Invariants

- No VM stops merely because it cannot reach a management server.
- Desired state that is missing because central cannot be read, or only from a cache, is not a deletion instruction. An assignment that a live read of an authoritative central does not contain is retired ([Who decides](state.md#who-decides)).
- No active VM is registered to two host ownership epochs simultaneously; enforce at the effective fencing boundary, not just in a database.
- No two owners may acquire a single-writer disk or exclusive PCI allocation.
- No committed allocation is reclaimed because a management heartbeat expired.
- No unconfirmed remote commit permits scheduling a duplicate instance.
- No reconnect applies stale generations or mass-removes local workloads.

Use storage fencing (e.g., enforced writer tokens where supported), network isolation and/or independent host fencing appropriate to the deployment. If fencing cannot be established, freeze failover for that instance. A database epoch alone cannot stop a disconnected QEMU process. Local autonomous restart on the same host is allowed only under documented restart policy and retained ownership.

DR restores are especially sensitive: a restored database can be older than actual running allocations (for central: [Restoring central's database](../operate/restore.md#restoring-centrals-database)). Before re-enabling new allocation, isolate the failed authority, reconcile surviving hosts and external attachments, rebuild reservations, and issue a new fenced epoch. Backups cannot substitute for runtime ownership verification.

## Network and storage independence

Existing forwarding/security policy, storage sessions, metadata and DHCP renewal paths must not require central reconciliation. For autonomous recovery and migration, the cell must also be authorized to transfer existing port bindings and volume attachment ownership without depending on the central Kubernetes API. Design credential rollover, plugin restart and host reboot behavior explicitly. Garbage collection must respect disconnected resources. Outage tolerance is bounded by the data plane and by any unavoidable credential or dependency expiration; test these limits rather than promise indefinite operation.

## Autonomy and operation authority

Cells are not merely placement shards: each is an independent migration, HA and resource ownership domain. The central control plane owns VM intent, placement policy and cell ownership; the cell owns the concrete host assignment and local execution decisions. A request may enter through the central API, but an accepted intra-cell operation must not require synchronous central participation to complete.

| Operation | Authority | Central API required? |
|---|---|---|
| Restart crashed VM on the same host | Computelet under accepted restart policy | No |
| Recover VM on another host in the same cell | Cell HA controller, after effective fencing | No |
| Intra-cell live or cold migration | Cell migration controller | No |
| Host maintenance, evacuation and local rebalancing | Cell under delegated policy | No |
| Customer-requested resize or entitlement change | Central control plane + cell | Normally yes |
| Move a VM between cells | Central ownership coordinator + participating cells | For authorization and ownership transfer |
| Recover after entire cell loss | Central recovery controller | Yes |

**One side looks for a place at any time.** First the cell, once. If a delegated Machine does not run and no healthy host of its cell has room for it, the cell gives it back with one write to its own record, and starts it no more. Then central ends the range without a Fence, as nothing of it runs, and places the Machine in any cell. The cell gives it back only while it reaches central. Otherwise nobody else could start the Machine, so the cell keeps it and goes on looking on its own hosts. So a full cell cuts nobody off, and there is no moment in which both start it. A VM that still runs, as during a drain, is not given back: it runs on until it has a place.

An unplanned host failure is not live migration: volatile guest state is lost unless independently replicated, and restart may entail application downtime. If autonomous recovery is not safe or there is insufficient local capacity, keep the instance Unknown/RecoveryBlocked and escalate rather than automatically expand the failure domain. Outage-triggered mass rebalancing or unnecessary live migration is prohibited by default; local maintenance and recovery may continue under policy.

## Autonomous VM recovery and fencing

During a central outage, a cell with explicit offline recovery authority may recover instances on healthy local hosts using its persisted accepted VM intent, policy, resource allocations and network/storage references. Distinguish the following paths:

- Agent crash: adopt the existing runtime; do not restart healthy VMM processes.
- Guest/VM process crash: restart on the same host only if policy permits and ownership remains valid.
- Host failure: fence the previous execution authority, then recover elsewhere if compatible capacity and accessible durable disks exist.
- Entire cell failure: centrally coordinated recovery only after establishing that the old cell cannot still execute the instance or write its storage.

The cell health controller correlates agent heartbeats, independent host/BMC health, hypervisor signals and fabric/storage reachability. Loss of any one signal is not proof of death. A durable recovery workflow must verify effective fencing, reserve a replacement, transfer existing storage and network ownership, rebuild/start according to policy, verify runtime health and report an event upstream. If fencing fails or is ambiguous, block recovery and retain the ownership record. Fencing a host may affect many tenant VMs; apply blast-radius controls, audit and rate limits appropriate to the mechanism.

Recovery preserves data only where the underlying volume or replicated disk is available and safe to attach. Local-only disks may be unrecoverable after host loss. Distinguish recovery time and recovery point objectives from management API availability.

```mermaid
flowchart TB
  l["Host unreachable"]:::warn
  q["Can the cell prove prior<br/>execution / writer is fenced?"]:::neutral
  no["NO / UNKNOWN<br/>Preserve ownership · block recovery"]:::danger
  yes["YES<br/>Reserve compatible target"]:::cell
  a["Transfer bindings / writer ownership"]:::cell
  b["Reconstruct and boot<br/>Verify health"]:::host
  l --> q
  q -->|"no"| no
  q -->|"yes"| yes
  yes --> a
  a --> b
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 13. Host loss is not proof of death. Without effective fencing, block recovery and retain ownership.*

### Epochs and ranges

A Machine has one scalar epoch, and so has each Volume for its attachments. Central assigns the Machine to a cell at epoch N, and with that lends the cell the 1000 epochs after N. Each execution in the cell takes the next of them, on the same host or on another one. Another assignment, to this cell or another, starts above the whole range. So any two epochs of a Machine can be compared, whoever counted them.

The backends enforce it: they refuse a cell's call outside its range, and every call at an epoch that has ended. A database row, an epoch in a payload, or a lease timeout alone cannot stop a disconnected hypervisor and is no proof that it is safe to recover. Management leases do not terminate healthy VMs.

### Cell assignment

Central owns the authoritative assignment of each Machine realization to a ComputeCell. It is the immutable `MachineInstance.spec.cellRef`, containing the cell's name and UID. Provider grants follow the committed assignment. Execution requires independent authorization and valid resource grants. There is no separate assignment resource.

The contract, each part enforced by central ([Current Ectobase resource lifecycle](lifecycle.md)) and tested through kube-apiserver with a cell's own principal:

1. Central is the only principal that commits a `cellRef`. A cell creates no instance or grant and assigns none.
2. A `cellRef` is immutable for the instance's lifetime, for every writer, central's included.
3. A grant (`VolumeAttachment`, `NetworkAttachment`) is assigned only to its instance's committed cell, by name and UID.
4. Reassignment is a new instance at the next epoch, never an edit. The obsolete instance's cell keeps what it holds only to release it, until central retires it.
5. A cell recreated under a name (same name, new UID) inherits no assignment of its predecessor.
6. An assignment alone never authorizes execution: the execution's epoch and role, its binding to a host, and Ready grants are each still required.

Assignment is not authority. The desired configuration, the epoch, the assignment, the role, the host binding, host capacity and storage and network access each have their own record and writer ([Current Ectobase resource lifecycle](lifecycle.md)). The cell keeps its part on its copy of the assignment (`status.execution`): the current execution, and the steps to the next one. The broker reflects a summary of it. During a partition, central shows the last observation.

### Central's transitions and the cell's

| Operation | Only writer of the decision | Required evidence |
|---|---|---|
| First placement or cell change | Central scheduler (a new instance committed to the cell; a move is the next epoch's instance) | The Machine's current epoch, committed capacity or prepared target hold as appropriate, release or effective exclusion of any former owner before activation |
| Local move, host recovery or drain | Cell lifecycle controller within the accepted assignment | Local quorum, authorized policy, reserved capacity, provider access and source exclusion before replacement runs |
| Publish or revoke access | Authority for that network subject or Volume | Current delegation, holder identity, subject epoch and proof appropriate to the backend |
| Change desired power, delete or revoke entitlement | Central intent controller, acknowledged by cell | Serialized intent revision and explicit release or fencing. Keep deletion pending while the outcome is unknown |

**The delegation at the backends.** `Delegate` records at each backend which cell has the subject, under which assignment and for which epochs. A provider makes a cell's calls under that delegation, by its own connection to the cell, and the backend refuses the call of any other. The release of the assignment's grant, or a Fence of the whole range, ends the delegation, and an ended one is never active again. A range that was only prepared for a live move is taken back on a condition: every provider ends it only if the other cell never took over, by its own durable record, and refuses otherwise (`DELEGATION_TAKEN_OVER`). So what central knows of the move may be old, and the VM that runs keeps its disk and its network. This is all in the scalar epochs of ERI.

**Partition race.** Suppose cell A advances from epoch 18 to 19 while central sees only 18. Central does not need to know: its Fence covers the whole range, and every backend refuses A from then on. If a backend that the recovery needs cannot confirm that, the Machine is not started elsewhere. For a lost cell this also takes an operator's word that nothing of it runs. A host disconnected from its cell can preserve a running guest, but starts none.

## Delegated network and storage operations

Cell-local migration/recovery requires more than existing data paths surviving: new attachment and port-binding operations for an existing instance must work without the central API.

| Operation | Central authority | Cell authority |
|---|---|---|
| Create a tenant network or allocate new entitlement | Yes, or explicitly delegated | Not by default |
| Rebind an interface and preserve provider identity | Authorize intent/policy | Execute through network authority |
| Create a volume or allocate new entitlement | Yes, or explicitly delegated | Not by default |
| Reattach existing authorized volume | Authorize intent/policy | Execute through storage authority |
| Transfer exclusive storage writer ownership | Define constraints | Execute with effective storage fencing |
| Reserve replacement GPU under same entitlement | Define allowed flavor and policy | Execute locally |

A delegated network or volume operation should carry the instance UID, immutable provider subject or volume ID, allocation/operation ID, expected source and destination, the delegation and the epoch. Backends enforce scope, generation, idempotency, attachment ownership and authorization. A retry or stale instruction cannot rebind the port or reveal the volume to an unauthorized host. The cell should have no unrestricted network provisioning, arbitrary volume access or other-cell authority simply because it has recovery permissions.

Network/storage control services may be shared if their availability and authorization remain independent of central management; established forwarding and volume sessions alone are insufficient to guarantee new bindings during failover. Validate plugin authentication and credentials throughout the supported offline interval.

### What the current providers can guarantee

- **EVPN.** Its controller originates routes and keeps its state in the Kubernetes cluster under central by default, or behind an [API server of the fabric's own](../operate/providers.md#a-provider-that-serves-cells-directly). After a Fence every host that follows the fabric drops the frames of the old holder. A host that is itself cut off from the reflectors keeps the state it had until it is back. [Operations and known gaps](https://github.com/ectobase/ectobase-provider-evpn/blob/main/docs/operations.md) has the bounds.
- **Ceph.** [The RBD provider](https://github.com/ectobase/ectobase-provider-ceph#readme) gives each attachment and host binding a user and a client address of its own. A Fence blocklists exactly that address, so it cuts off one attachment and no other guest of the host.
- **Cloud Hypervisor.** [The migration relay](https://github.com/ectobase/ectobase-provider-cloud-hypervisor#readme) freezes the source before forwarding Complete and persists markers. The target holds the guest paused, and runs it only when a `Promote` of that attempt resumes it. A lost response can require operator intervention.

A provider serves each cell from that cell's own API, so a new binding there needs no central. It needs the provider, its backend and wherever the provider keeps its state. Measure steady-state traffic survival and ability to make new bindings separately.

## Reserve compatible HA and maintenance capacity

Distinguish physical capacity, normal allocatable capacity, committed and temporarily reserved resources, protected HA headroom and migration headroom. Headroom is a placement policy, not a separately existing device; avoid double counting in inventory. Normal availability advertisements subtract protected headroom, while the cell can explicitly draw from it for authorized recovery.

A homogeneous 32-host cell with eight GPUs per host tolerating one host failure needs at least one host's equivalent spare capacity (3.125% of installed capacity, or eight GPUs), assuming otherwise identical hosts, surviving fabric and movable workloads. This is a lower bound, not a guarantee. A collection of eight single-GPU fragments on different hosts cannot recover an eight-GPU instance. Account for NUMA/CPU/memory, accelerator models and connectivity, exclusive devices, port/volume accessibility, power/rack failures and maintenance overlap.

Use topology-aware N+M headroom and placement simulations for advertised HA classes. Bound migration concurrency and account for temporary allocation of both source and destination. Explicitly report degraded HA capacity; decide whether to reject new placements, defer maintenance, or escalate when the protected reserve is exhausted. A cell cannot promise failover of all workloads if migration or recovery depends on unavailable hardware or data.

## Per-VM policy and cross-cell escalation

Attach resolved availability policy to each accepted assignment. The following illustrates a policy shape, not finalized API fields:

```yaml
spec:
  availabilityPolicy:
    hostFailure:
      action: RestartInCell
    liveMigration:
      enabled: true
      scope: Cell
    maintenance:
      action: MigrateIfPossible
    cellFailure:
      action: CrossCellRecovery
    recovery:
      requireFencing: true
      preserveVolumes: true
      preserveNetworkIdentity: true
```

Candidate service classes include standard (same-host restart), HA (local recovery), dedicated (fixed hardware or licensing constraints), maintenance-resilient (eligible automatic migration) and disaster recovery (coordinated recovery beyond the owning cell). Resolve policy before assignment and retain it locally; a central outage must not silently broaden permission.

Cross-cell moves are exceptional. Require a durable central ownership-transfer decision, target reservations, verified source release/fencing, storage and network handoff, and a new instance at the next epoch committed to the destination cell. An authorized transfer may complete a previously durably decided safe step during a coordinator outage; otherwise pause safely without competing ownership. Do not autonomously launch the VM in a different cell based on an unreachable source. Initially prioritize same-host restart, intra-cell recovery and migration, followed by autonomous evacuation and required cross-cell migration. Cross-cell cold migration is the baseline mobility capability; live migration between cells is a required capability for the explicitly eligible initial configuration described in [Cross-cell live migration: coordinated ownership handoff](migration.md#cross-cell-live-migration-coordinated-ownership-handoff). Cross-cell disaster recovery is distinct and requires validated fencing and durable data access. The cross-cell VM mobility contract applies independently of deployment profile; it does not imply support for migrating a cell controller between profiles.

Nova Cells v2 provides a relevant precedent: its documentation distinguishes supported cross-cell cold migration/resize from intra-cell live migration and evacuation [11]. This is a precedent, not a requirement to replicate Nova's implementation.

## Autonomy acceptance matrix (distributed profile)

| Failure domain | Runtime on healthy hosts | Intra-cell migration / HA | New provisioning / cross-cell |
|---|---|---|---|
| Central API or IaaS etcd unavailable | Continue | Accepted or delegated local work, with local DB and dependencies healthy | New central requests unavailable; no new cross-cell ownership decision |
| Cell DB quorum lost | Continue | No new unsafe ownership transfer; pause/reconcile in-flight work | No new allocations in affected cell |
| Host failure | Other hosts continue | Recover affected VMs only after fencing and with compatible reserve | Healthy cells unaffected |
| Network/storage control unavailable | Established paths continue if supported | Block operations requiring unavailable new bindings or ownership transfer | Restricted |
| Entire cell unavailable | Depends on surviving hosts and data paths | No local coordination assumed | Central recovery, subject to effective fencing and replication/storage accessibility |

For the distributed profile, a proposed acceptance target is 24 hours disconnected from the central IaaS API with healthy local control and data-plane dependencies: verify that existing VMs remain operational, explicitly authorized local migrations complete, and a deliberately failed host's eligible VMs recover safely in the same cell. The duration is a test target, not a guaranteed SLA. Extend the test to cover the longest planned credential rotation, storage session lifetime, maintenance and DHCP/metadata renewal behavior. Measure migration downtime, recovery time, recovery success and headroom depletion.
