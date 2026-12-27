---
title: "Central, cells and hosts"
description: "What runs where, and how an installation grows from one cluster to many cells"
---

# Central, cells and hosts

```mermaid
flowchart TB
  client["Tenants · operators"]:::neutral
  r["Central Kubernetes management cluster<br/>kube-apiserver → core etcd"]:::central
  api["iaas-apiserver<br/>Central scheduler and controllers"]:::central
  db["Dedicated IaaS etcd"]:::neutral
  a["Cell A · cell-apiserver<br/>Scheduler · controllers · local DB"]:::cell
  b["Cell B · cell-apiserver<br/>Scheduler · controllers · local DB"]:::cell
  ah["Computelets<br/>Hypervisors + VMs"]:::host
  bh["Computelets<br/>Hypervisors + VMs"]:::host
  fabric["Independent network / storage data paths"]:::neutral
  client -->|"public API"| r
  r -->|"aggregation"| api
  api --> db
  api -->|"assign / report"| a
  api -->|"assign / report"| b
  a -->|"scoped API"| ah
  b -->|"scoped API"| bh
  ah --> fabric
  bh --> fabric
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 2. Logical architecture in the distributed deployment. Upstream management traffic is separate from network and storage data paths.*

Arrows are logical interfaces, not required bidirectional transport connections. Host agents initiate authenticated, scoped sessions to their owning cell. Cells publish summaries upstream. Each cell has its own logical durable state and deployment ownership. The distributed profile shown here also has an independent physical store and management availability boundary; the compact and consolidated profiles may share these physical dependencies.

## Central management

The central control plane owns the product catalog, policy, resource intent and placement across cells. A Kubernetes management cluster hosts the aggregated IaaS API and controllers. The installer provisions the dedicated IaaS etcd. Aggregation and delegated authorization can depend on the management kube-apiserver, so computelets connect to their cell API.

### Customers are in front of ectobase

Ectobase is an internal IaaS API without a user interface. Customers do not log in to it. A layer in front of it, such as an API gateway, a product's own API or a system like kcp, knows the customers and their organizations, decides what each may see, do and use up, and calls central for them. No customer reaches a cell or a host.

The boundary between tenants is the namespace, and ectobase keeps it:

- **The layer in front maps** each customer to namespaces of their own, one or several. Two customers never share one: a Machine may use every Volume and network of its namespace.
- **No reference of a Machine or Volume leaves its namespace.** A Machine names Volumes, networks and other provider objects of its own namespace only, and a Volume the pull Secret of its own. The API has no field for another namespace. Providers must look a reference up in the namespace of the grant or Volume that has it.
- **A provider may join tenants, if both agree.** A dataplane can offer, for example, peering between networks of two namespaces, once an object in each of them declares it. One side alone must never be enough. These are the provider's own objects and its own check. Core does not know of it: a Machine still names a network of its own namespace.
- **Equal names do not meet.** Outside of the API, at a backend or on a host, things are named after UIDs.
- **Access** is by RBAC in central. The layer in front can use one identity for each tenant, with a role in its namespaces alone. A mistake there then stays inside one tenant.
- **Not bounded by a namespace:** how much of the cells and pools a tenant uses up, and what all tenants share, such as classes and the hosts.
- **"Tenant"** in these documents is whoever has a role for Machines, Volumes and networks in a namespace.

### Cell registration and trust

The broker verifies the configured central endpoint against its trusted CA. The installer designates a central `ComputeCell` for each cell. The cell persists the designated ComputeCell name and UID in a local `CellIdentity`. Central registration records the local object’s UID by compare-and-swap, for the cell whose certificate names the ComputeCell’s UID. The broker verifies both directions before synchronizing. A name match alone cannot authorize adoption after recreation. A mismatch blocks synchronization and new authority grants pending operator resolution.

This registration needs no parent identity object. A snapshot can preserve all the recorded UIDs. Before restoring execution authority after a rollback or clone, operators must exclude competing writers and reconcile assignments with surviving cells and providers.

## Compute cell

A cell-apiserver, cell-scheduler and cell-controller-manager with a scoped durable allocation store, assignment reconciler, host registry, operation journal, migration controller, HA recovery controller, host health controller and fencing integration. A cell can use Kubernetes internally for management processes or run directly as services. Local reconciliation must remain safe when the central API is unreachable. New execution requires fresh authority until explicit offline delegation is available. Continued cell coordination during a central infrastructure outage additionally requires independently available cell services, store and dependencies; co-located installations do not promise that property.

An initial cell size of 100–500 hypervisors is a hypothesis; use failure-domain constraints, measured provisioning rate, reservation latency, recovery time and capacity fragmentation to determine actual limits. A large availability zone may contain many cells. Design cell boundaries around shared storage accessibility, network reachability, compatible hardware, independent fencing and failure detection, reserved recovery capacity and independent management availability, not around an arbitrary host count.

## Hypervisor appliance

Minimal, preferably immutable Linux with KVM and Cloud Hypervisor or another compatible VMM, computelet, gRPC plugins, telemetry, secured remote maintenance and image-based upgrades with rollback. QEMU processes and established devices/network/volume state must survive computelet restart. Persist accepted assignments and an operation journal locally; recover by inspecting actual runtime state rather than recreating domains.

## Deployment profiles: logical cells at every scale

**Decision:** every installation has at least one logical compute cell; every computelet attaches to a cell API, not directly to the central public Machine API. Physical co-location is an installation choice, not a second orchestration architecture. Maintain one assignment model, placement protocol, resource ownership scheme, plugin contracts and computelet implementation. Profiles are independent installation choices. In-place conversion between profiles is not a requirement; migrating a VM between eligible cells is a separate, required workload capability ([Cross-cell live migration: coordinated ownership handoff](migration.md#cross-cell-live-migration-coordinated-ownership-handoff)).

```mermaid
flowchart TB
  a["COMPACT<br/>One management cluster"]:::central
  b["CONSOLIDATED<br/>One management cluster"]:::central
  c["DISTRIBUTED<br/>Central management"]:::central
  a1["Default cell<br/>Shared IaaS etcd"]:::cell
  b1["Cells A + B<br/>Scoped stores"]:::cell
  c1["Cells A + B<br/>Independent stores"]:::cell
  ah["Computelets"]:::host
  bh["Computelets"]:::host
  ch1["Computelets"]:::host
  a -->|"co-located"| a1
  b -->|"co-located"| b1
  c -->|"independent"| c1
  a1 --> ah
  b1 --> bh
  c1 --> ch1
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 3. Deployment profiles share one logical cell model. Compact and consolidated profiles trade physical isolation for operational simplicity; moving between profiles is not required.*

| Property | Compact | Consolidated multi-cell | Distributed |
|---|---|---|---|
| Management infrastructure | One Kubernetes cluster | One Kubernetes cluster | Independent cell services / management environments |
| Cells | One default logical cell | Multiple logical cells | Multiple independently operated cells |
| Cell storage | Shared IaaS etcd, scoped keyspace; dedicated optional | Scoped stores or dedicated DBs | Independent HA allocation DB per cell |
| Operational burden | Low | Medium | Higher |
| Cell-service failure isolation | Limited; process-level separation possible | Partial; separate services share common dependencies | Strong when dependencies are genuinely independent |
| Existing VMs survive total central outage | Yes, if runtime and data paths remain healthy | Same | Same |
| Cell-local HA/migration during total central outage | No if embedded controller or store is down | No for affected co-located cells | Yes, subject to healthy local services, policy and dependencies |
| Cross-cell VM migration | Not applicable with only one cell | Coordinated between cells | Coordinated between cells |

### Compact profile

Use one management Kubernetes cluster containing the IaaS extension API and a default cell service. Enable local scheduling, device allocation, HA/migration controllers and capacity reporting even if there is only one cell. The computelet uses the same scoped cell endpoint as in a distributed deployment. The public Kubernetes API aggregation layer is not the host assignment transport.

Keep central and cell components as separate deployable binaries or service deployments, installed with one chart or equivalent installation bundle. This is preferred to a modular monolith, though separate logical interfaces may also run in a common process for non-production development. Separate processes support independent health checks, resource limits and upgrades, but not independent infrastructure availability.

```yaml
# Proposed resource, not served today
apiVersion: compute.ectobase.dev/v1alpha1
kind: ComputeCell
metadata:
  name: default
spec:
  deployment:
    mode: Embedded
  availabilityZone: az-1
  scheduling:
    enabled: true
```

Example bootstrap configuration shared by every profile:

```yaml
hostID: hv-001
cell:
  id: default
  endpoint: https://cell.compute.internal:8443
runtime:
  driver: libvirt
plugins:
  network: unix:///run/network-plugin.sock
  storage: unix:///run/storage-plugin.sock
  devices: unix:///run/device-plugin.sock
```

The example is illustrative, not a finalized API schema. A host in a distributed installation uses a different cell identity and endpoint, not a different programming model. Production enrollment must authenticate the host, bind it to exactly one authorized cell and establish scoped credentials.

### Consolidated profile

Deploy multiple logical cell controllers in the central management cluster with independent hosts and allocation ownership. Separate namespaces, credentials, controller leaders, resource limits, rate limits and data keyspaces or databases. This enables independent placement, workload movement between cells and local maintenance without duplicating full management clusters. It does not isolate a total Kubernetes cluster failure, shared-store quorum failure, shared network outage or shared operational error.

### Distributed profile

Deploy cell services and durable allocation state separately from central management, with independent fencing, network/storage control availability and sufficient compatible reserve. This profile is required for the proposed 24-hour offline cell HA/migration acceptance target, whereas compact/consolidated profiles explicitly promise runtime continuity rather than guaranteed local coordination during a complete shared management outage. Separately deployable services alone do not prove physical isolation; validate the real dependency graph.

### Profile selection

| Example installation | Illustrative hosts | Starting profile |
|---|---:|---|
| Lab/development | 1–3 | Compact (non-HA acceptable) |
| Small private cloud | 3–20 | Compact |
| Enterprise installation | 20–100 | Compact or consolidated |
| Multi-site installation | 100–500 | Consolidated or distributed |
| Large provider | 500+ | Distributed |

Ranges are overlapping heuristics, not limits. Availability objectives and real infrastructure failure domains outrank host count. A five-host environment with stringent availability may need an independent cell; a larger installation may accept co-location. A single physical host cannot provide recoverability to a second host without an eligible destination.

### Storage configuration and isolation

In compact mode, central and cell stores may use separate scoped keyspaces (for example /central/ and /cells/default/) within the dedicated IaaS etcd, rather than requiring another database cluster. Maintain separate credentials, ownership, retention and resource accounting where possible. If using a shared PostgreSQL service, use isolated databases/schemas and scoped roles as appropriate; it remains a common infrastructure failure domain.

The cell storage contract must support atomic local resource reservation, optimistic concurrency/ownership checking, durable operation journaling and safe leadership. Central storage and cell storage must not rely on an atomic cross-authority transaction simply because they happen to share the same backend. Use the same idempotent reservation/commit protocol and explicit consistency boundaries across all profiles. Quorum or capacity loss in a shared store freezes affected cell allocation while committed VMs keep executing. Running workloads and attachments are not subject to database heartbeat expiry.

### Installation versus VM mobility

The installation selects its deployment profile; no in-place profile transition, cell-controller relocation tool or cell database conversion workflow is required. This does not limit customer workload migration. In consolidated and distributed multi-cell installations, the central coordinator must support VM movement between compatible cells using the same stable public VM UID, explicit cell ownership transfer, destination reservations, network/storage handoff, and failure-safe migration protocol defined in [Per-VM policy and cross-cell escalation](failure.md#per-vm-policy-and-cross-cell-escalation). A single-cell installation supports local VM movement and recovery; cross-cell migration requires another eligible cell.
