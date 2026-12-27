---
title: "Hosts and the computelet"
description: "The computelet's settings, the plugins of a host and what a VM needs before it starts"
---

# Hosts and the computelet

## The computelet

A Deployment per host of the cell ([A cell](cell.md#a-cell)), root, host network,
sharing `/run/ectobase` with the providers' per-host agents. Its
`--host-name` and `--storage-address` come from its `cell.hosts` entry (a
lost host is fenced at its storage addresses), and `--cell-kubeconfig`
names the mounted cell kubeconfig: the computelet reaches only the cell,
never the kube-apiserver of the Kubernetes the cell runs in. A Host
carries no pool or cell label: every Host of the cell is the cell's.
`computelet.priorityClassName` (empty by default) can keep the host's agent
from being evicted before the workloads it runs, e.g.
`system-node-critical`.

The ERI has no watch: the computelet observes each machine every
`--resync-interval` (10s), and a live migration's source every
`--migration-poll-interval` (500ms, at most the resync interval) while its
migration runs. The switch-over, and with it the target's route promotion,
waits for the source to report the migration Succeeded, so this interval,
not the resync, bounds how long a migrated machine's traffic still goes to
its source after the transfer: about half of it on average. Each poll is
one pass of the idempotent create sequence (`Attach`, `Stage`,
`CreateMachine`), only for the machines that migrate.

## When the machine runtime counts as down

The computelet probes the machine runtime and the plugins, much as a kubelet
probes a container. While the runtime fails, the host is not `Ready` and its
Lease is not renewed; once the Lease has run out and the grace is over, the host
is lost.

| Flag | Default | Meaning |
|---|---|---|
| `--probe-period` | `0s`: a quarter of `--lease-duration`, so 10s | how often it probes, and renews the Lease if the runtime passes |
| `--probe-timeout` | `0s`: `--probe-period`, so 10s | how long an endpoint may take to pass. The first failure makes the host not `Ready`, or the plugin not `ready` |
| `--runtime-stall-threshold` | `3` | how many `ListMachines` calls in a row must run into `--call-timeout` before the host is not `Ready` although the runtime passes the probe |

`--probe-period` and twice `--probe-timeout` must together be shorter than
`--lease-duration`, else the computelet does not start: the runtime is probed
first and then the plugins, and the Lease could run out between two renewals.

Only calls about the whole runtime count. A call about one VM that hangs holds
that VM, or closes the host for new VMs if it may bring something that the host's
record does not count ([the rule](repair-host.md#a-call-that-holds-only-its-vm)). So
if every call about a VM hangs while the probe and `ListMachines` are answered, the
host stays `Ready`, and each VM is held on its own and says so in its `Ready`
condition, unless its guest runs already. The same goes for a plugin: only its probe
says whether it is ready. The computelet works on one VM at a time, so while calls
hang, the host's other VMs wait up to `--call-timeout` for each.

## A host's plugins

The host's machine runtime has one fixed socket
(`--machine-runtime-endpoint`, a unix socket). While that runtime has
machines, the operation journal keeps its name (what it answers as
`provider`), and no other runtime takes its place: another one does not
know the machines, which does not mean that they ended. If another runtime
serves the socket, the host is not ready and names both; the computelet
calls the runtime for nothing and lets go of nothing. Serve the socket by
the first runtime again, or treat the host as lost
([Confirming that a lost host is off](remove-host.md#confirming-that-a-lost-host-is-off)).
To change a host's runtime, drain the host first.

Its network and volume plugins put theirs into `--plugin-dir`
(`/run/ectobase/plugins`), which the computelet scans at every
heartbeat: a socket says itself which plugin it is and what it serves,
so a plugin is added or removed without a change to the computelet. The
Host lists them in `status.networkPlugins` and `status.volumePlugins`.
A plugin that fails its check stays listed with `ready: false`; a
socket that never answered is not listed. The Host's conditions
`NetworkPluginsReady` and `VolumePluginsReady` say what is wrong, and
leave the Host's `Ready` alone:

| Reason | Meaning |
|---|---|
| `PluginUnavailable` | a plugin does not answer, or is not ready |
| `DuplicatePlugin` | two sockets report the same plugin name; neither is used |
| `AmbiguousDriver` | two volume plugins list the same driver; no volume of that driver is staged on the host |

## Network plugins and placement

The broker reports the cell's distinct sets of ready network plugins as
`ComputeCell.status.networkProfiles`. Central places an
instance only on a cell with a profile that realizes every interface, and
the host scheduler binds it only to a host whose ready plugins realize
every interface within their capacity (`eri.ectobase.dev/capacity`) and
serve every volume's driver. A plugin
that reports no capacity, or 0, is advertised `unlimited: true`; on the
Host and its allocation record only that marker means unlimited, and a
capacity of 0 is no slots.

Known limitations:

- Plugin capacity can be double-booked for a short time after the host
  scheduler's leader changes, the same as CPU and memory: the new leader
  does not know the bindings the old one assumed but its cache does not
  show yet.
- Central has no per-plugin capacity signal. A cell whose profiles fit can
  still have no host with room for the plugin, and the instance then
  waits there with `HostScheduled=False/NoFit`. A delegated Machine is given back,
  if the cell reaches central, which tries the next cell.
- Keep plugin attributes shared across a cell's hosts. An attribute that
  is unique per host (a host name, a serial) makes every host a profile of
  its own: the profiles no longer deduplicate and
  `ComputeCell.status.networkProfiles` grows with the cell. The profiles
  and the class capacity are aggregates: they do not prove that one host
  satisfies every requested capability at once (a reservation protocol
  would, later); the cell then reports the instance unplaced.
- An interface added to an instance that is already placed and bound is
  not checked against its host's plugins in the current epoch. Placement
  is sticky and the computelet does not hot-plug NICs, so the machine gets the
  interface at its next epoch, whose placement checks every interface.
  Hot-plug of interfaces, like that of volumes, is a follow-up.

## Host incarnations and retiring a host's credential

A host sees only the instance copies and grant copies bound to its Host's
**current incarnation** (its UID). Deleting a Host retires everything
bound to it: the computelet registers the Host again as a new incarnation,
which sees none of its predecessor's copies, and every open watch of the
host ends at the deletion. A Host that is
[deleted by force](remove-host.md#removing-a-host) counts as lost at once, and is gone only
when what it had is cut off. All of this follows then. That a Host is deleted does not say that its VMs are
off the network: an interface they held is given to nobody else before a Fence
cut it off.

The host's certificate authenticates only its name. Two machines holding
valid certificates for one name are indistinguishable to the cell. To
replace or decommission a host's machine:

1. Issue the new machine's certificate. With cert-manager, first keep the old one:
   `kubectl -n ectobase-system get secret ectobase-hypervisor-<host> -o
   jsonpath='{.data.tls\.crt}' | base64 -d > old-cert.pem`. Then `cmctl renew
   ectobase-hypervisor-<host> -n ectobase-system`, and wait until the `Certificate`
   is Ready. The certificate of the renewal before may be valid too: retire every one
   that the host's `CertificateRequest`s have in `status.certificate`, except the
   newest.
2. Retire the old one: `hack/cell-retire-credential.sh <old-cert.pem>
   "<reason>"`, as a cell admin. It creates the `RevokedHostCredential`
   named after the certificate's fingerprint, then waits until every ready
   cell-apiserver replica answers `/readyz/fence?revision=<its revision>`
   with OK. From then on every replica refuses the old certificate and has
   ended its watches.
3. Only then [delete the Host](remove-host.md#removing-a-host), which the cell refuses while
   something still depends on it. If the old machine does not come back, go on with
   [After a host is gone for good](cleanup.md#after-a-host-is-gone-for-good): another
   machine gets no VM under the old name while the old Lease is there.

A renewed certificate has another fingerprint and is unaffected. A
`RevokedHostCredential` can be deleted once its certificate has expired
(`spec.notAfter` plus the cell's clock skew bound).

## Activation needs an allocation

Each Host incarnation has a `HostAllocation` record, named after the
host, that the cell scheduler writes: the incarnation's capacity and one
entry per instance copy it bound there. The computelet makes no call that
adds consumption on the host unless the copy's entry is on the record of
its **current** incarnation, with the copy's Machine, epoch and resources
and, for an interface, its plugin. The gated calls are `CreateMachine` of
a machine the host does not have, `Attach` of a new interface, `Stage` of
a new volume, `UpdatePower` from off to on, a migration target's
`PrepareMigration`, and every `Promote`. Releases (stop, `Detach`,
`Unstage`, `DeleteMachine`), adoption of what the host already holds, and
a source's `Migrate` and `CancelMigration` are never gated.

A refused call is reported on the instance as `Ready=False`:

| Reason | Meaning | What to do |
|---|---|---|
| `AllocationMissing` | no record, a record of another incarnation, no entry, or an entry that differs | usually transient: the scheduler reserves before it binds. If it stays, see [Repairing an inconsistent host](repair-host.md#repairing-an-inconsistent-host) |
| `AllocationQuarantined` | the record has an inventory quarantine, or `restorePending` | wait for the host's inventory to clear it, or resolve what it reports ([Operating a cell](index.md)) |
| `Overcommitted` | the record is over its capacity; nothing new starts on it | free capacity, or wait for the scheduler to move instances away |
| `WaitingForAuthorization` | the volume provider has not authorized this host for a volume of the copy | usually transient, right after the bind; if it stays, the message says why, as do the Machine's `VolumesAuthorized` and `InstanceReady` ([A volume that is not authorized](volumes.md#a-volume-that-is-not-authorized)) |

An `Overcommitted` record, or an allocation quarantine whose entry
matches, still lets a committed live migration complete its promotion on
the target.

**Deleting a Host retires its allocations.** The record, and every entry
on it, belong to the deleted incarnation. The computelet registers the
Host again as a new incarnation, which starts with a new record; nothing
bound to the old incarnation is activated under the new one. A host that had VMs
and was not restarted since takes none until it is ([A host whose generation has
ended](repair-host.md#a-host-whose-generation-has-ended)).

The computelet's operation journal (`--journal-dir`, default
`/var/lib/ectobase/computelet/journal`, persistent across reboots and
initialised once by `ectobase-computelet journal init`) records each such
call before it is made, and the host's runtime inventory on
`Host.status.inventory` reports what the runtime holds. A machine
nothing on the record explains keeps the host quarantined until an operator
removes it. So does an unresolved call that may have made one, until its outcome is
known; other calls hold only their VM: see
[Uncertain operations and foreign machines](repair-host.md#uncertain-operations-and-foreign-machines).
