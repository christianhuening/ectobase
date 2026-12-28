---
title: "Placement and devices"
description: "How central picks a cell, how the cell picks a host, and how room is reserved"
---

# Placement and devices

A VM gets its place in two steps: central picks a cell, and the cell picks a host. This page says what
each of them looks at, and why no room is given away twice. You need it when you label cells, plan how
large hosts and classes should be, or wonder why a Machine went where it is.

```mermaid
flowchart TB
  m["Machine"]:::neutral
  c["central picks a cell<br/>by sums that the cells report"]:::central
  h["the cell picks a host<br/>by exact records"]:::cell
  r["an entry in the host's HostAllocation,<br/>then the binding"]:::cell
  s["the computelet starts the VM"]:::host
  g["no healthy host has room"]:::warn
  m --> c
  c -->|"assignment"| h
  h --> r
  r --> s
  h -.-> g
  g -.->|"gives it back"| c
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
```

## How central picks a cell

A cell is considered if all of this holds:

| What | Where it comes from |
|---|---|
| the cell is `Active` and not revoked, connected, trusted and not `Lost`, and says `SchedulingReady=True` | the `ComputeCell` |
| its labels match the Machine's `cellSelector` | labels that you set on the `ComputeCell` |
| every volume and interface may be used there | the topology that each provider wrote on its grant. An empty list allows every cell |
| the hosts have the network plugins that all interfaces need, together | `status.networkProfiles` |
| every provider of its volumes and interfaces serves the cell | `status.servingProviders` |
| the class is offered, and has room | the room per class that the cell reports, less what central placed there since |

Among these central decides in this order:

1. cells that did not give this Machine back before
2. the cell that already holds a place for it, for a move
3. the cell that had it before
4. the cell with the most room for the class, and among equals the first by name. This spreads Machines
   over the cells

If no cell is left, the Machine says `HostScheduled=False/Unschedulable`. The message counts what ruled
the cells out ([all reasons](../operate/providers.md#provider-readiness-and-placement)).

## How a cell picks a host

A host is considered if

- it renews its Lease, is `Ready`, and is not `Lost`, draining, being deleted or quarantined. A host that
  returned from a loss first has to let go of the VMs that were recovered elsewhere
- its CPU and memory suffice
- its ready network plugins can realize every interface, and have slots left
- it has a volume plugin for every volume
- every provider that the VM needs is ready for this host

Among these the cell takes the one that is **fullest** already, by the mean of CPU and memory, and among
equals the first by name. This fills hosts one after the other, and leaves large gaps for large VMs.

A VM stays on its host. Nothing moves it to balance the load. If the host refuses, for want of room for a
local disk for example, the cell tries the next one.

## Why no room is given away twice

What a cell reports to central is a hint. It is summed up over its hosts and may be old. So central can
choose a cell in which no single host fits, for example if every host has a little room left. The cell
then [gives the Machine back](cell.md#what-a-cell-without-room-does), and central tries another one.

The exact record is the host's `HostAllocation` in the cell. It holds the host's size and one entry for
every execution on it.

1. The scheduler writes the entry with the state `Reserved`, in one write that is refused if the record
   changed since it was read. The cell-apiserver refuses an entry that does not fit.
2. It binds the execution to the host. The entry is then `Bound`.
3. The computelet starts nothing whose entry it does not find in the record
   ([the reasons that it gives](../operate/hosts.md#activation-needs-an-allocation)).
4. The entry goes once the host let go of the execution and of its grants.

Room is never freed because somebody was silent for too long. The scheduler compares the records with what
hosts report every 10 minutes (`--allocation-sweep-period`), and quarantines a host on which the two do not
match ([Repair a host's records](../operate/repair-host.md)).

A record belongs to one registration of a host and goes with it. It has at most 512 entries and 512 KiB,
and an execution at most 16 interfaces. A Machine has at most 28 volumes and interfaces together, as each
takes a slot of the VM's one PCI bus.

## What a cell reports

The cell's agent writes to the `ComputeCell` in central:

| What | When |
|---|---|
| room for each class, network profiles, providers that serve the cell | when it changes |
| counts of hosts that are schedulable, in quarantine or draining | about every 30 seconds, and at once when it changes, but at most every 5 seconds |
| that the cell is alive: its heartbeat Lease, which is valid for 40 seconds | every 10 seconds |

Only healthy hosts count, by the same rules as for the scheduler. A cell that is not connected gets no new
Machine, and keeps what it has.

## Which resources are counted

CPU, memory and the slots of network plugins. Local disks are counted by their provider, on the host.

GPUs and other PCI devices, NUMA nodes, hugepages and pinned CPUs are not known to ectobase. You can
label a cell with special hardware and select it with `cellSelector`, but nobody counts that hardware then.
See [What is not built](../get-started/status.md#what-is-not-built).
