---
title: "How ectobase works"
description: "Central, cells and hosts: who decides what, the course of one VM, and what happens on a failure"
---

# How ectobase works

This page is the overview: the three layers of an installation, who decides what, what happens from
the first `kubectl apply` to a running VM, and what happens when a part of it fails. Read it before
the other pages of this section. Each of them takes one part of it further.

## Three layers

An installation has one **central**, one or more **cells**, and **hosts** in each cell.

```mermaid
flowchart TB
  you["you, kubectl, your platform"]:::neutral
  subgraph central["central"]
    direction LR
    capi["ectobase API server<br/>and its etcd"]:::central
    ccm["controller manager<br/>picks the cell"]:::central
    capi --- ccm
  end
  subgraph cell["cell-a"]
    direction LR
    agent["cell agent"]:::cell
    api["cell-apiserver<br/>and its etcd"]:::cell
    ctl["cell scheduler and<br/>cell controller manager"]:::cell
    agent --- api
    api --- ctl
  end
  subgraph host["host"]
    direction LR
    let["computelet<br/>and the providers' plugins"]:::host
    vm["VMs"]:::host
    let -->|"ERI"| vm
  end
  prov["providers<br/>disks and networks"]:::neutral
  you --> central
  central ---|"the cell agent calls central"| cell
  cell ---|"the computelet calls the cell"| host
  host --- prov
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
```

*Calls go upwards: central calls no cell, and a cell calls no host. The controllers of storage and network
providers call central and every cell, which the picture leaves out.*

- **Central** is an API server that is aggregated into a Kubernetes cluster, with an etcd and
  controllers of its own. You create Machines, Volumes and networks there with `kubectl`.
- **A cell** is a group of hosts with an API server, an etcd and controllers of its own. Its API
  server stands alone: it is not part of the Kubernetes that runs its pods.
- **A host** runs VMs. Its agent, the **computelet**, does for a VM what a kubelet does for a pod. The
  host does not have to be a Kubernetes node for that, but the chart runs the computelet as a pod.
- **Providers** do the work on machines, disks and networks. Each is a program of its own behind
  [ERI](computelet.md), a gRPC contract. A storage or network provider has a controller that serves
  central and every cell, and a plugin on each host.

## Who decides what

Every question has one owner.

| Question | Who decides |
|---|---|
| What should exist, and is it on or off? | you, in central |
| Which cell runs a Machine? | central |
| Which host of the cell runs it? | the cell |
| When does it leave its host, or start again after a loss? | the cell. Central, if it goes to another cell or its cell is lost |
| May a disk or an address be used again? | its provider |

Central gives each Machine to a cell together with a range of 1000 **epochs**, which are counted
upwards. Each run of the VM takes the next one. A provider accepts a cell only within its range, and
no epoch that has ended. So the cell can start, move and recover the VM by itself, and an old run
never gets the disk back, whoever forgot about it. There is no other mode: central starts no VM
itself.

## The course of one VM

1. **You create a Machine** in central, with a class, at least one Volume and its network interfaces.
2. **Central makes an assignment** of it, a `MachineInstance`, and a grant for each volume and each
   interface. The providers say on the grants in which cells they can serve them.
3. **Central picks a cell** that has room for the class and that every grant allows. It writes the
   cell's name and UID on the assignment, and nobody changes them afterwards. The providers lend the
   cell the volumes and interfaces for its range of epochs.
4. **The cell's agent fetches** the assignment and its grants. The cell agent is the only connection
   between the two, and it always calls central.
5. **The cell makes an execution** at the first epoch, a `MachineInstance` of its own, with grants of
   its own. Its scheduler reserves room on a host and binds the execution to that.
6. **The storage provider authorizes the host** for the volume and gives the credential to that one
   host. It never reaches central.
7. **The computelet starts the VM**: it attaches the interfaces and the disks through the host's
   plugins, and has the machine runtime create the VM.
8. **The state goes back** the same way, from the host to the cell and by the cell agent to central, where
   `kubectl get machine` shows it.

[The life of a Machine](lifecycle.md) has each step with its objects and controllers.

## When something fails

A VM never stops because something above it cannot be reached.

| What fails | What runs on | What happens next |
|---|---|---|
| **a host** | the VMs on the other hosts | the cell waits until the host's Lease has run out and a grace period is over. It then has the storage and the network cut the old runs off, and starts the VMs on other hosts |
| **the connection of a host** | its VMs, until they are cut off | the same: nobody can tell a silent host from a dead one |
| **the computelet**, or its connection for a short time | all VMs of the host | it finds the VMs again when it is back |
| **central** | everything. The cells still start, move and recover their VMs | no new Machine gets a cell until central is back |
| **a cell's control plane** | its VMs | nothing of the cell is recovered or moved meanwhile. Central declares the cell lost after a time, and an operator decides what then happens |
| **a provider** | VMs that already have its disk or interface | what needs the provider waits, and says for what |

The rule behind it: **a VM starts elsewhere only once its old host has let go of it, or has been cut
off from its disks and its network.** If nobody can prove that, the VM waits, and its conditions say
why. [Failure, fencing and recovery](failure.md) explains how that is held.

## From the word to the object

| Word | Object or program |
|---|---|
| VM | `Machine` in central. Its UID stays the same through every move |
| size of a VM | `MachineClass` |
| disk | `Volume`, of a `VolumeClass`, in a `VolumePool` |
| network | an object of the network provider, which a Machine names together with a `NetworkAttachmentClass` |
| cell | `ComputeCell` in central. In the cell: the cell-apiserver, `ectobase-cell-agent`, `ectobase-cell-scheduler` and `ectobase-cell-controller-manager` |
| host | `Host` in the cell. Central has no object for a host |
| assignment to a cell | `MachineInstance` with the role `Assignment`, in central, and its copy in the cell |
| one run of a VM | `MachineInstance` with the role `Execution`, in the cell only |
| right to a disk or an interface | the grants `VolumeAttachment` and `NetworkAttachment` |
| room on a host | an entry in the host's `HostAllocation`, in the cell |
| order to cut an old run off | `Fence`, in the cell or in central |
| storage or network provider | registered as `VolumePool` or `NetworkPlugin` |

## Read on

| Question | Page |
|---|---|
| Why is it built this way, and what else was considered? | [Goals and alternatives](goals.md) |
| What runs where, and what can share a cluster? | [Central, cells and hosts](topology.md) |
| Where is each piece of state, and who may write it? | [Who owns which state](state.md) |
| What do the processes of a cell do? | [A cell and its processes](cell.md) |
| How is a cell or a host chosen? | [Placement](placement.md) |
| What does a host do, and what is ERI? | [The computelet and ERI](computelet.md) |
| What happens step by step? | [The life of a Machine](lifecycle.md) |
| How is a second writer ruled out? | [Failure, fencing and recovery](failure.md) |
| How does a VM move? | [Moving a Machine](migration.md) |
| How large can it get? | [Scale](scale.md) |
| Who is trusted with what? | [Trust and security](security.md) |

What of this works today, and what is missing, is in [Status and limits](../get-started/status.md).
