---
title: "Live migration"
description: "Which moves can be live, how to turn that on, and why a live move is refused"
---

# Live migration

In a live move a VM changes its host while it runs, and keeps its memory. In an offline move it is stopped
and starts again elsewhere. Every installation can move VMs offline. This page says what a live move needs,
and what you see when one is refused.

!!! warning "Live migration is experimental and off by default"
    Do not count on it as stable: no combination of providers is qualified yet
    ([Known limitations](../get-started/status.md#known-limitations)). While it is off at one of the
    providers, every move is offline: a request for `Live` is `Blocked`, and `Auto` goes offline.

## Turn it on

1. **At the storage.** For Ceph set `experimental-volume-writer-handoff: true` in the flags of the pool
   (`volumePools[].flags`).
2. **At the machine runtime.** For Cloud Hypervisor set `machineruntime.flags.disable-live-migration: false`.
   The hosts then need to reach each other at `machineruntime.migrationPort` (7461), at an address that their
   certificate `ectobase-migration-<host>` names (`migrationAddresses` in `cell.hosts`, else the storage
   addresses). The runtime advertises the node's IP.
3. **In the classes.** The MachineClass allows `Live` in `spec.migration.modes`, as one without the field
   does. The VolumeClass and the NetworkAttachmentClass have `liveMigration: true`.
4. **See that it is on.** The hosts have the label `runtime.ectobase.dev/live-migration=true`, and the pool
   has `writer-handoff` in its capabilities:

    ```sh
    kubectl --kubeconfig cell-a-admin.kubeconfig get hosts --show-labels
    kubectl --context central get volumepool ceph-a -o jsonpath='{.status.capabilities}'
    ```

Setting that label by hand does nothing: the host takes it off again if its runtime cannot migrate live.

## When a move can be live { #live-migration-capabilities }

Everything involved has to support it. The settings of an operator can only take it away, never add it:

| What has to allow it | How it says so | Who checks it |
|---|---|---|
| the MachineClass | `spec.migration.modes` has `Live`, or is not set | central |
| the machine runtime of the old and the new host | the capabilities `eri.ectobase.dev/live-migration`, `eri.ectobase.dev/migration-durable-cancellation` and `eri.ectobase.dev/migration-paused-receive`, all `"true"` | the computelet labels its Host only with all three. Central reads the label of the old host, and the cell chooses only a labelled new one. The computelet refuses the calls while its runtime lacks one |
| both hosts together | the same `eri.ectobase.dev/migration-group` | the cell scheduler |
| the CAs on the hosts | each host has [the newest ones](#the-cas-that-the-hosts-need) | the cell |
| the storage of every volume | `eri.ectobase.dev/volume-writer-handoff: "true"`, which shows as `writer-handoff` in `VolumePool.status.capabilities` | the volume provider sets `status.liveMigration` of each grant to that and the `liveMigration` of the VolumeClass. `status.liveMigrationRefusal` says what is missing: `ClassDisallows`, `ProviderLacksWriterHandoff` or `PoolUnknown` |
| the network of every interface | the provider's answer for the grant | the grant's `status.liveMigration`, and the `liveMigration` of the NetworkAttachmentClass |
| the new host | it has room, plugins and drivers for the VM | the cell scheduler |

**One thing only delays a live move.** The old cell has to be `Connected` and `Trusted` in central, so that the
hosts of every cell know the CA of its hosts. Until then the Machine waits with `Migration=False`, reason
`Queued`. A move to another cell needs that once more before the guest is sent.

**The guest and the Machine need to have the same disks.** So a live move waits for a disk that was added or removed
while the VM runs. If the guest does not have a new one a minute after it was added, or the host has not let go of a
removed one after 10 seconds, that rules a live move out
([a guest and its disks do not match](volumes.md#a-volume-grant-that-was-deleted-by-hand)).

## What you see when it is not possible

| You asked for | What happens |
|---|---|
| `Live` | the move is `Blocked`, and nothing starts. The message begins with `Live was asked for, but` and names every reason, for example `volume attachment <name>: the storage provider of volume pool <pool> does not support writer handoff (eri.ectobase.dev/volume-writer-handoff); request Offline` |
| `Auto`, and the class allows `Offline` | the Machine moves offline, with `offlineReason: live refused: <reasons>` |
| `Auto`, and the class does not | the move is `Blocked` |
| `Auto`, and no other host has the migration group | if the class allows `Offline`, central looks for a place offline at once. The Machine's `status.migration.offlineReason` names the group |
| a live move that no host can receive | the target says `HostScheduled=False`, and names each host and what it lacks. The Machine's `Migration` repeats that, and the move is taken back. A request for `Live` never turns into an offline move |

**A missing group and a full host.** A cell draining a host checks the group when the scheduler finds no
place for the guest. If only the source has that group, the cell can look for an offline place immediately.
While it looks, the assignment says `LocalRecovery=False/WaitingForOfflineMove` and names the group.
If the cell has already asked central for a place, `NoPlaceInCell` stays until a host takes the VM.
If the class allows only live moves, the cell asks central for another cell and the VM runs on.

Central checks the migration groups in each cell's `status.hosts` when an automatic move gets its turn.
A host without a group reports the empty string. An omitted group is unknown. If a report is old,
incomplete or unavailable, or a peer exists but is full, the usual wait for placement still applies. These reports
can save a live attempt. The cell scheduler still checks every live target. The source keeps running until
there is a place for the VM.

[A planned move](machines.md#a-planned-move) says how to ask for a move, and what it waits for.

## The course of a live move { #live-migration-and-paused-receive }

1. The new host prepares, and its instance says `MigrationTargetReady=True`.
2. The old host sends the guest. The new one receives it **paused** (`MACHINE_STATE_PAUSED`), and says
   `MigrationTargetReady=True` with the reason `GuestReceived`.
3. The move is committed. The storage and the network then give the disks and the addresses to the new host.
4. The computelet there checks [its allocation](hosts.md#activation-needs-an-allocation), and tells the
   runtime to let the guest run (`Promote`). No other call starts a received guest: the runtime refuses it
   with `PROMOTION_REQUIRED`.

If something fails on the way:

| When | What happens |
|---|---|
| the new host fails before the move is committed: it became unfit, or lost the guest that it had received | `MigrationTargetReady=False`. If the old host says that the guest stayed, the move is taken back, and the VM runs on there. If it had already reported success, the move goes on |
| the new host loses the guest after that | the guest is never let run. The new instance asks for recovery (`RecoveryRequested=True`, reason `Terminated`, message `ExecutionStateLost`), and the VM starts anew from its disks once the host let go |
| the move failed, and the old host has the guest paused | see [A Machine that is Paused](machines.md#a-machine-that-is-paused) |

The memory survives only a transfer that succeeds. If the VM ends on the new host later, it starts anew like
any other.

## The CAs that the hosts need

The two hosts check each other's certificate against the CAs of all cells. The cell agent copies these into the
ConfigMap `ectobase-central-trust`, and each version has a number. The machine runtime says which number it
has, and the Host shows it as `status.trustNumber`.

The cell counts on a new version (`CellIdentity` `status.trustConfirmed`) once every host that can migrate
live has it, or ten minutes after it came. A host with an older one is then `Ready=False`, reason
`TrustBehind`, without the `live-migration` label. Nothing new starts there and nothing leaves it live, while
its VMs run on: [A host without the newest CAs](repair-host.md#a-host-without-the-newest-cas). A host whose
runtime cannot migrate live needs none of this.
