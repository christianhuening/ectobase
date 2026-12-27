---
title: "Moving a Machine"
description: "Offline and live moves, inside a cell and between cells"
---

# Moving a Machine

## Intra-cell migration workflow

```mermaid
flowchart TB
  r["Central API<br/>Async notification only"]:::central
  c["Cell migration controller<br/>Reserve · journal · fence · finalize"]:::cell
  a["Source computelet<br/>Running → quiesced"]:::host
  b["Target computelet<br/>Prepared → running"]:::host
  c -.->|"event"| r
  c -->|"local operation"| a
  c -->|"local operation"| b
  a -->|"direct migration stream"| b
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 12. Intra-cell migration stays within the cell authority. Central notification is asynchronous.*

Persist a local migration operation with VM UID, operation ID, expected cell/host epoch, source and destination, selected migration mode, reservation references, durable phase and observed runtime evidence. Enforce one conflicting lifecycle operation per instance. The migration controller is restartable; a new leader adopts the operation by inspecting both hosts and the network/storage authority.

1. Check policy, hypervisor/CPU/machine-type compatibility, runtime and device migration support, source health, network reachability and storage locality.
2. Reserve exact target CPU, memory, devices and relevant temporary network/storage resources while source allocation remains committed. If no compatible reserve exists, defer or reject.
3. Prepare the destination and transfer VM state directly host-to-host over an authenticated migration network; control-plane services coordinate metadata only. For non-shared storage, use an explicitly supported disk-copy mode with capacity and bandwidth checks.
4. Execute the mode-specific cutover: coordinate guest quiescence, network binding and single-writer storage/VM execution ownership; ensure the old authority cannot resume independently before the destination becomes active.
5. Verify the destination is authoritative and healthy, commit the new host allocation and release source resources only after confirming safe completion. Publish a deduplicated event upstream; never await a central acknowledgement.

Before cutover, abort and release target reservations where the migration mode supports safe cancellation. After cutover, reconcile to the authoritative destination; do not assume rollback is possible (some migration modes cannot safely return to the source). If the outcome is uncertain, quarantine the instance and inspect runtime and fencing evidence rather than booting another copy. Use bounded concurrency and bandwidth per host/cell; do not let an evacuation overload storage or the network.

Migration capability is derived from the exact VM configuration and validated against the destination. Standard CPU VMs may support live migration; NUMA/pinned CPU and hugepages require compatible topology; disk migration needs an explicit supported mode; GPU, MIG/vGPU, other PCI passthrough and SR-IOV require device-, driver- and runtime-specific migration support. A flavor must not advertise live migration merely because a GPU of the same model is available. Unsupported live migration can use planned cold migration if allowed.

## Cross-cell live migration: coordinated ownership handoff

This section is the design for its own migration resources, which are not built. As built, central holds the place in the other cell with an instance of the role `Reservation` and records the move in the Machine's `status.migration`; the two cells hand the guest over, and central decides only what they cannot settle ([Current Ectobase resource lifecycle](lifecycle.md)).

The central cross-cell migration controller is the coordinator, not the data plane. It uses authenticated clients to both cell API servers and network/storage authorities. Each cell has its own migration controller; computelets run a common migration executor for both local and cross-cell moves. The QEMU/KVM migration channel runs directly between source and destination hosts over a secured, bandwidth-limited migration fabric. No VM memory or disk data travels through API servers or etcd.

```mermaid
flowchart TB
  r["iaas-apiserver<br/>CrossCellMigration + ownership"]:::central
  rc["Cross-cell migration controller"]:::central
  a["Source cell-apiserver"]:::cell
  b["Target cell-apiserver"]:::cell
  ac["Source migration controller"]:::cell
  bc["Target migration controller"]:::cell
  ah["Source computelet<br/>Running VM"]:::host
  bh["Target computelet<br/>Shadow VM"]:::warn
  r -->|"observe / commit"| rc
  rc -->|"source operation"| a
  rc -->|"target operation"| b
  ac -->|"client"| a
  bc -->|"client"| b
  a -->|"assignment"| ah
  b -->|"assignment"| bh
  ah -->|"direct migration stream"| bh
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 14. Central cross-cell coordinator controls the handoff; migration bytes flow directly between hypervisors.*

### Central and cell-local migration objects

The central CrossCellMigration is the durable operation intent. Source and destination each reconcile an InstanceMigration object referencing the same immutable migration ID and VM UID. Persist source and destination cells, expected source epoch, proposed target epoch, desired generation, reservation references, durable phase, migration capabilities and observed outcomes. Serialize conflicting lifecycle/placement actions on the VM while this operation is active.

```yaml
# Proposed resource, not served today
apiVersion: compute.ectobase.dev/v1alpha1
kind: CrossCellMigration
metadata:
  name: migration-123
spec:
  machineRef: vm-production-01
  machineUID: vm-12345
  sourceCell: cell-07
  targetCell: cell-12
  migrationMode: Live
  maxDowntimeMs: 500  # target, not a guarantee
status:
  phase: Preparing
  sourceCellEpoch: 3
  proposedTargetCellEpoch: 4
```

```yaml
# Proposed resource, not served today
apiVersion: runtime.ectobase.dev/v1alpha1
kind: InstanceMigration
metadata:
  name: migration-123
spec:
  role: Source
  machineInstanceRef: instance-86210
  targetCell: cell-12
  expectedCellEpoch: 3
status:
  phase: WaitingForDestination
---
# Proposed resource, not served today
apiVersion: runtime.ectobase.dev/v1alpha1
kind: InstanceMigration
metadata:
  name: migration-123
spec:
  role: Destination
  machineUID: vm-12345
  sourceCell: cell-07
  proposedCellEpoch: 4
status:
  phase: ReservingResources
```

The proposed target Instance is a shadow representation created with an explicit execution gate. Reserve its resources and prepare a non-executing runtime to receive migration state; ordinary Running reconciliation cannot activate it. Provisional target resources coexist with committed source resources. A hold may expire before an operation commits, but cleanup must not reclaim a target while the handoff outcome is ambiguous.

```yaml
spec:
  machineUID: vm-12345
  hypervisorName: hv-091
  powerState: Running
  activation:
    mode: MigrationTarget
    migrationRef: migration-123
    ownershipEpoch: 4
    enabled: false
```

```mermaid
flowchart TB
  v["Public VM UID vm-12345<br/>Owner cell-07 · epoch 3"]:::central
  a["Source Instance · cell-07<br/>Epoch 3 · committed resources<br/>RUNNING / ACTIVE"]:::host
  b["Target shadow Instance · cell-12<br/>Proposed epoch 4 · reserved resources<br/>EXECUTION DISABLED"]:::warn
  v -->|"authoritative"| a
  v -.->|"provisional"| b
  a -->|"pre-copy"| b
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 15. One VM identity, two temporary representations, one execution authority. Shadow activation is gated until ownership and attachments transfer.*

### Execution and commit boundary

```mermaid
flowchart TB
  a["Validate / persist operation"]:::central
  b["Reserve target"]:::cell
  c["Prepare shadow instance"]:::cell
  d["Pre-copy · source running"]:::host
  e["Quiesce source · final state<br/>Durable no-resume gate"]:::warn
  f["COMMIT: compare-and-swap owner<br/>Cell epoch 3 → 4"]:::warn
  g["Verify fenced network + storage<br/>Activate destination"]:::host
  h["Verify / release source / finalize"]:::cell
  x["Abort before commit only<br/>Prove old owner may resume"]:::danger
  y["Unknown result: block activation<br/>Read authoritative decision"]:::warn
  a --> b
  b --> c
  c --> d
  d --> e
  e --> f
  f --> g
  g --> h
  d -.->|"safe abort"| x
  f -.->|"ambiguous"| y
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 16. Cross-cell state machine: pre-copy and reservation precede quiesce; commit transfers ownership, then destination activation is gated on fencing and attachments.*

1. **Validate and authorize.** Verify VM identity, desired generation, source ownership, tenant intent, migration policy, CPU/machine type, runtime and device capability, network identity reachability, volume accessibility and bandwidth. Persist a migration operation and lock relevant conflicting actions.
2. **Reserve target.** Destination cell scheduler reserves the full compatible CPU/memory/device shape and temporary migration capacity using its local transactional allocator. Quota accounting treats this as transitional capacity, not a second customer VM, but resource consumption must be tracked and bounded.
3. **Prepare destination.** Target computelet prepares a shadow VM with execution disabled; stage network policy and attachment access without active duplicate bindings or conflicting writes. Establish scoped authenticated host-to-host migration channel.
4. **Pre-copy.** Source guest continues running while memory transfers. Track dirty rate, elapsed time, downtime estimate and bandwidth. Verify destination readiness before quiescing; if not converging, throttle within policy, defer or abort.
5. **Quiesce and prepare handoff.** Pause source, transfer final state, record a durable no-independent-resume gate at source and verify it is enforced across runtime/controller/host restart. Confirm final state received, destination remains non-executing, and source cannot independently resume or retain conflicting writer access. During ambiguous ownership, neither side may activate.
6. **Commit ownership.** The central authority atomically compares the VM owner, current cell epoch, operation ID and expected desired state/generation and records the destination cell, new monotonic cell epoch and durable commit decision together (one authoritative record or an equivalent storage transaction). A lost acknowledgement must be reconciled by reading this durable decision. Do not retry with a different migration ID or choose another cell.
7. **Activate destination.** Reconcile/verify the fenced storage writer transfer and interface binding switch, validate commit proof and ownership token at the target, commit the destination host allocation and then resume execution. Public VM UID, tenant identity, volume IDs and network identities remain unchanged; central status may converge asynchronously.
8. **Finalize.** Verify runtime and data paths, release source resources only after effective retirement and confirmation, clear the operation lock, publish deduplicated events. Old assignment epochs remain invalid even if the source rejoins.

This is a recoverable multi-party workflow, not an atomic transaction spanning databases, network, storage and the VMM. The authoritative commit is an exclusive ownership decision; a database CAS does not itself fence a guest or storage writer. Enforce resource and execution gates at their effective authorities. Before commit, an authorized abort may re-enable source execution only if the target has never acquired authority and its conflicting access is withdrawn; record the abort so delayed commit cannot succeed. After commit, default to forward recovery; reverting is a new coordinated move with a new epoch, never reusing the old authority.

### Network and storage transfer

```mermaid
flowchart TB
  p["Stable interface subject<br/>Provider identity and policy"]:::central
  a["Before: source active"]:::host
  b["Prepare: source active<br/>Target binding inactive"]:::warn
  c["After commit: target active<br/>Source binding retired"]:::host
  p --> a
  a -->|"Commit MigrationTarget"| b
  b -->|"Activate / verify"| c
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 17. Network cutover: preserve provider identity and transfer forwarding authority from source to prepared target.*

Preserve the provider’s stable interface identity and policy across cells. For EVPN this includes MAC and IP. For routed networks it may be a prefix. Reject a destination that cannot preserve the required semantics.

Use NetworkPlugin.Attach and NetworkRuntime.Commit in target mode to prepare, Promote to switch and Withdraw plus Detach to retire the old holder. Require expected owners, migration ID and epoch checks from [Autonomous VM recovery and fencing](failure.md#autonomous-vm-recovery-and-fencing). Lower route preference alone cannot keep a target inactive. Verify that delayed cleanup cannot affect the new holder.

```mermaid
flowchart TB
  a["Source host<br/>Current writer"]:::host
  b["Target host<br/>Prepared · no conflicting writes"]:::warn
  s["Shared storage<br/>Stable volume ID"]:::neutral
  v["Fenced attachment transfer<br/>New owner verified before resume"]:::cell
  a -->|"active"| s
  b -.->|"staged"| s
  s -->|"transfer authority"| v
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 18. Shared storage path: stage target access without conflicting writes; transfer fenced writer authority before target resumes.*

Start with shared storage: prepare the destination attachment while preventing concurrent writers, then transfer exclusive writer ownership under enforced fencing. Consider replicated storage pools or live block migration only once the shared-storage path is proven. Storage plugins should expose PrepareAttachmentTransfer, CommitAttachmentTransfer, AbortAttachmentTransfer or equivalent idempotent semantics. The same volume ID remains the user-facing identity. External authority failures may block migration even after a central commit; destination execution remains gated until prerequisites succeed.

### Failure handling and migration modes

| Interruption | Required behavior |
|---|---|
| During validation/reservation | Keep source running; release uncommitted target resources idempotently |
| During pre-copy | Source remains authoritative; continue or safely abort according to policy; do not activate target |
| After quiesce, before known commit | Pause until authoritative commit/abort is established; do not infer safety from a timeout |
| After durable commit | Recover forward at target; resume only with durable proof, completed fencing and data-path handoff |
| During cleanup | Target remains owner; retry release of old resources without touching target allocations |

```mermaid
flowchart TB
  pre["PRE-COPY (initial scope)"]:::central
  p1["Source executing<br/>Iterative memory transfer"]:::host
  p2["Quiesce / final state / commit"]:::warn
  p3["Target executing"]:::host
  post["POST-COPY (deferred)"]:::central
  q1["Source executing<br/>Initial transfer"]:::host
  q2["Target executing<br/>Remaining memory fetched from source"]:::warn
  q3["Target independent"]:::host
  pre --> p1
  p1 --> p2
  p2 --> p3
  post --> q1
  q1 --> q2
  q2 --> q3
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 19. Migration modes: pre-copy completes state transfer before target resume; post-copy temporarily depends on both endpoints. Initial release uses pre-copy.*

Initial support is pre-copy migration with compatible CPU/machine type, migratable devices, common network and shared storage. Pre-copy transfers memory while the source runs, then quiesces it for final transfer/cutover. Dirty-rate convergence and downtime policy determine whether to continue, throttle or abort. A 500 ms API policy is a requested budget, not an SLA. QEMU post-copy starts destination execution before all memory has arrived; during post-copy, loss of either endpoint can compromise the guest [14]. Exclude post-copy initially, particularly across independent cells. Cross-cell disaster recovery and cold migration are separate operations using the same ownership discipline, not synonyms for live migration.

Both local and cross-cell migrations reuse the same computelet prepare/transfer/quiesce/activate/finalize executor. Local migration authority increments the host epoch inside a cell; cross-cell migration additionally advances the centrally maintained cell epoch. Cross-cell movement is supported in consolidated and distributed multi-cell deployments without requiring migration of the cell control planes themselves.
