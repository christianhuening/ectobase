---
title: "Status and limits"
description: "What works today, what does not, and what is not built yet"
---

# Status and limits

## What works

The end-to-end suite, [ectobase-e2e](https://github.com/ectobase/ectobase-e2e),
is the PoC's acceptance test. Its scenarios run in order on one environment:

| Scenario | What it shows |
|---|---|
| Environment | Every host is Ready through its cell. Each cell reaches only its own cell-apiserver and central's external endpoint: not central's in-cluster Services, not the other cell, and not the Kubernetes that hosts it, where only its broker keeps the cell's certificate for central. |
| GoldenPath | A Machine with a Network, a boot Volume imported from an OCI disk artifact, DHCP, host binding and ping; its data survives a power cycle. The volume grant is authorized for the Machine's host, and neither another host nor central has its credential. |
| CellIsolation | A cell-apiserver accepts only its own cell's certificates. In central, each cell, with the certificate its broker uses, reads and writes only the objects assigned to its own cell: not another cell's grants, and no cell changes a committed assignment. |
| DrainOffline | A Machine moves offline to another host, and a drained host's cell moves a Machine offline by itself. Nobody is cut off for it. |
| OfflineMigration | A Machine gets a new place in either cell and comes back. A data volume added to a running VM is staged (not hot-plugged), is present after an offline move, and is then hot-unplugged. |
| SameHostRecovery | The VMM of a Machine is killed, and the only host that fits is the one it ran on: the host lets go of the old run, and the Machine starts there again with its data, never with two writers on the volume and without a Fence. |
| TwoNetworks | A Machine with an interface on each of two evpn Networks gets the address of each and reaches a peer over each. |
| ProviderIndependence | An outage of the Ceph or the evpn provider blocks exactly the new Machines that need it, and each says what it waits for. Running VMs notice nothing, and every blocked Machine starts once the provider is back, without an operator. |
| CentralLoss | Central as a whole is down for five minutes (its endpoint, apiserver and controller manager). The VMs keep running, a cell's broker and a computelet restart meanwhile, reconciliation resumes, nothing moves, and a power cycle completes. |
| CellRecoversAlone | Ectobase's central is away, and a host is lost. Its cell cuts the VM off and runs it on another host, with its address and data, before central is back. |
| HostLoss | A host loses its cell-apiserver (a partition): its cell fences the VM and recovers it elsewhere, and the VM left on the host is cut off. The host comes back by itself and takes Machines again. |
| CellDisconnect | An offline move across cells to cell-b, after which the moved instance and its grants are cell-b's alone and the retired ones are gone for cell-a; then cell-b is partitioned from central past its grace: it is Lost, its VM runs on, nothing recovers until an operator confirms the loss, and after a readmission central places Machines on cell-b again. |
| Cleanup | No leaked holders in central, the cells' allocation records, Ceph or the hosts. |

Live migration has scenarios of its own ([Moving a Machine](../how-it-works/migration.md)).

Central selects a `ComputeCell` by its labels,
the Machine's `cellSelector`, its grants' allowed topology, the cell's
network profiles and its capacity per class, and commits the Machine's
instance and grants to it by name and UID; the cell selects the host.

## Known limitations

- **Live migration is experimental and off by default.** No provider combination is
  qualified. A deadlock in Cloud Hypervisor's device tree locking
  (cloud-hypervisor#9463; see the provider's operations guide, *Known
  issue: the device_tree deadlock*) can hang the source VM's VMM; the
  provider only makes it rarer. Tested only in the simulator or with stand-ins, not with
  real VMs: a host or a cell that is lost during a move, and a cancellation. Not tested:
  a guest that writes memory fast.
- **Core and the providers change together.** There is no compatibility with older
  providers: a provider must serve the cells directly and implement
  `AssessHosts`, or nothing that uses it is placed
  ([Provider readiness and placement](../operate/providers.md#provider-readiness-and-placement)),
  and a volume provider must implement `AuthorizeHost` and return no
  credential from `Publish`. Each provider's repository says which core
  it needs.
- **A volume can stay in use after its Machine was deleted during a live move
  to another cell.** Three things have to meet: the new host is lost before the
  takeover, the Machine is deleted, and a promotion that was already on its way
  reaches the storage only after the new cell cut that host off. There are never
  two hosts that can write. The volume is free once that host is back. If it never
  comes back, an operator orders the recovery of the Machine, which is still being deleted
  ([how](../operate/volumes.md#a-volume-that-its-last-host-did-not-let-go-of)).
- **A refusal does not always name the provider.** When a provider answers
  but is ready for no host of a cell, central refuses the cell without
  saying which one it is.
- **Some uncertain operations need an operator.** The evpn plugin
  declares `eri.ectobase.dev/safe-retry` for `Attach`, and the plugin of
  the local ephemeral disks for `Stage`: the computelet repeats such a call if its answer
  was lost, and the answer settles it. The Cloud Hypervisor runtime and the Ceph volume
  plugin declare it for nothing: a `CreateMachine`
  without an answer keeps the host quarantined, and a power-on or an
  `AttachVolume` holds its VM, until it resolves on its own
  or an operator runs
  `ectobase-computelet journal resolve`
  ([Uncertain operations](../operate/repair-host.md#uncertain-operations-and-foreign-machines)).
- **An authorized host keeps its credential.** The volume credential is
  issued only for the host an instance is bound to
  ([Host authorization](../operate/providers.md#host-authorization)). A later
  refusal takes it out of the API, not away from a host that already used
  it: only the storage backend's exclusion does that. What Ceph does is in
  the Ceph provider's operations guide.
- **Providers of one kind can read each other's grants in central.** They share
  one ClusterRole there, so a volume provider sees the grants of other pools, and a
  network provider those of other plugins. It writes only its own, and no grant in central
  has a credential: those are in the cells, where a provider reads only its own grants.
- **Do not recreate a VolumePool that has volumes.** A volume provider does not check that
  a grant is of its pool's present registration.
- **evpn cuts a Machine's old interface off at the other hosts, not at the lost one itself.** After a
  Fence, every host that follows the fabric drops the frames of the fenced
  holder. A host that is itself cut off from its route reflectors keeps the
  state it had until it is back, and a stale route can stay at the
  reflectors for up to 30 s after a leader handover (the evpn provider's
  operations guide, *Known gaps*).
- **Core does not check a network binding against its host.** It passes the
  binding and the committed host to the network provider, and checking one
  against the other is the provider's part.
- **Cell capacity is aggregated.** A cell reports its capacity per class
  and the network profiles of its hosts as wholes: they do not prove that
  one host satisfies everything an instance asks for at once. Central can choose a cell
  without such a host. The cell then gives the Machine back, and central tries another one.
- **evpn needs the Kubernetes under central.** Its controller keeps its state there by
  default. While that cluster is away, it neither cuts an interface off nor announces one,
  so a cell cannot recover a VM with an evpn interface then
  ([A provider that serves cells directly](../operate/providers.md#a-provider-that-serves-cells-directly)).
- **A cell's loss needs an operator.** Without central a cell runs, starts,
  drains and recovers what is assigned to it ([A cell's
  loss](../operate/lost-cell.md#a-cells-loss)), and takes nothing new. Nothing
  recovers across a cell's loss on its own: an operator confirms the
  cell's exclusion for that loss, and later readmits it ([A Lost
  cell](../operate/lost-cell.md#a-lost-cell-confirming-exclusion-and-readmitting)).
  The confirmation is the operator's claim: nothing checks it.

## What is built, and what is not

| Part | Built | Not built |
|---|---|---|
| Networking (6.2) | Classes, dispatch per plugin and class-aware placement. The control plane's [test](https://github.com/ectobase/ectobase/blob/main/test/envtest/plugins_test.go) uses two plugins at once | A second network provider: evpn is the only one, the next is planned on OVN |
| Standalone cell (4.1) | A cell-apiserver with its own etcd, authentication, authorization, host-scoped watches and Leases. The computelet journals the calls whose outcome it does not know | |
| Deployment profiles (3.1) | The chart installs central and each cell as releases of their own | A profile as a resource, and tests of one profile against another |
| Allocation (5) | Reservations in the host's `HostAllocation`, under the cell-apiserver's admission. A place in another cell is held before a move. A cell without room gives the Machine back | Reserve and Commit between central and a cell. Topology, NUMA, GPUs and other device claims |
| Local lifecycle (7.1–7.4) | A cell starts, drains and recovers its Machines within its range of epochs, without central. Providers serve each cell directly and enforce the range | |
| HA capacity and policy (7.5, 7.6) | | Protected reserves, and an availability policy per VM |
| Moves between cells (7.7) | Offline, and live as an [experiment](../operate/live-migration.md) that is off by default | Migration resources of their own |
| Partitioning (8) | | More than one API shard or cell database |

### Required failure-injection tests

These run in core's test suites, in the [simulator](../providers/simulator.md) with the real control planes and simulated backends, or in the [end-to-end suite](#what-works) with real providers and VMs:

- Central is away while VMs run, and a cell recovers a VM from a lost host meanwhile (end-to-end).
- A host is partitioned from its cell, and a cell from central (end-to-end). The VM left on the host is cut off at the network and the disk.
- A provider is out, and comes back (end-to-end).
- A scheduler dies or stalls right after its reservation, and its successor goes on ([test](https://github.com/ectobase/ectobase/blob/main/test/cell/contended_test.go)).
- The cell's lifecycle controller changes its leader at any write of a live move ([test](https://github.com/ectobase/ectobase/blob/main/test/cell/lifecycle_live_test.go)).
- A source or target host, or the source cell, is lost during a live move, before and after the takeover (simulator).
- Hosts reboot, most hosts of a cell are lost at once, a cell loses its power (simulator).
- A cell's etcd is restored to an older state ([test](https://github.com/ectobase/ectobase/blob/main/test/cell/restore_test.go)), and certificates are renewed ([test](https://github.com/ectobase/ectobase/blob/main/test/cell/renewal_test.go)).

These are still missing:

- 24 hours without central, with a drain and a lost host in that time, and past the renewal of DHCP, volume sessions and credentials ([Autonomy acceptance matrix (distributed profile)](../how-it-works/failure.md#autonomy-acceptance-matrix-distributed-profile)).
- With real VMs: a host or a cell lost during a live move, a cancellation, and a guest whose memory changes too fast for the transfer to end.
- With real VMs: many hosts lost at once, all hosts of a cell booting at once, and two network providers on one host.
- A host that loses the EVPN reflectors, or Ceph itself, for longer than their grace, and comes back.
- Load on real hosts: LIST and WATCH, update bursts and hosts that reconnect all at once. Cell size and etcd headroom follow from what is measured.
- What [Hierarchical placement and devices](../how-it-works/placement.md) and [Reserve compatible HA and maintenance capacity](../how-it-works/failure.md#reserve-compatible-ha-and-maintenance-capacity) need once they are built: fragmented GPUs and CPUs, and a full recovery reserve.
