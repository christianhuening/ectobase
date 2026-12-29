---
title: "Scale"
description: "How an installation grows, and what limits it"
---

# Scale

You grow an installation by adding cells. This page says what that takes off central, what stays there, and which
sizes to watch. **Nothing here is measured**: the numbers are arithmetic, to help you think about a size. How large a
cell or an installation can really get is [still to be tested](../get-started/status.md#what-is-not-tested).

## What grows with what

| Part | Grows with | What you do |
|---|---|---|
| a cell: its etcd, API server and controllers | its hosts and VMs | begin another cell |
| central's etcd | all Machines, Volumes and grants of all cells | keep it on fast disks, and watch its size |
| central's API server | requests and watches | add replicas. They serve more reads. Writes still go through one etcd |
| the providers | all grants and hosts, and their own backends | see the guide of the provider |

Hosts and their heartbeats, room on hosts and single runs of VMs stay in the cells. Central gets sums from each cell,
and writes to an assignment when something about it changes. For 100 cells with 10 classes each, that is about 1000
numbers for the room, however many hosts there are.

What is not divided is the list of all Machines. There is one central with one etcd, and every member of an etcd holds
all of the data.

Central's instance controller can work on four Machines at once. A slow write for one Machine
leaves three workers for others. The queue runs only one pass at a time for the same namespace
and name, even if a new Machine has taken that name. The lifecycle controller still has one worker.

When disk changes fill a queue, a VM waiting to start can get an earlier turn. In central
this covers the first run of a Machine and the choice of cell. The cell agent delivers
the active assignment. In the cell the lifecycle controller can get an earlier turn
until the first execution starts, including when it binds the boot disk. The host
scheduler can place a pending execution and the computelet can start it.
These controllers use only their caches to choose the order. All checks before starting
still apply.

Each queue lets at most four starts pass while ordinary work waits. Then it takes one
ordinary item, so releases still make progress. Events for the same queued pass count
once. A retry alone gets no preference. The initial list and resyncs keep their lower
priority. A pass already in progress finishes first, so starting can still take longer
[while a host drains](../contribute/testing.md#start-a-vm-while-a-host-drains).

The more disks a Machine has, the more reads of central it takes to change one. The instance
controller reads up to four of its Volumes at once. It also reads up to four of the assignment's
volume grants at once, finishing all those reads before it reads the assignment again. This saves
round trips in series. It still costs one read per object. With four workers, up to 16 of these
reads can be in flight together. When allocating a new range, the controller
reads the Volume again and writes its holder and the last epoch of the range together, guarded by
its resource version.

While a provider finishes releasing a disk, the instance controller still reads the grants
before the assignment, past its cache. On an active assignment a grant waiting for its
provider does not by itself cause a second read. The controller checks again after a
change and keeps the checks before activation and moves. The disk stays with its holder
until the release finishes.

Two Machines can ask for the same free Volume. One write wins and the other Machine waits.
The holder keeps the disk even in the gap between taking the range and putting it on the
assignment's record. Only a pass for that Machine can clear the holder. A worker that still
sees the Volume under a former holder's name in its cache skips it when the live Volume or
holder differs. The change to the Volume queues the current holder too. Release still waits for
the record and attachments to go, however long that takes.

A request can take effect after its client gave up waiting. Before clearing the holder, central
marks each assignment that can still add the disk with `runtime.ectobase.dev/clearing-volume`.
This costs one write per such assignment for a release. It changes the assignment version the
record write needs. If the record arrived first, the mark fails and the holder stays. If the mark
arrived first, a late record write fails. The annotation names only the last release attempted.
Check the Volume's `status.holder` to see who has the disk.

The host still reads one grant per disk when it checks a running VM. What it can save for
an unchanged disk is the call to the volume plugin and its two journal writes. By default
[it repeats that work](computelet.md#when-it-stages-a-disk-again) after a minute. A restart
of the computelet makes all the disks due at once.

## How large the data gets

etcd has a quota of 2 GiB by default, and its documentation suggests
[at most 8 GiB](https://etcd.io/docs/v3.7/dev-guide/limit/) in a normal environment. The chart sets 2 GiB too
(`etcd.quotaBackendBytes`).

| An example | |
|---|---:|
| hosts | 10,000 |
| VMs on each | 50 |
| VMs in all | 500,000 |
| their data at 4 KiB for each VM | 1.9 GiB |
| writes, if each VM's status changes once a minute | 8,333 per second |
| writes, if it changes once an hour | 139 per second |
| heartbeats, if each host sends one every 30 seconds | 333 per second |

The 1.9 GiB leave out old revisions, the grants and other objects of each VM, and fragmentation. So the example does
not fit into the default quota. The heartbeats show why hosts report to their cell: a host renews its Lease every 10 seconds,
and none of that reaches central.

## Calls to storage at rest

For each active disk with a host that the backend authorized, its cell repeats two calls,
`Publish` and `AuthorizeHost`. At ten seconds between checks, 30,000 such disks would
cost 6,000 calls a second. The default wait is now five minutes plus up to one minute at
random. With the checks spread out and a mean wait of 330 seconds, that is about **182
calls a second** for the pair of calls across those disks.

Allow for bursts. If all those disks use one backend and it comes back after a failed
check, the cells queue all their grants for it at once. That can mean 60,000 calls for the
same disks. Changes, retries, probes of the endpoint and assessments of the hosts cost
extra. See [when the cell checks access](../operate/volumes.md#a-volume-that-is-not-authorized).

## What to watch

- the size of each etcd, and how long its commits take
- how long requests to central's API server take, above all while many VMs change
- how far the watches of the controllers lag behind, after a restart or a lost connection
- [how large a cell is](topology.md#what-runs-in-a-cell) compared with the time that you can wait for its recovery

One central cannot be split over several etcds or API servers by project today
([What is not built](../get-started/status.md#what-is-not-built)).
