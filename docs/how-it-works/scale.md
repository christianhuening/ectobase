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

The more disks a Machine has, the more reads of central it takes to change one. The instance
controller reads up to four of its Volumes at once. It also reads up to four of the assignment's
volume grants at once, finishing all those reads before it reads the assignment again. This saves
round trips in series. It still costs one read per object. When allocating a new range, the controller
reads the Volume again and writes its holder and the last epoch of the range together, guarded by
its resource version.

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
