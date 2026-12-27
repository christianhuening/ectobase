---
title: "The life of a Machine"
description: "From the first Machine to a running VM: assignment, delivery, boot, changes and loss"
---

# The life of a Machine

This section describes the code. Central places directly on a `ComputeCell`: instances and grants carry `spec.cellRef` (name and UID). Each cell runs a standalone cell-apiserver with the runtime group, its own etcd, a broker, a cell scheduler and a cell controller manager; hypervisors run the computelet against it. Central reaches no cell, and a cell reaches central only through its broker, authenticated with the cell's certificate (`ectobase:cell:<cell>:<UID>:<number>`), which the broker keeps and renews.

The [deployment chart](../operate/index.md) serves all groups centrally through Kubernetes aggregation, and `runtime` in a cell through the standalone cell-apiserver. The chart defaults to single-member etcd. Keep the following writer boundaries.

| API at `v1alpha1` | Objects and responsibility |
|---|---|
| [compute.ectobase.dev](https://github.com/ectobase/ectobase/blob/main/api/compute/v1alpha1) | Tenant `Machine` selects a `MachineClass` and optionally restricts cells (`cellSelector`). With `evictionStrategy: External` no planned drain moves it: its own controller replaces it (`EvictionRequested`). The class sets resources and migration modes. An operator registers each `ComputeCell` (lifecycle, revocation, labels as its topology). Its broker writes the cell's registration, health, host incarnations, capacity per class and network profiles, and renews the cell's heartbeat Lease; central writes `Lost`, the other central conditions and `status.providers` |
| [storage.ectobase.dev](https://github.com/ectobase/ectobase/blob/main/api/storage/v1alpha1) | `Volume` selects a `VolumeClass`. Volume scheduler places it on a `VolumePool`. The volume provider, by its registered identity, reports reachability, capacity, handle and provisioning progress. The instance controller writes which Machine has the Volume (`status.holder`), one at a time, and counts its epochs. The lifecycle controller says on it if its last writes may be missing (`LastWritesMissing`) |
| [networking.ectobase.dev](https://github.com/ectobase/ectobase/blob/main/api/networking/v1alpha1) | An operator registers a network provider as a `NetworkPlugin`, whose capabilities and `Ready` the provider writes, and offers it to Machines through a `NetworkAttachmentClass` ([Independent network APIs](computelet.md#independent-network-apis)) |
| [runtime.ectobase.dev](https://github.com/ectobase/ectobase/blob/main/api/runtime/v1alpha1) centrally | The instance controller expands a Machine at its epoch into a `MachineInstance` and its `NetworkAttachment` and `VolumeAttachment` grants. The central scheduler commits the instance to a cell (`spec.cellRef`, set once), and its grants follow (admission `GrantAssignment`). The lifecycle controller coordinates `Fence`, recovery, migration and every epoch advance. Providers report grant and enforcement status under their registered identity (admission `ProviderWrites`). Central serves no `Host`, `HostAllocation`, `CellIdentity` or `CellConfiguration` |
| Same runtime group in the cell | The broker delivers copies of the cell's assignments with their grants, and of the places it holds for a move. The cell takes nothing else from it: whatever runs there, the cell made itself. The cell controller manager makes the executions of an assignment, their grants and their Fences. The computelet registers its `Host`. The cell scheduler binds `spec.hostRef` against a reservation in the host's `HostAllocation`. The computelet reports execution and network binding. Host Leases drive local loss detection. No Machine exists in a cell |
| Provider API groups | Each provider serves and reconciles its own resources. Only the provider interprets its object references and parameters |

## Cell assignment and authority

[Autonomous VM recovery and fencing](failure.md#autonomous-vm-recovery-and-fencing) states the assignment contract. In the code, each concern has its own record, and none implies another:

| Concern | Record | Writer |
|---|---|---|
| Desired configuration | `Machine.spec` | Tenant |
| Epoch | `Machine.status.epoch` | Instance controller (first), then the central lifecycle controller |
| Cell assignment | `MachineInstance.spec.cellRef` (name and UID), set once | Central scheduler |
| Role | `MachineInstance.spec.role` (in central `Assignment` and, for the place that a Machine moves to, `Reservation`; in the cell `Execution` and `MigrationTarget`) | Central's instance controller; the cell's lifecycle controller |
| Host binding | `spec.hostRef` of the execution; `status.hostBinding`, with a revision, on its grants. Both are in the cell alone | Cell scheduler; the cell's lifecycle controller records it on the grants |
| Host authorization | `VolumeAttachment.status.authorization` on the execution's grant, for one revision of the host binding | Volume provider |
| Host capacity | `HostAllocation` in the cell | The cell scheduler's reservations and the host's reports, under the cell-apiserver's admission |
| Storage and network access | Grants (`VolumeAttachment`, `NetworkAttachment`), provider state and Fences | Providers |

Central enforces the assignment at three layers: validation (a `cellRef` is set once and never changes, for anyone; a grant's instance is immutable), admission (a grant is assigned only to its instance's committed cell; a cell principal creates nothing and writes only the fields it reflects) and the storage boundary (a cell principal reaches an instance or grant only while its `spec.cellRef` names that cell by name and UID, and a grant's own instance is on the same cell). A move is a new instance at the next epoch, never an edit. A cell recreated under a name is another cell and inherits nothing. The assignment itself never runs: the cell makes an execution of it at one of its epochs, the cell scheduler binds that, and the computelet activates it only with every grant copy Ready at that epoch.

## Delivery boundary

The broker is the only path between a cell and central. Delivery (central to cell) and reflection (cell to central) are separate functions in [replicate.go](https://github.com/ectobase/ectobase/blob/main/internal/broker/replicate.go) and [reflect.go](https://github.com/ectobase/ectobase/blob/main/internal/broker/reflect.go), [health.go](https://github.com/ectobase/ectobase/blob/main/internal/broker/health.go) and [capacity.go](https://github.com/ectobase/ectobase/blob/main/internal/broker/capacity.go). The instance reconciler runs both for one instance in one pass, because `Delivered` and the reflected status are written in one apply. Central's storage boundary and `CellPrincipalWrites` admission hold a cell to this table whatever its broker sends.

| Resource | Central → cell | Cell → central |
|---|---|---|
| Machine | None. The instance carries its identity (`spec.machineRef`, the machine-uid label) | None |
| MachineInstance, an assignment | The committed assignment's spec and its delegation's phase, with its central UID as a label; read only to the cell | Which execution runs (its epoch and host), its state, the cell's part in a live move to another cell, that the cell gave the Machine back for want of room, the host's facts (capabilities, migration group, drain, storage addresses), and the conditions `Delivered`, `HostScheduled`, `Ready`, `LocalEpochsAvailable`, `LocalRecovery`, `StopOverdue`, `VolumesAuthorized`, `EvictionRequested` and `MigrationRequested` (`NoPlaceInCell`) |
| MachineInstance, a place held for a move | The committed instance's spec without `hostRef` | The host that holds the place, its facts, and the conditions `Delivered`, `HostScheduled`, `Ready` and `RecoveryRequested`: whether its host is lost |
| VolumeAttachment | The assignment's grant: its spec, phase and connection context, which holds no credential | The broker's finalizer, which holds the grant while the cell has its copy, and nothing of its status. Which host has the volume, its credential and what the hosts said when they let go of it stay in the cell, on the executions' grants. A volume failure shows as the instance's `Ready` reason |
| NetworkAttachment | The assignment's grant without `backendRef` and `parameters`, its phase and context | The broker's finalizer, and nothing of its status |
| ComputeCell | Its own object only, by name: its UID and registration. Lifecycle, revocation and loss reach the cell as central's refusals and as annotations on its heartbeat Lease | Registration (once), health (host counts, each report the next of its sequence), host incarnations and addresses, capacity per class and network profiles, cell-owned conditions |
| MachineClass | Read | None |
| Host | No central object | Summaries only: the ComputeCell's hosts and counts, an instance's host facts |
| HostAllocation | Cell-local | Aggregate capacity per class. A quarantined record counts its host quarantined and unschedulable |
| Journal | Cell-local (the computelet's operation journal in its Host inventory and Lease) | Its effect only: a host whose record the journal quarantines leaves the capacity and the schedulable count |
| Provider readiness | The `HostProviderStatus` reports central made for the cell's hosts, read only | None. Providers report to central under their own identity; the machine runtime's reports stay in the cell |
| Heartbeat Lease (`ectobase-cells/cell-<cell>`) | Loss marker | Renewal: its holder, time and duration, and nothing else of it |

## One boot, from intent to forwarding

This example uses an existing boot Volume, MachineClass and EVPN Network in the appropriate scopes. An image import belongs on the Volume. The first disk is the boot disk and cannot be replaced or reordered in place.

```yaml
apiVersion: compute.ectobase.dev/v1alpha1
kind: Machine
metadata: {namespace: tenant, name: web}
spec:
  machineClassRef: {name: small}
  power: "On"
  interfaces:
    - name: eth0
      attachment:
        className: evpn
        ref: {apiGroup: evpn.ectobase.dev, kind: Network, name: blue}
  volumes:
    - name: root
      volumeRef: {name: web-root}
```

```mermaid
sequenceDiagram
  participant R as Central controllers
  participant P as Provider controllers
  participant B as Broker
  participant L as Cell controllers
  participant H as Computelet
  participant E as Host ERI
  R->>P: Resolve the assignment and request its grants
  P-->>R: Constrained with eligible cells
  R->>P: Set cellRef on the assignment and its grants
  P->>P: Delegate the range of epochs to the cell
  P-->>B: Ready grants with opaque context
  B->>L: Replicate the assignment and its grants
  L->>P: Execution at the next epoch, with grants of its own in the cell
  P-->>L: Ready grants
  L->>H: Bind hostRef
  L->>P: Record the host on each grant of the execution
  P->>P: VolumeRuntime.AuthorizeHost for that host
  P-->>H: Authorization with the volume credential, in the cell
  H->>E: Stage volume and attach interface
  H->>E: CreateMachine with concrete devices
  H-->>P: Report the network binding
  P->>P: NetworkRuntime.Commit and record committedEpoch and committedBinding
  H-->>L: Report observed state
  L-->>B: Current execution on the assignment
  B-->>R: Reflect it into central
```

Arrows between reconcilers represent writes and observations through the API. Each step may retry independently. The [instance controller](https://github.com/ectobase/ectobase/blob/main/internal/controllers/instance), [scheduler](https://github.com/ectobase/ectobase/blob/main/internal/controllers/scheduler/controller.go), [broker](https://github.com/ectobase/ectobase/blob/main/internal/broker/replicate.go) and [host reconciler](https://github.com/ectobase/ectobase/blob/main/pkg/computelet) implement separate state machines.

1. A persistent Volume progresses from `Pending` through `Provisioning` to `Available` or `Failed`. Its provider can import an [OCI disk](../providers/disk-artifact.md). Expansion checks volume use and resolves the class into the instance. A Machine has at least one Volume and boots from the first. A disk on the host itself is a Volume too, of the class `local-ephemeral`, and has a grant like any other.
2. Each grant progresses from `Pending` to `Constrained` to `Ready`. Before scheduling, every grant must be at least constrained. Within one grant any allowed selector may match, with an empty list unrestricted once constrained. Across grants **all** must match the same eligible cell, together with the Machine selector and class capacity. An empty intersection leaves the attempt unscheduled.
3. Providers delegate each grant's subject to the selected cell, for the range of epochs. Delivery requires every named grant Ready, on that cell and outside deletion. The broker retains central UID labels, makes the local instance the owner of grant copies and strips network `backendRef` and `parameters`. Copies have their own Kubernetes UIDs. The cell's lifecycle controller then makes the execution and its grants, and the providers prepare these in the cell: storage publishes the volume, without a credential.
4. The [host scheduler](https://github.com/ectobase/ectobase/blob/main/internal/hostscheduler/controller.go) selects a live fitting Host for the execution. Binding is sticky except for rejection such as insufficient capacity. The volume provider then authorizes that host ([ERI today](computelet.md#eri-today)). The computelet waits for the execution's grants and the authorization, prepares devices, realizes the guest and reports observations. The network provider commits once the execution's grant shows the plugin's binding and the committed host.
5. The [status projection](https://github.com/ectobase/ectobase/blob/main/internal/controllers/instance/status.go) follows the current epoch only. Machine and instance states are `Pending`, `Running`, `Stopped`, `Paused` and `Terminated`. `Paused` is a guest that stands still since a live migration failed ([operations](../operate/machines.md#a-machine-that-is-paused)). Desired power is `On` or `Off`. Scheduling, delivery, host binding, recovery and migration use separate conditions. `Terminated` can trigger recovery. It is not a request to delete tenant resources.

**Three different observations matter for web.** A Ready grant permits delivery. A Running instance tells us the VMM started. A matching binding epoch and `committedEpoch` show that the network backend accepted this attachment. A missing commit can therefore leave a running VM without connectivity. Retry the same binding and surface the failure. Do not start a second VM. The Machine's `NetworkReady` reports only what is wrong (`ClassNotFound`, `NoProvider`, `ProviderUnavailable`, `BindingConflict`) and is absent otherwise. Add a positive, generation-aware connectivity condition for providers that can verify forwarding, distinguishing backend acceptance from data-plane convergence.

## Changes, loss and handoff today

| Trigger | Reconciliation and durable boundary |
|---|---|
| Power or device edit | Reconcile the current instance and named grants. A guest that runs loses a data disk only when its instance no longer names it, never because a grant is being deleted: hot-unplug the disk, then release its access. Power off waits for no grant, and a stopped machine's disks are released as their grants go. Preserve the boot disk. A host that answers another network binding than the one it reported at this epoch asks for recovery (`BindingChanged`); the backend keeps the first |
| Delete | Finalizers and broker holds retain grants during teardown. Remove guest use, detach or unstage locally, withdraw or unpublish at the backend and release provider state. The Machine stays until its hosts let go. If the holder cannot be reached, require applicable fencing before releasing protected resources. A referenced user Volume or Network has its own lifecycle |
| Lease expires | Pool health passes through a frozen interval before `Lost`. Host watch can request recovery on host loss. Expiry conveys uncertainty, so the epoch is cut off before the Machine starts elsewhere, by itself |
| Recovery | Whoever ends the epoch, the cell or central, names the required enforcers and the subjects in a Fence. Each enforcer reports `Enforced` or `Failed`; a provider that cannot exclude a lost host reports `Failed` until an operator confirms that the host is off, a network provider only where the class requires it ([Independent network APIs](computelet.md#independent-network-apis)). The next epoch starts only once it is `Complete`. The Fence stays until each enforcer says that nothing of it stands at its backend: whoever made it says in `HostHealthy` whether the host let go, and in `Lifted` what is left ([A Fence that stays](../operate/fences.md#a-fence-that-stays)). A lost host, a VM that terminated and a changed binding are the cell's to recover. A lost cell, and an operator's order to recover, are central's: its Fence ends the cell's whole range. An epoch whose host is alive is released instead of fenced. If that host lets go of a volume and does not know whether every write arrived, whoever ends the epoch, central or the Machine's cell, fences it (`ReleaseUnsure`). If it does not let go in time (10 minutes, `--release-timeout`), the cell does the same. A returning host must reconcile stale holders before reuse |
| Live migration | Manual request or drain starts `Preparing` with an instance that only holds a place (`spec.reservation`): a `MigrationTarget` inside the cell, a `Reservation` in another one. The target gets its grants once the place has a host. Require compatible migration group and dual-hold support. Hand the endpoint to the source in `Migrating`. Source success leads to `SwitchingOver` and a guarded Machine epoch advance. Reconcile target role, grant promotion and source retirement |
| Failed attempt | `RollingBack` reconciles cancellation and target release while rollback is safe. Ambiguous handoff requires positive evidence. `NextEpoch` exceeds both the current epoch and `lastAttemptEpoch`, so retries skip burned targets |
| Offline migration | `Preparing` finds a place first, with an instance of the next epoch that only holds it and has no grants; without one the source is not touched. `Stopping` waits for the guest as long as that needs, and can be taken back. Then the epoch is released, the point of no return: its instance and grants are deleted, and the epoch advances once the source's host let go of them; the next instance gets its grants then. If its host is lost in that time, the Machine is placed anew at a later epoch. A source is fenced only if its host is lost, is not sure of the last writes or has not let go in time, or by the operator's order. `Auto` can fall back to offline when allowed. A disk of the class `local-ephemeral` begins empty on the new host |

See the [lifecycle controller](https://github.com/ectobase/ectobase/blob/main/internal/controllers/lifecycle/doc.go), [migration decisions](https://github.com/ectobase/ectobase/blob/main/internal/controllers/lifecycle/migration.go) and [handoff implementation](https://github.com/ectobase/ectobase/blob/main/internal/controllers/lifecycle/attempt.go). The instance controller initializes `Machine.status.epoch`. Central lifecycle owns advances thereafter. Each one gives the cell a range of 1000 epochs, and the cell takes the Machine from one to the next of these by itself, also without central.

## Introducing reservations without a dependency cycle

This is not built: central picks a cell from the capacity that it reports, and a cell without a fitting host gives the Machine back ([Autonomy and operation authority](failure.md#autonomy-and-operation-authority)).

In [Hierarchical placement and devices](placement.md), run Reserve **after constraints and before first delivery**. Send an immutable request with class resources, topology, provider requirements and operation ID to the candidate cell over a separate reservation resource. It must be readable before Ready grants exist. Persist the chosen cell and token, prepare grants and commit the allocation only for the matching attempt. Require both committed allocation and deliverable grants before host execution. A committed allocation alone cannot start a guest. Reconcile expired holds and unwind provisional grants before another placement. Keep capacity reserved during uncertain cleanup.
