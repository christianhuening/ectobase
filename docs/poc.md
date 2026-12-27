# The cell PoC

Ectobase is a proof of concept. It runs the
[cell architecture](architecture.md) end to end: one central control
plane and two compute cells, with the real charts and providers (Ceph
for volumes, evpn for networks, Cloud Hypervisor for VMs). Central gives each
Machine to a cell, and the cell runs it: it starts, recovers and drains the VM by
itself, also while central is away. This page says
what works, how to run it, and what does not work yet. The
[roadmap](roadmap.md) says what comes next.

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

Live migration has scenarios of its own ([Moves](#moves)).

Central selects a `ComputeCell` by its labels,
the Machine's `cellSelector`, its grants' allowed topology, the cell's
network profiles and its capacity per class, and commits the Machine's
instance and grants to it by name and UID; the cell selects the host.

## Cell assignment and the delivery boundary

The committed `spec.cellRef` of a Machine's instance (name and UID) is
its cell assignment ([architecture, Section 7.3](architecture.md#cell-assignment)).
Central alone commits it, and nobody changes it: a move to another cell is a new
instance at a later epoch. The instance's grants follow it to the same cell. A cell
reaches in central exactly what is committed to it, reads its instances
and writes only their status, and a cell recreated under a name inherits
nothing. An assignment starts nothing by itself: with it the cell gets a range of
epochs, and makes an execution at one of them, with grants of its own, bound to a host.
What the broker delivers to a cell and reflects back is the table in
[Section 4.2](architecture.md#delivery-boundary). There is no separate
assignment resource.

## Running it

Follow the [ectobase-e2e README](https://github.com/ectobase/ectobase-e2e#readme).
It needs Linux with KVM, rootful Docker and Nix; no sudo. In short:

```
nix develop
make e2e        # make the environment, run the scenarios, remove it
make e2e-up     # make the environment and leave it running
make e2e-down   # remove it
```

A full `make e2e` takes more than half an hour; a first run also builds the
images. With `make e2e-up` you can create a Machine of your own (a Network, a Volume imported from the
guest artifact and a Machine; the README's *A Machine of your own* has
the manifests), reach its serial console, move it and power it off.

## Topology

Both cells and central run in one kind cluster, each in its own
namespace:

- **Central** (`ectobase-system`): the ectobase apiserver (all API
  groups, aggregated into the kube-apiserver), the controller manager and
  etcd. The central providers run in `ectobase-providers`.
- **cell-a** (`ectobase-cell-a`, two hosts) and **cell-b**
  (`ectobase-cell-b`, one host): each has its own cell-apiserver
  and etcd, broker, cell scheduler and cell controller manager on the
  infra node, and a computelet, the Cloud Hypervisor runtime, the krbd
  volume plugin and the evpn agent on each of its hosts.

A cell reaches central only through central's external endpoint, and a
NetworkPolicy keeps it away from the hosting Kubernetes, which stands in for separate
clusters. Only the broker reaches that, for the Secret with the cell's certificate for
central. See [Deploying ectobase](deployment.md#a-cell) for a cell's
processes and credentials.

## Provider identities

Central admits a provider's facts only from the identity an operator
registered for it ([Provider
identities](deployment.md#provider-identities)): a ServiceAccount in
`ectobase-providers`, by name and UID, named in the `spec.identityRef`
of the provider's VolumePool (Ceph) or NetworkPlugin
(`evpn.ectobase.dev`). Core's chart brings the namespace and the
providers' rights. Each provider's chart brings its
ServiceAccount and registers it with a post-install hook Job, which
makes the VolumePool or NetworkPlugin; core's central chart is installed
first. In the cells a provider is known by one
certificate of the [providers' CA](deployment.md#the-providers-ca), and serves each cell
directly. The computelets find the hosts' plugins by their sockets in
`--plugin-dir`. The Cloud Hypervisor runtime runs inside the cell, on
each host, and has no central identity.

## Moves

By default every move is offline: it stops the VM, waits until its host let go of it and
starts it on the target, in the same cell or in another one. A local disk, a Volume of
the class `local-ephemeral`, begins empty there. An explicit `Live` request is `Blocked`,
and `Auto` moves offline.

Live migration is part of the product, but experimental and not stable. An operator turns
it on in Cloud Hypervisor and in Ceph
([Live migration capabilities](deployment.md#live-migration-capabilities)). A VM
with a Ceph volume and an evpn network then moves with its memory and its address, between
two hosts of a cell or between two cells. `make e2e-live-migration` shows both with real
VMs; in two runs on 2026-12-26 the VM was down for 1.4 s within a cell, and for 1.7 s and 2.8 s between cells: there the target asks once a second whether the source let go.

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
  ([Provider readiness and placement](deployment.md#provider-readiness-and-placement)),
  and a volume provider must implement `AuthorizeHost` and return no
  credential from `Publish`. Each provider's repository says which core
  it needs.
- **A volume can stay in use after its Machine was deleted during a live move
  to another cell.** Three things have to meet: the new host is lost before the
  takeover, the Machine is deleted, and a promotion that was already on its way
  reaches the storage only after the new cell cut that host off. There are never
  two hosts that can write. The volume is free once that host is back. If it never
  comes back, an operator orders the recovery of the Machine, which is still being deleted
  ([how](operations.md#a-volume-that-its-last-host-did-not-let-go-of)).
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
  ([Uncertain operations](operations.md#uncertain-operations-and-foreign-machines)).
- **An authorized host keeps its credential.** The volume credential is
  issued only for the host an instance is bound to
  ([Host authorization](deployment.md#host-authorization)). A later
  refusal takes it out of the API, not away from a host that already used
  it: only the storage backend's exclusion does that. What Ceph does is in
  the Ceph provider's operations guide.
- **Providers of one kind can read each other's grants in central.** They share
  one ClusterRole there, so a volume provider sees the grants of other pools, and a
  network provider those of other plugins. It writes only its own, and no grant in central
  has a credential: those are in the cells, where a provider reads only its own grants.
- **Do not recreate a VolumePool that has volumes.** A volume provider does not check that
  a grant is of its pool's present registration.
- **A Machine is not always cut off from the network on its lost host.** With
  `hostFencing: NotRequired`, a lost host that still runs may use the same
  MAC and IP address as the recovered Machine. With `Required` and a provider that cannot cut
  off a host, the Machine waits for its host or for an operator
  ([Host fencing at the network](deployment.md#host-fencing-at-the-network)).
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
  ([A provider that serves cells directly](deployment.md#a-provider-that-serves-cells-directly)).
- **A cell's loss needs an operator.** Without central a cell runs, starts,
  drains and recovers what is assigned to it ([A cell's
  loss](deployment.md#a-cells-loss)), and takes nothing new. Nothing
  recovers across a cell's loss on its own: an operator confirms the
  cell's exclusion for that loss, and later readmits it ([A Lost
  cell](operations.md#a-lost-cell-confirming-exclusion-and-readmitting)).
  The confirmation is the operator's claim: nothing checks it.
