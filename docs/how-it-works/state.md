---
title: "Who owns which state"
description: "Which API server holds what, who decides, and why each cell has its own database"
---

# Who owns which state

Each piece of state in ectobase has one owner. Every other copy is a report that may be old. This page
says who decides what, where each piece is stored, and how a cell's API server compares with
Kubernetes. You need it when two places seem to disagree, and before you restore a backup.

## Who decides

**Central decides what should exist. Cells decide how to run what was given to them. Providers decide
when something can safely be used again.**

A cell goes on with its last assignments while central is away. Once it reaches central again, it
follows what central says, and ends the runs that have no assignment there. A disk that nobody knows
an owner of is kept until a person decides. An address, room on a host or the right to write is used
again only after it was let go or cut off.

| Situation | What the cell does |
|---|---|
| central cannot be reached | it goes on with what it has |
| central is reached, and has the assignment | it goes on |
| central is reached, and the assignment is gone or replaced | it ends the VM |
| central was restored from an older backup and put into service | it follows the restored state ([before you do that](../operate/restore.md#restoring-centrals-database)) |

"Gone" means that a direct read of central says so. An answer from a cache, or none, ends nothing.

To end a VM and to say that its disk is free are two steps. The first is central's or the cell's. The
second is the provider's, which goes by the host's word that it let go, or by its own cut.

## Where each piece of state is stored

| State | Stored in | What others see of it |
|---|---|---|
| customers, organizations, quotas | the layer in front of ectobase | nothing |
| what a VM should be, its identity | central's etcd | the assignment's copy in the cell |
| which cell has a Machine, and with which range of epochs | central's etcd | the same |
| which epoch runs, and on which host | the cell's etcd | a summary on the assignment in central |
| hosts, their size, plugins and free room | the cell's etcd | sums in central, for each class |
| who holds a disk or an interface, and at which epoch | the provider's backend | the state of the grants |
| the credential of a volume | the cell's etcd, on the grant of the run | the host that has the VM, never central |
| what a VM does right now | the machine runtime on the host | its last state, in the cell and in central |
| calls of the computelet whose outcome is open | the journal on the host's disk | a summary in the `Host` and its Lease |
| metrics and logs | your monitoring | nothing |

```mermaid
flowchart TB
  c["central's etcd<br/>what should exist · which cell"]:::central
  l["the cell's etcd<br/>runs · hosts · room · credentials"]:::cell
  h["the host<br/>VMs · journal of calls"]:::host
  p["the backends of the providers<br/>who may write, and at which epoch"]:::neutral
  c -->|"assignments"| l
  l -->|"summaries"| c
  l -->|"runs"| h
  h -->|"observations"| l
  p --- c
  p --- l
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
```

*Assignments go down, summaries come up. The backend has the last word on a disk or an address.*

[The life of a Machine](lifecycle.md#what-crosses-between-central-and-a-cell) lists what crosses
between central and a cell, field by field.

## Why a cell has an API server of its own

An aggregated API is reached through a kube-apiserver, and is out when that is out. A cell must not
depend on such a thing: so its API server stands alone, with an endpoint, an etcd, certificates and
rules of access of its own. It asks no kube-apiserver whether a request is allowed. The pods still
need a Kubernetes to run on.

Both API servers are the same program, built on the library of the Kubernetes API server. So a cell's
API behaves as you expect: objects with `spec` and `status`, optimistic concurrency, LIST and WATCH.
`kubectl` works with a kubeconfig of the cell. Schedulers and controllers are clients of the API, as
in Kubernetes:

| In Kubernetes | In a cell |
|---|---|
| kube-apiserver | cell-apiserver |
| kube-scheduler | cell scheduler |
| kube-controller-manager | cell controller manager |
| kubelet | computelet |
| Node, and its Lease | `Host`, and its Lease |
| Pod | `MachineInstance` |
| CRI, CNI, CSI | the machine, network and volume services of ERI |

One thing is stricter than in Kubernetes. A run is bound to a host only against an entry in that host's
`HostAllocation`, one record for the whole host. The entry is written with a check of the version that
was read, so two schedulers cannot give the same room away twice. A host cannot assign itself
anything.

## Which addresses belong to a lost host

A storage may cut a lost host off by its addresses, and only the host's cell states these. A cell that
stated the address of another cell's host would cut that one off. So an operator gives each
`ComputeCell` its `hostRanges`. They are set when it is created, never change, and overlap no other
cell's.

- An address outside the ranges of its cell is never used for a cut.
- An address that another host of the cell has too, and that is not lost, is left out.
- A range proves that an address is in the cell's domain. It does not prove that the cell named every
  address of the host. So addresses alone do not count as a cut: the `Fence` of a lost host demands
  one (`hostExclusionRequired`). If the backend cannot make sure of it, the recovery waits until an
  operator [confirms on the Fence](../operate/remove-host.md#confirming-that-a-lost-host-is-off) that
  the host cannot write any more.
- A Fence names the addresses only if central knew the host, and that it was lost, when it wrote the Fence.
  The cell picks the host and reports it a moment later, or once its connection to central is back. And a
  host can be lost right after the Fence was written. Central does not add the addresses later, so the
  recovery then waits for an operator too.

This matters only for a storage that can cut off nothing smaller than a host. Ceph and the disks on the hosts
do not use the addresses.
