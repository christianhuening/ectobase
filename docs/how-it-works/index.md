---
title: "How ectobase works"
description: "One central control plane, autonomous cells, and providers for machines, disks and networks"
---

# How ectobase works

**Each Ectobase installation has one logical central control plane and one or more compute cells.** Replicas provide high availability under the same authority. Cells can span separate failure domains and share providers where their capabilities permit it. Scheduling, ownership transfer and migration stay within the installation.

Ectobase is a standalone IaaS project. Keep its `Machine`, `Volume`, runtime grants and Ectobase Runtime Interface (ERI) as the foundation. **Make each compute cell own its host changes.** Central assigns a Machine to a cell with a range of epochs. The cell places it on a host, starts it, moves it among its hosts and recovers it, also while central is away.

The central control plane owns intent, initial placement and which cell may run a Machine. The cell owns exact allocations, host choice and explicitly delegated moves within that assignment. Providers own network and storage semantics and enforce access. Hypervisors run the **computelet** without requiring Kubernetes worker membership.

**Direct cell placement.** `ComputeCell` is the unit of central compute placement, execution ownership and failure handling. Central selects a cell based on its advertised capabilities, available capacity, topology and policy. The cell independently selects a host and manages local resource allocation. Internal host groupings are implementation details of the cell unless explicitly exposed through a future capability contract. Storage and network providers retain independent identities, capabilities and failure domains.

**Keep networking independently installable.** An EVPN network, a routed prefix and a VPC port can have different schemas, lifetimes and authorization rules. The common contract covers how a Machine requests an interface, where a provider can realize it, how the host receives a device and how the provider proves that access has moved or ended.

The availability goal is that loss of management connectivity leaves running guests and established data paths intact. Recovery needs stronger evidence. A disconnected cell may move a guest only if its assignment permits the move and every required authority can prevent conflicting use. Otherwise it preserves existing work and reports the operation blocked.

## Reading the design

[The life of a Machine](lifecycle.md) traces the controllers. [The computelet and ERI](computelet.md) maps ERI and the network boundary. [Failure model, fencing and recovery](failure.md) defines the safety requirements, and [What is built, and what is not](../get-started/status.md#what-is-built-and-what-is-not) says what is built and how it is tested.

The Modular IronCore proposal (an internal design note of November 2026) supplies the split between tenant intent, resolved runtime objects and provider APIs, plus replication through a broker. Ectobase has its own API groups, ERI services and release path. Its code takes precedence for implemented behavior. It adds `Host`, separates network backend and node calls, and models migration through roles, conditions and epochs. The IronCore rollout plan and proposed IRI types are not dependencies.

| Concept in this design | Ectobase implementation |
|---|---|
| Central control plane | Aggregated API, controller manager and provider controllers. Its scheduler commits each instance to a cell by an immutable `spec.cellRef`, the authoritative cell assignment ([Autonomous VM recovery and fencing](failure.md#autonomous-vm-recovery-and-fencing)) |
| Cell | `ComputeCell` in central. In the cell: the cell-apiserver with the runtime API on its own etcd, broker, cell scheduler and cell controller manager |
| Placement unit | `ComputeCell` advertises capacity by class and network profiles, and its labels are its topology. A grouping of hosts inside a cell stays the cell's. `VolumePool` describes a storage backend, whose reachability may span cells |
| VM, flavor, instance, hypervisor | `Machine`, `MachineClass`, `MachineInstance`, `Host`. A host move creates a new execution under the same Machine UID |
| Computelet | `ectobase-computelet` driving local ERI endpoints, with network and volume plugins found by their sockets. It journals the calls whose outcome it does not know |
| Provider | Provider controller plus backend, host node agent where needed. It serves central and each cell from that one's own API |
