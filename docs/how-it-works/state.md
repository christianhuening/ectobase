---
title: "Who owns which state"
description: "Which API server holds what, who decides, and why each cell has its own database"
---

# Who owns which state

```mermaid
flowchart TB
  r["Central IaaS API"]:::central
  rd["IaaS etcd<br/>VM specs · owner cell"]:::neutral
  c["Cell API"]:::cell
  cd["Cell DB<br/>Host/device inventory · allocations<br/>Migration / recovery journal"]:::neutral
  h["Computelet"]:::host
  hd["Host-local durable state<br/>Assignments · runtime identity"]:::neutral
  t["Telemetry pipeline<br/>Metrics · logs"]:::neutral
  r --> rd
  r -->|"intent / lifecycle event"| c
  c --> cd
  c -->|"assign / observe"| h
  h --> hd
  h -->|"metrics"| t
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 4. State ownership: keep customer intent upstream, execution and reservation state local, telemetry outside etcd.*

A resource has one authoritative owner for each category of state. Copies are projections with explicit freshness and generation metadata, not competing sources of truth.

### Who decides

**Central decides what should exist. Cells decide how to execute what they have been delegated. Providers decide when resources can safely be reused.**

Central owns desired state. A cell may continue executing its last accepted assignments while central is unavailable. Once communication with an authoritative central is restored, the cell converges to central's desired state, and executions without a valid assignment are retired. Persistent data without a known owner is retained for explicit administrative resolution. Resource identities (an address, a host reservation, write access) are reused only after confirmed release or effective exclusion.

| Situation | Decision |
|---|---|
| Central unreachable | Preserve the existing execution |
| Central reachable, assignment valid | Continue |
| Central reachable, assignment absent or superseded | Retire the execution |
| Central restored with older data and deliberately activated | Follow the restored desired state |

Deciding to terminate a VM and confirming that its resources are safe to reuse are two steps. The first is central's; the second is the provider's, on evidence of the teardown or an exclusion at the backend.

**Which addresses are a lost host's.** Backends may exclude a lost host by its addresses, and only its cell states them. An operator therefore gives each `ComputeCell` its `hostRanges`, fixed at creation and overlapping no other cell's. Central's Fence names the addresses in the ranges of the cell that states them, less those another of its hosts that is not lost has too; what any other cell states plays no part. A range proves that an address is in the cell's administrative domain, not that the cell disclosed every address through which an old writer reaches storage. So filtered addresses alone are no exclusion: the Fence of a lost host requires one (`hostExclusionRequired`), and if the backend cannot establish it, the recovery waits until an operator confirms on that Fence that the host cannot write any more.

| State | Authoritative store | Central projection |
|---|---|---|
| Customers, organizations and quota | The layer in front of ectobase | None |
| VM spec, stable identity, desired generation | Central IaaS etcd | Native public object |
| VM-to-cell mapping, cell ownership epoch and placement decision | Central IaaS etcd | Native status/routing record |
| Machine-to-host mapping, host ownership epoch, reservations, topology, migration & recovery journal | Cell DB | Minimal status where necessary |
| Runtime state | Computelet / hypervisor; observed by cell | Lifecycle transitions only |
| Physical GPU, NUMA, PCI inventory | Cell DB | Aggregated scheduling hints |
| Port/IP and volume ownership | Network/storage authority | Reference and attachment state |
| Dynamic cell capacity | Cell inventory/allocator | Rebuildable placement cache |
| Metrics and operational logs | Telemetry/log pipeline | Read-only query if needed |

Recommended initial cell storage: etcd through standard Kubernetes API storage machinery, shared with the central IaaS store only in the compact/consolidated profiles where accepted. An HA PostgreSQL-backed allocation service may be considered later for relational inventory and transactional allocation if justified by benchmarks. It is not a drop-in replacement for Kubernetes LIST/WATCH storage semantics: any alternative must preserve the authoritative reservation, revision, concurrency and recovery contracts. SQLite or equivalent durable transactional storage is appropriate for host-local assignments. These are implementation options, not mandatory products. An HA cell DB needs local backups and tested restore procedures.

## Two API servers and a Kubernetes-style cell control plane

The [Kubernetes aggregation layer](https://kubernetes.io/docs/concepts/extend-kubernetes/api-extension/apiserver-aggregation/) proxies registered API paths through kube-apiserver. Serving only the runtime group behind that proxy still depends on the pool cluster’s Kubernetes control plane.

**Decision:** use the Kubernetes generic API server machinery (k8s.io/apiserver) for both the central aggregated iaas-apiserver and a standalone cell-apiserver. The cell server is a purpose-built API for virtual machine execution, and does not require the primary kube-apiserver for routing or online authorization. Independent cell authentication, authorization, trust roots and endpoints must remain available when central management is not. Both can run as containers on Kubernetes management infrastructure, or as independently managed services. The same binary/API contracts are used in each deployment profile.

Keep API serving and reconciliation logically separate, even where physically co-located. The API server persists resources, validates requests, applies admission and authorization, and provides resourceVersion, optimistic concurrency, status subresources, LIST/WATCH and consistent pagination. Controllers implement lifecycle logic as clients of the API, not as synchronous request handlers for long-running work.

```mermaid
flowchart TB
  ka["Kubernetes<br/>kube-apiserver"]:::central
  ca["Compute cell<br/>cell-apiserver"]:::cell
  kc["kube-scheduler<br/>kube-controller-manager"]:::central
  cc["cell-scheduler<br/>cell-controller-manager"]:::cell
  kl["kubelet<br/>Pod reconciliation"]:::central
  cl["computelet<br/>Instance reconciliation"]:::cell
  kp["CRI · CNI · CSI"]:::neutral
  cp["Runtime · Network · Storage · Device"]:::neutral
  kw["Containers"]:::host
  cw["Virtual machines"]:::host
  kc -->|"client"| ka
  cc -->|"client"| ca
  ka -->|"LIST/WATCH"| kl
  ca -->|"LIST/WATCH"| cl
  kl --> kp
  cl --> cp
  kp --> kw
  cp --> cw
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 5. Kubernetes-inspired component mapping. Schedulers and controllers, as well as node agents, are API clients.*

| Kubernetes concept | Cell equivalent |
|---|---|
| kube-apiserver | cell-apiserver |
| kube-scheduler | cell-scheduler |
| kube-controller-manager | cell-controller-manager |
| kubelet | computelet |
| Node | Host |
| Pod / PodSpec | MachineInstance / MachineInstanceSpec |
| Node Lease | Scoped Host Lease |
| CRI | Virtualization runtime interface |
| CNI / CSI | Existing network / storage gRPC plugins |
| Device plugins / DRA | Device inventory, claims and preparation |

The groups are those of [Current Ectobase resource lifecycle](lifecycle.md). A host is bound only against a reservation in its `HostAllocation`. Only the broker connects a cell with central: central reaches no cell.

```mermaid
flowchart TB
  r["iaas-apiserver<br/>Machines · Classes · Cells<br/>MachineInstances (assignments) · Grants"]:::central
  rc["Central controllers<br/>Cell assignment (instance cellRef)"]:::central
  c["cell-apiserver<br/>MachineInstances (executions) · Grants<br/>Hosts · HostAllocations · Leases"]:::cell
  cc["Cell scheduler / controllers"]:::cell
  h1["Computelet hv-01"]:::host
  h2["Computelet hv-02"]:::host
  rc -->|"client"| r
  b["Broker"]:::cell
  b -->|"client"| r
  b -->|"client"| c
  cc -->|"client"| c
  c -->|"host-scoped watch"| h1
  c -->|"host-scoped watch"| h2
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 6. Northbound customer API and standalone execution API have separate resource models and authorization scopes.*

Use familiar Kubernetes API conventions and client-go informers/work queues, but do not assume generic Kubernetes resources provide multi-object atomic allocations. Serialize the cell allocator's conflicting reservations or use an explicit transactional allocation record/authority, with durable idempotency and reconciliation of projections. If a custom cell storage layer uses multiple keys in one transaction, it must still expose correct API revisions and watchers. No host may self-schedule or create its own claims.
