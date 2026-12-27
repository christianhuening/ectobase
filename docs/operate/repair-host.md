---
title: "Repair a host's records"
description: "Allocation records, the sweep and a host whose records do not fit"
---

# Repair a host's records

## Allocation records and the sweep

Every Host incarnation has a `HostAllocation` record, named after the
Host. A record holds an entry for each instance copy bound to the Host,
and for each reservation not bound yet. The cell refuses a bind without a
Reserved entry, and it refuses to label a network grant copy for a host
until the owner's entry holds the interface's NIC slot.

The cell scheduler's allocation sweep checks this at the start of every
tenure and then every `--allocation-sweep-period` (10 minutes by default).
It lists the instance copies, the records, the Hosts and the network grant
copies at one etcd revision, classifies every host, and confirms each
inconsistency with uncached reads before it quarantines the record. The
scheduler places nothing in a tenure until its first sweep has completed.

| Class | Meaning | What happens |
|---|---|---|
| Consistent | the record explains every binding to the current incarnation | nothing |
| `MissingRecord` | no record, and instances are bound to the incarnation | the scheduler creates the record quarantined `MissingRecord` |
| `MissingReservation` | an instance is bound to the incarnation without an entry | the sweep quarantines the record |
| `EntryMismatch` | an entry's resources, Machine or a labelled interface's plugin differs from its bound instance's | the sweep quarantines the record |
| Retired | the record is of an earlier incarnation | the scheduler releases its entries and deletes it once none is left |

An instance bound to an earlier incarnation of the name is a lost
incarnation, not an inconsistency: the host watch asks for its recovery.

A quarantined record takes no reservation, no NIC grow and no bind, and
the broker reports nothing allocatable on its host. Running VMs keep
running, and releases go on.

Metrics:

- `ectobase_cell_snapshot_retries_total`: snapshots discarded and taken
  again (a LIST answered at another revision, a compacted revision, or a
  failed LIST). A rising count with no completed sweep means the sweep's
  snapshot cannot be taken.
- `ectobase_cell_unallocated_bindings`: bindings to a current incarnation
  without an entry, at the last complete sweep. Anything above 0 needs the
  repair below.

## Repairing an inconsistent host

Only a cell admin repairs a record. Nothing adopts a binding
automatically: an unexplained binding means a bug, an etcd restore or a
direct etcd write, and adopting it silently would hide that.

1. Inspect the record and the instances bound to the host:

   ```sh
   kubectl get hostallocation H -o yaml
   kubectl get machineinstances -A -l runtime.ectobase.dev/host=H
   ```

   `spec.quarantine.reason` and `spec.quarantine.message` name the
   inconsistency and the instances.

2. For each unexplained binding, decide:
   - **Keep it: adopt.** Add a `Bound` entry with `adopted: true` and the
     instance's demand (its UID, epoch, namespace and name, Machine UID,
     resources, and each interface on its grant copy's plugin). Capacity is
     not checked; the record may become `Overcommitted`.
   - **Remove it.** Stop the guest, then unbind or delete the copy through
     the ordinary paths.

3. For a mismatched entry, remove the entry (the cell admits the removal
   once the removal rules allow it), then adopt the instance as in step 2.

4. Clear the quarantine: remove `spec.quarantine`. The cell checks the
   whole host again and refuses while anything is still unexplained. The
   clear also needs the host's inventory to echo the quarantine's nonce, of
   the current session, and a renewal of the host's Lease after the record
   was last written. Wait for the computelet's next inventory report if the
   cell says so.

5. For `MissingRecord`, do steps 2 to 4 on the quarantined, empty record
   the scheduler created. Alternatively, create the record yourself with
   adopted entries.

The scheduler clears an allocation quarantine on its own when the
inconsistency went away without a repair (for example, the unexplained
instance was deleted), under the same checks. It never adopts, and it
never clears the quarantine of a `restorePending` record (see
[Restoring a cell's etcd](restore.md#restoring-a-cells-etcd)).

## NIC slots of interfaces added to a running instance

An interface added to a bound instance copy needs a NIC slot on its
grant's plugin in the host's record before anything consumes it. The cell
scheduler grows the instance's entry (a NIC grow; a NIC replace when the
grant's plugin changed) and only then labels the grant copy for the host,
so the computelet never sees it earlier. While the plugin has no free
slot, or the record is over its capacity in any dimension, or full, the
instance copy reports `InterfacesReserved=False` with reason `NoFit` and a
message naming the interfaces; the VM runs on without them, and the
scheduler tries again on the record's and the grants' changes and every
10 seconds. Once every interface holds a slot the condition turns True.

A removed interface is not gated. Its slot stays held until its grant copy
is gone (or no longer the instance's) and carries neither the host label
nor the computelet's finalizer; the scheduler then shrinks the entry.

## Uncertain operations and foreign machines

A host's inventory (`kubectl get host H -o yaml`, `status.inventory`)
lists what keeps its record's inventory quarantine on:

- `unresolvedOperations`: calls the computelet journalled whose effect is
  unknown, for example a `CreateMachine` whose answer was lost. Some of them
  hold [only their VM](#a-call-that-holds-only-its-vm), and the record stays
  open. Most
  resolve on their own: a create whose machine the runtime lists, a
  `Migrate` or `CancelMigration` whose attempt a machine of the call's id,
  Machine and epoch reports, in any phase, a `PrepareMigration` whose
  target reports a receive of its attempt, an `AttachVolume` whose volume
  the runtime lists on that machine and an `UpdatePower` that turned a
  machine on which it lists as on, if it is that machine's only open one (both only
  at a runtime that promises safe retry of the call), such an `UpdatePower` once a later power-off was
  answered (the same), an attachment released with the same key, and
  every migration call of a machine once its `DeleteMachine` succeeded. A
  `Promote` of a committed migration that is left open is never
  unresolved: it is repeated until it completes.
- `foreignMachines`: machines the runtime holds that no copy bound to the
  current incarnation, with an entry, explains. The computelet never stops
  or deletes them. A paused migration target that is the host's own, and
  one whose received guest is lost, are explained like any other machine.
- the `InventoryComplete` condition `False` with a journal reason
  (`JournalMissing`, `JournalMismatch`, `JournalUnreadable` or
  `JournalUnwritable`): the operation journal is not verified, so nothing
  tells which of the host's calls are uncertain. The scheduler quarantines
  the record `JournalMissing`, under a new nonce, even when it was
  cleared. The reason leaves only on a complete inventory of the current
  session that echoes that nonce, and the computelet reports one only
  once its journal is verified again. A lost journal is never replaced
  silently: the host Lease keeps naming it (`runtime.ectobase.dev/journal`)
  until a cell admin removes that annotation, after which the host's
  operator runs `ectobase-computelet journal init` and restarts the
  computelet. Before that, stop the host's machines and unmap their
  volumes: the new journal knows of no staged volume, so the computelet
  never unstages an earlier one, nor reports it released, and the storage
  provider's fence for it stands until the operator releases it there.

A quarantine of `UnresolvedOperations` alone still lets an execution
repeat an uncertain `Attach`, `Stage`, `CreateMachine`, `AttachVolume` or power-on exactly,
at an endpoint that lists it as safe to retry, while the record is not
`restorePending` and the current, complete inventory reports no foreign
machine. So it may repeat an `Attach` or a `Stage` that was answered, for an
attachment that the host has since this boot, while a call for the same VM is
uncertain: every pass begins with these, and comes to the uncertain call after
them. Any other inventory reason, `JournalMissing` included, blocks these
repeats too.

#### A call that holds only its VM

A call without an answer closes the host only if it may bring something that
the host's record does not count. The entry names the VM (`machineUID`,
`epoch`) and, for an `Attach`, the grant copy (`attachment`).

| Call without an answer | Holds | Why |
|---|---|---|
| `AttachVolume`, `UpdatePower` (power-on), `Migrate`, `CancelMigration` | its VM, while the record has that VM's entry | It acts on a machine that exists and that the record counts |
| `Stage` | its VM, the same | The volume belongs to a VM that the record counts |
| `Attach` | its VM, while the entry also counts that interface | The slot of the interface is taken already |
| `CreateMachine`, `PrepareMigration` | the host | Each makes a machine, which may be there or not |
| `Promote`, and any call whose VM has no entry any more | the host | Nothing counts what it may still bring |

Foreign machines and the journal reasons always close the host. So does a
machine runtime that does not answer at all: the host is not Ready then
([when it counts as down](hosts.md#when-the-machine-runtime-counts-as-down)).
However often a call about one VM hangs, that alone does not make the host not Ready.

A call that holds only its VM ends without an operator. The computelet repeats
it where that is safe, or finds its effect in the runtime's list. If the user
changes the VM meanwhile:

- **Power off:** the computelet sends the power-off even if the machine shows
  as off, and the VM is reported `Stopped` only after the answer. At a runtime
  that promises safe retry of `UpdatePower` this ends the open power-on: the
  runtime ignores a call with a lower generation.
- **A volume taken away:** the computelet sends `DetachVolume` even if the
  runtime does not list the volume. At a runtime that does not promise safe retry
  of `AttachVolume`, the volume stays with the VM until the VM's machine is
  deleted, since the late call may still plug it in.
- **Delete or move:** a `DeleteMachine` that was answered ends every open call
  of that machine.

At a runtime without the promise, an open power-on stays in the list until the
machine is deleted. It holds nothing but that VM. If it takes effect after the
power-off, the guest starts and the computelet powers it off again. Its volumes
are still held by this host then: they are let go only after `DeleteMachine`.

#### Resolve an entry by hand

To resolve an entry the computelet cannot:

1. Find out what the runtime holds, for example by restarting the runtime
   provider and checking that no unit or process of the machine remains.
2. Stop the computelet: the command takes the host lock.
3. Run, on the host,
   `ectobase-computelet journal resolve --entry <id> --outcome absent|present --reason "<what you checked>"`.
   It appends an audit record (you, the time, the boot); the next
   inventory lists it under `resolutions`.
4. Start the computelet.

A foreign machine is removed by its operator through the runtime, never by
the cell; the next inventory no longer lists it.

### A host whose generation has ended

A host works under a name, its generation (`status.hostGeneration`), and takes
another one whenever it restarts. Only the host itself says that this name has ended
(`status.endedHostGeneration`), and it does so after a restore of the cell's etcd: the
Host then shows an older name than the host works under. A host that was lost keeps its
name. While the name has ended, nothing new starts on the host until it has
let go of everything and taken a new one, which it does by itself. Meanwhile
it reports `Ready=False/GenerationEnded`, and the message names the machines,
the attachments and the calls of unknown outcome that it still has.

It stays so if one of them is in no instance of the cell: what the host runs may be
a newer execution than the restored cell knows. Nothing ends it by itself. Shut
down the machines that the message names, through the runtime, and restart the
host: it takes a new name at once, and releases the attachments that its journal
still has from before. If you cannot restart it, resolve the entries as above.

**A `Host` that you delete by force while its machine still runs can end up like this too.** The
computelet registers it again, but what its VMs had there stays attached to the host, and
the cell no longer knows of it. **If it had VMs, the host takes no new ones until it was
restarted.** It shows that as `Ready=False/GenerationEnded`, with what it still has in the
message, for example `1 attachments`. The old VMs are recovered on other hosts as after any
host loss. So [remove a host](remove-host.md#removing-a-host) in the order given there, or restart it afterwards.

### A host without the newest CAs

A `Host` with `Ready=False`, reason `TrustBehind`, can migrate live, but its machine runtime
does not have the CAs that the cell counts on. Its VMs run on. The message names the two
numbers. They are times (Unix seconds), so only which one is larger means something. The
host is `Ready` again by itself with the first heartbeat after its runtime has the newer
CAs. Look at:

- the ConfigMap `ectobase-central-trust` in the namespace of the cell's release: its
  `number` is the one that the runtime has to report. The kubelet updates the files in a
  pod within about a minute.
- the runtime's log. The cloud-hypervisor provider reports 0 while one of its files is
  missing or of no use, and logs which: the Secret `ectobase-migration-<host>` has to be
  there, with a certificate of the group `ectobase:migration`.
- a runtime that takes its files from somewhere else than that ConfigMap: it never gets
  newer ones. Fix that, or switch its live migration off.
