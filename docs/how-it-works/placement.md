---
title: "Placement and devices"
description: "How central picks a cell, how the cell picks a host, and how capacity is reserved"
---

# Placement and devices

The central scheduler selects a suitable cell. The cell scheduler selects and reserves a concrete host, CPU/memory, devices and relevant locality. A capacity advertisement is a hint, not a claim.

## Resource providers and topology

Inside the cell, model each host, NUMA zone, physical accelerator, PCI device and connectivity group with inventory, capabilities, consumable quantities, allocation state, topology relationships and health. A single physical GPU cannot be independently sold as both an entire passthrough GPU and every possible MIG or vGPU profile. Represent shared parent counters and mutually exclusive partitions.

Example: two cells each have eight free H100 GPUs. If cell A has two GPUs free on each of four hosts and cell B has eight on one host, an eight-GPU VM only fits in B, assuming the other resource constraints match. Aggregate GPU count alone would select incorrectly.

```mermaid
flowchart TB
  a["Cell A · 8 free GPUs"]:::central
  b["Cell B · 8 free GPUs"]:::central
  ah["H1  ■■□□□□□□<br/>H2  ■■□□□□□□<br/>H3  ■■□□□□□□<br/>H4  ■■□□□□□□"]:::neutral
  bh["H1  ■■■■■■■■<br/>H2  □□□□□□□□<br/>H3  □□□□□□□□<br/>H4  □□□□□□□□"]:::neutral
  an["Maximum 2 GPUs per host<br/>8-GPU request: infeasible"]:::danger
  by["Maximum 8 GPUs per host<br/>8-GPU request: potential fit"]:::host
  a --> ah
  b --> bh
  ah --> an
  bh --> by
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 7. Equal aggregate capacity can hide fragmentation: only cell B has an eight-GPU allocation on a single host (filled squares = free; empty squares = unavailable).*

```mermaid
flowchart TB
  h["Hypervisor · 128 CPUs · 1 TiB"]:::central
  n0["NUMA 0<br/>64 CPUs · 512 GiB"]:::cell
  n1["NUMA 1<br/>64 CPUs · 512 GiB"]:::cell
  g0["GPU group 0<br/>GPU 0–3 · interconnect"]:::host
  g1["GPU group 1<br/>GPU 4–7 · interconnect"]:::host
  p0["RDMA / PCIe<br/>SR-IOV VFs"]:::neutral
  p1["RDMA / PCIe<br/>SR-IOV VFs"]:::neutral
  h --> n0
  h --> n1
  n0 --> g0
  n0 --> p0
  n1 --> g1
  n1 --> p1
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 8. Illustrative resource-provider tree; actual NUMA/device connectivity is discovered on each host.*

For each cell publish, by hardware class (aggregates, never a central view of the cell's internal host groupings):

- Hardware class and traits (model, memory, form factor, allocation mode, interconnect, CPU architecture, RDMA).
- Capacity, allocated, outstanding reserved, unavailable and free quantities using disjoint accounting categories.
- Topology summaries: largest free compatible group per host, histogram of available group sizes, eligible hosts.
- Estimated fit count for each supported VM flavor, evaluated independently across CPU, memory, devices and locality.

```yaml
cell: cell-07
hardwareClass: h100-sxm
epoch: 12
generation: 1842
observedAt: "2026-12-17T10:00:00Z"
validForSeconds: 30
schedulingReady: true
traits:
  gpu.model: NVIDIA-H100
  gpu.allocationMode: passthrough
  gpu.interconnect: NVLink
  network.rdma: "true"
gpu:
  capacity: 256
  allocated: 160
  reserved: 8
  unavailable: 4
  available: 84
topology:
  maxCompatibleFreeGPUsPerHost: 8
  hostsWithAtLeast: {"1": 24, "2": 18, "4": 9, "8": 2}
flavorAvailability:
  gpu.h100.1: {estimatedFitCount: 64, eligibleHosts: 24}
  gpu.h100.4: {estimatedFitCount: 10, eligibleHosts: 7}
  gpu.h100.8: {estimatedFitCount: 2, eligibleHosts: 2}
```

These flavor counts overlap; they must never be summed or independently treated as reserved capacity. The publisher excludes protected HA and migration reserves from normal allocatable capacity and flavor fit estimates (see [Failure model, fencing and recovery](failure.md)). For arbitrary VM shapes use on-demand feasibility and reservation queries. A correct cell allocator validates NUMA, interconnect, CPU pinning, memory, devices, SR-IOV and storage/network accessibility together.

## Placement policies

First apply hard constraints: availability zone, hardware model, allocation mode, flavor, tenant policy, locality, freshness, readiness and required traits. Score candidates according to bin packing, spreading, preservation of large contiguous GPU shapes, failure-domain diversity, cost and locality. Choose scoring weights through simulation and production feedback. A two-GPU VM should often consume a two-GPU free block rather than fragment an eight-GPU block.

## Reservation protocol

```mermaid
flowchart TB
  s["Cell summaries / fit counts"]:::neutral
  f["Central scheduler · filter and score"]:::central
  p["Persist operation + chosen cell"]:::central
  r["Cell: atomic resource reserve"]:::cell
  d["Central scheduler · persist decision"]:::central
  c["Cell: commit + durable assignment"]:::cell
  h["Computelet: prepare and boot"]:::host
  q["Timeout: resolve same operation<br/>Do not choose another cell blindly"]:::warn
  s --> f
  f --> p
  p -->|"Reserve"| r
  r -->|"token"| d
  d -->|"Commit"| c
  c -->|"Instance"| h
  r -.->|"unknown"| q
  c -.->|"unknown"| q
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 9. Capacity is a hint, not a reservation. The central scheduler persists attempts before RPCs; the cell owns exact allocation.*

1. Persist the placement operation ID, VM UID and desired generation in the central authority before external side effects.
2. Select a cell from fresh summaries and persist the intended attempt/cell before issuing Reserve.
3. Cell atomically reserves exact local resources, records request ID and returns a token with a limited lifetime.
4. Persist the placement decision and reservation reference before sending Commit. Commit validates identity, generation, token and expiration; persists the committed allocation and an assignment/outbox in the same local transaction or equivalent recoverable protocol.
5. Cell delivers assignment to the host. The computelet journals it, prepares dependencies, starts the VM and acknowledges observed state.
6. Reconcile outcomes and release unused holds; if an external plugin operation fails, execute idempotent compensation only for resources owned by that attempt.

Reserve, Commit, GetReservation and Release must be idempotent. Persist attempts before sending them. On timeout, query the existing attempt; do not blindly retry in another cell while a prior commit outcome is unknown. A prepared, uncommitted reservation may expire. An allocated running instance does not expire because its management session is lost. For cross-cell changes, use fencing and proof of ownership release before issuing a new active assignment.

## Capacity distribution

| Data | Mode | Initial cadence hypothesis |
|---|---|---|
| Hardware capabilities | Change event | On change |
| Cell health | Heartbeat | 5–10 s |
| Capacity summary | Batched delta | 5–15 s |
| Flavor fit | Debounced / dirty cells | 5–30 s |
| Exact feasibility | RPC on demand | During placement |
| Full summary | Periodic snapshot | Every few minutes |

Use epoch and monotonic generation, freshness deadlines and sequence tracking. Ignore stale generations; request a full snapshot on gaps. Rebuild the placement cache after restart. A disconnected cell is excluded from new placement without releasing allocations. Avoid writing every report to central etcd.
