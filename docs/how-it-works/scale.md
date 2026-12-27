---
title: "Scale"
description: "How an installation grows, and what limits it"
---

# Scale

A dedicated etcd isolates IaaS metadata from management Kubernetes workloads. It does not shard data: every etcd member replicates the same keyspace. More API replicas improve request serving, not consensus write capacity.

etcd documents a 2 GiB default backend quota and 8 GiB suggested maximum in typical environments [3]. Size using measured serialized object sizes and MVCC overhead, not object counts alone.

| Illustrative fleet | Result |
|---|---:|
| Hypervisors | 10,000 |
| VMs/host | 50 |
| Total VMs | 500,000 |
| 4 KiB live metadata/VM | 1.91 GiB raw |
| Per-VM status update every minute | 8,333 writes/s |
| Per-VM status update every hour | 139 writes/s |
| 30-second heartbeat from each host | 333 reports/s before aggregation |

These are arithmetic examples, not measured throughput. Raw live size excludes historical revisions, associated objects, serialization overhead and fragmentation. Workload transitions can be bursty; measure p99 latency under churn, watches and reconnect storms.

For 100 cells with 10 hardware classes each, the placement cache needs roughly 1,000 summaries instead of real-time records for every host/device. Central public VM metadata still scales with number of VMs; it is not eliminated by cells.

## Partitioning sequence

```mermaid
flowchart TB
  api["One central API<br/>Replicated frontends"]:::central
  dir["Project routing"]:::central
  d1["Project shard A"]:::neutral
  d2["Project shard B"]:::neutral
  p["Central placement and ownership controllers"]:::central
  a["Cell A<br/>Local store"]:::cell
  b["Cell B<br/>Local store"]:::cell
  api --> dir
  dir --> d1
  dir --> d2
  p -->|"read intent / commit decisions"| api
  p -->|"assign / report"| a
  p -->|"assign / report"| b
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 20. Optional project sharding behind one central API. A Machine stays on its project shard when it moves between cells.*

1. Start with one dedicated IaaS etcd. Keep objects small, publish status on transitions and store telemetry separately. Compact installations can share the backend with a cell through a separate keyspace.
2. Scale API replicas and controller workers behind the same endpoint. Keep a single authoritative writer for each placement decision.
3. Separate storage by API resource type when measurements justify it [4]. Preserve atomicity for records that must commit together.
4. If one store becomes a bottleneck, route namespaces or projects to stable shards. Maintain an authoritative directory and per-shard controllers and watch caches. Keep each Machine’s ownership decision on its authoritative shard.

Independent revision streams complicate Kubernetes LIST/WATCH continuation and resourceVersion semantics [5]. An opaque composite token alone cannot guarantee a consistent snapshot across shards. Scope requests to a project or shard and expose an eventually consistent administrative index with explicit freshness and completeness indicators.

API replicas and controller workers should be horizontally scalable where ownership permits. Partition controller work by tenant/shard or cell and use single ownership for conflicting reconciliation. Paginate large lists, bound watch buffers and apply admission rate limiting and backpressure. Keep API availability separate from VM availability.
