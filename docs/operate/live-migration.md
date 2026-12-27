---
title: "Live migration"
description: "Which moves can be live, and what hosts and providers need for it"
---

# Live migration

## Live migration and paused receive

A host takes part in live migration (`live-migration=true` on its Host)
only when its MachineRuntime advertises all three of
`eri.ectobase.dev/live-migration`, `migration-durable-cancellation` and
`migration-paused-receive`. Without them the host keeps offline
migration. Paused receive means that the target's runtime receives the
guest without running it: the received target reports
`MACHINE_STATE_PAUSED` and stays paused until the computelet's runtime
`Promote`, which it issues only after central committed the migration,
after the network and storage promotions, and after the allocation check
above passed on the target's current incarnation. The computelet never
sends `UpdatePower` to a received target; the runtime refuses it with
`PROMOTION_REQUIRED`. A source can be `MACHINE_STATE_PAUSED` too, after a
migration that failed: see
[A Machine that is Paused](machines.md#a-machine-that-is-paused).

The Cloud Hypervisor provider advertises all three only with live migration switched
on (`flags.disable-live-migration: false`). By default it is off.

The hosts at both ends check each other's certificate against the CAs of all cells, which
the broker copies into the ConfigMap `ectobase-central-trust`. The machine runtime names
the number of the bundle that it has, and the computelet reports it as
`Host.status.trustNumber`. The cell counts on a bundle (`CellIdentity`
`status.trustConfirmed`) once every host has it that can migrate live, or ten minutes
after it came. A host with an older one is `Ready=False`, reason `TrustBehind`, and has no
`live-migration` label: nothing new starts there and nothing leaves it live, while its VMs
run on. See
[A host without the newest CAs](repair-host.md#a-host-without-the-newest-cas). A host whose
runtime cannot migrate live needs none of this.

A target reports `MigrationTargetReady` on its instance: `True` once it is
prepared for its attempt, with the reason `GuestReceived` once it has the whole guest, `False` when its host turned ineligible before
it was prepared, or when its runtime lost the received guest (its VMM
ended). Before the move is committed, `False` rolls the attempt back on the
source's answer; a source that already reported success rolls it forward.
After the commit, a target whose received guest is lost is never
promoted: it asks for recovery (`RecoveryRequested=True`, reason
`Terminated`, message `ExecutionStateLost`), and the Machine starts anew
once the host let go of its epoch. Live migration
keeps a guest's memory only through a successful transfer; a target
whose VMM dies afterwards restarts cold.

## Live migration capabilities

Live migration is allowed only where every provider involved really
supports it. Operator policy can take it away but never add it:

```
live migration allowed =
  the MachineClass allows Live
  AND the source host's MachineRuntime supports the protocol, with the newest CAs of its cell
  AND a destination host's MachineRuntime supports it, in the source's migration group
  AND every volume's storage provider supports writer handoff
  AND every network provider supports the transfer
  AND the destination satisfies placement
```

Each term has its key and the place that checks it:

| Term | Provider key (Identity capability) | Checked by |
|---|---|---|
| class | none: `MachineClass.spec.migration.modes` | central |
| source and destination runtime | `eri.ectobase.dev/live-migration`, `eri.ectobase.dev/migration-durable-cancellation`, `eri.ectobase.dev/migration-paused-receive`, all `"true"` | the computelet labels its Host `runtime.ectobase.dev/live-migration=true` only with all three; central reads the source's label, the cell scheduler places a live target only on a labelled host of the source's migration group (`eri.ectobase.dev/migration-group`), and the computelet itself refuses `PrepareMigration` and `Migrate` while its runtime lacks one |
| storage | `eri.ectobase.dev/volume-writer-handoff: "true"` on the VolumeRuntime | the volume provider publishes `writer-handoff` in `VolumePool.status.capabilities`, and sets each grant's `status.liveMigration` to the VolumeClass's `liveMigration` AND that capability, with `status.liveMigrationRefusal` (`ClassDisallows`, `ProviderLacksWriterHandoff` or `PoolUnknown`) |
| network | the network provider's `Constrain` answer | the grant's `status.liveMigration`, AND the NetworkAttachmentClass's `liveMigration` |

Policy can only disable: a MachineClass without `Live`, a VolumeClass or
NetworkAttachmentClass with `liveMigration: false`, a drain, or a
migration-group choice each removes live migration. A
`runtime.ectobase.dev/live-migration=true` label set on a Host by hand is
removed by the host's computelet at its next heartbeat when its runtime
lacks the protocol.

One more thing only delays a live move, and refuses none: the source's cell has to be
`Connected` and `Trusted` in central, so that the hosts of every cell know the CA of its
hosts. Until then the Machine waits with `Migration=False`, reason `Queued`. A move to
another cell needs it once more before the guest is sent.

When a term fails:

- an explicit `Live` request is `Blocked` with `Live was asked for, but`
  and every failing term, each naming the missing capability; nothing
  starts (no attempt, no Fence, no burned epoch). For storage it reads
  `volume attachment <name>: the storage provider of volume pool <pool>
  does not support writer handoff (eri.ectobase.dev/volume-writer-handoff);
  request Offline`;
- `Auto` moves the Machine Offline when its class allows Offline, with
  `offlineReason: live refused: <reasons>`, and is `Blocked` otherwise;
- a live target that no host can receive reports
  `HostScheduled=False`, naming each host and what it lacks. The Machine's
  `Migration` condition repeats it while the attempt prepares, and the
  attempt rolls back with that message; an explicit `Live` never turns
  into `Offline`.

**Live migration is part of the product, but experimental: do not count on it as
stable.** No provider combination is qualified yet ([Known
limitations](../get-started/status.md#known-limitations)). It is off by default: the Ceph volume
provider advertises the writer handoff only with
`--experimental-volume-writer-handoff`, and the Cloud Hypervisor provider none of its
capabilities until live migration is switched on. While one of the two is off, every live
migration is refused and offline migration is the only move: an explicit `Live` is
`Blocked`, and `Auto` goes Offline.
