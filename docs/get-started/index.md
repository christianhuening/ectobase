---
title: "What is ectobase"
description: "An infrastructure API for virtual machines across many clusters, and the five words you need to read the rest"
---

# What is ectobase

ectobase runs virtual machines on many hosts and looks after their disks and networks. You describe a
VM as a Kubernetes object. ectobase finds it a place, starts it, moves it when a host is emptied, and
starts it elsewhere when a host is lost, without ever letting two hosts write to one disk.

It is meant for platform teams: an internal API for infrastructure, with something of your own in
front of it that knows your customers. It has no user interface.

## Five words

- A **Machine** is a VM: the object that you create, and that says where the VM runs.
- A **host** is a computer that runs VMs.
- A **cell** is a group of hosts with a control plane of its own. It starts its VMs, watches its
  hosts and restarts VMs without asking anybody.
- **Central** is where you create Machines. It chooses a cell for each, and moves Machines between
  cells.
- A **provider** connects ectobase with something else: the program that runs VMs, a storage system
  or a network.

```mermaid
flowchart TB
  you["you, kubectl, your platform"]:::neutral
  central["central<br/>what should exist, and in which cell"]:::central
  a["cell-a<br/>picks hosts, starts, moves, recovers"]:::cell
  b["cell-b<br/>picks hosts, starts, moves, recovers"]:::cell
  ha["hosts with VMs"]:::host
  hb["hosts with VMs"]:::host
  you --> central
  central --> a
  central --> b
  a --> ha
  b --> hb
  ha --> p
  hb --> p
  p["disks and networks<br/>of the providers"]:::neutral
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
```

## What it is built on

- **Central decides what should exist. Cells decide how to run it. Providers decide when a disk or an
  address can safely be used again.** Each question has one owner, so a lost connection never leaves
  two parts with different answers.
- **A cell works alone.** While central is away, its VMs keep running, and it still recovers them
  from a lost host.
- **Two writers are never possible.** A VM starts elsewhere only once the old host has let go of it,
  or has been cut off from its disk and its network.
- **Providers are separate programs.** They implement [ERI](../how-it-works/computelet.md), a gRPC
  contract with a conformance suite. You can replace one without touching the rest.

## Where to go next

| You want to | Read |
|---|---|
| see it run on your own computer | [Try it](try-it.md) |
| know what works and what does not | [Status and limits](status.md) |
| understand the design | [How ectobase works](../how-it-works/index.md) |
| install it on clusters of your own | [Operate](../operate/index.md) |
| connect storage, a network or a hypervisor | [Build a provider](../providers/index.md) |
| look up a field, a flag or a call | [Reference](../reference/index.md) |
