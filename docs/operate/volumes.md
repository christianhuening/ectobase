---
title: "Volumes that wait"
description: "A volume without authorization, or one that an old host or another Machine still holds"
---

# Volumes that wait

## A volume that is not authorized

A bound instance that stays `Ready=False/WaitingForAuthorization` waits for
its volume provider to authorize the host. The Machine's `VolumesAuthorized=False` names
the volume, and its reason is that of the `Authorized` condition of the grant in its cell.
`InstanceReady=False` says the same in its message. Core repeats the call, so most
causes clear on their own:

| Reason | What to do |
|---|---|
| `ProviderNotReady` | bring the storage provider's backend back |
| `HostNotAuthorized` | the host is fenced at the storage. That ends by itself once the host let go of the old runs. If it stays, see [A Fence that stays](fences.md#a-fence-that-stays) |
| `IntegrityIncident` | resolve the incident at the storage provider. If it was open before the Machine had a host, `HostScheduled=False` has this reason |
| `PreviousBindingNotRevoked` | wait: the provider still excludes the host the volume was authorized for before. If it stays, look at the provider |
| `ReleaseRequired`, `ReleaseUnsure` | an earlier holder of the volume has not let go, or not for sure ([below](#a-volume-that-its-last-host-did-not-let-go-of)). If core does not know that holder, recover the waiting Machine: its message names the epoch |
| `StaleHostIncarnation`, `StaleBindingRevision`, `BindingRevisionConflict` | not repeated: the grant needs another host binding. Recover the Machine by hand (`compute.ectobase.dev/recover=<epoch>`) if none comes |

A Machine that runs keeps its volumes, whatever the condition says.

## A volume that its last host did not let go of

A storage backend that needs its hosts' word (see "Release statements" in
[deployment.md](index.md)) connects a volume to the next host, and lets a
grant go, only once the last host said that it let go. Until then a condition of
the execution's grant in the cell is False and names the host: `Authorized` on the grant that
waits for the volume, `Ready` on the grant that is being released. Its reason is
one of:

- **`ReleaseRequired`**: the host has not said it yet. It says so by itself once
  its computelet and its volume plugin run and the storage answers.
- **`ReleaseUnsure`**: the host let go, but writes that the guest was told are
  done may be missing in the volume. If the volume's Machine moved, ended or is being
  deleted, it [goes on by itself](machines.md#a-host-that-is-not-sure-of-the-last-writes).

If the Machine moved, ended or is being deleted, the wait ends by itself, after 10 minutes
at the latest ([above](machines.md#a-machine-that-waits-for-its-last-host-to-let-go)).

**A volume that was detached from a VM that runs is still in use:** the VM runs on, and
nobody is cut off for that volume. Power the VM off and on, or order a new place for it
([`compute.ectobase.dev/reschedule`](machines.md#a-new-place-for-machines)). For the new start the
cell cuts the old one off from the volume, and another Machine can use it. The last writes
to it may be missing. Note:

- If the host has said nothing at all (`ReleaseRequired`), power the VM off and on no
  earlier than 10 minutes after you detached the volume. Before that the VM goes on as it
  was, and the volume stays in use. A new place works at any time. The VM moves offline for
  that, also if it could move live, and is off until the host let go or its 10 minutes are
  over.
- A restart from inside the guest does not count.
- A disk of the class `local-ephemeral` begins empty after this, as after a move.

To wait for nothing, order the recovery of the current epoch (`status.epoch`) of the Machine
that has the volume, or had it:

```sh
kubectl -n <namespace> annotate machine <machine> compute.ectobase.dev/recover=<epoch>
```

Only an operator can: it takes the verb `recover` on `machines`
([RBAC](rbac.md)), and a tenant is refused.

It fences the whole Machine, at the storage and at the network: every grant of the
epoch and of those before it, a grant that is being deleted too. The Machine then
starts again on its next epoch, or goes if it is being deleted.

If the Machine is being deleted, the same order also ends what a live move to another
cell had prepared or taken there. It is needed in one rare case: the new host was lost
during the move, the storage gave it the volume all the same, and it does not come
back. `Recovery` then says that the Machine waits for the cell that it was to move to,
and names the annotation. The volume is free afterwards.

There is no smaller order: a volume that was detached from a running Machine is cut off
only together with that Machine's present start.

In two cases the host never lets go although it is healthy, so that its time runs out:

- The backend refuses the statement because the plugin's certificate expired
  before the backend read it. A host writes its statement once and cannot repeat
  it. Keep the certificates of volume plugins valid for longer than the longest
  outage of a backend or of its provider.
- The volume plugin lost its state ([below](#a-plugin-that-lost-its-state)). A
  restart of the host does as well.

A Volume that is deleted while a Machine has it stays until that Machine lets it go,
with `Ready=False/InUse` and the Machine's name. After that no grant is left that could
say who still has it. If the backend has a holder even then, the Volume stays, with the
same reason and the backend's message, and the volume provider tries again. No Machine
can use the Volume any more, so core has no order that cuts the holder off: free it at
the backend.

A Machine that central has not placed yet shows an outage of the storage in
`VolumesReady=False` instead, naming the volume and the VolumePool:

- **`ProviderUnavailable`**: the volume provider runs, but its backend is not
  ready. Bring the backend back; the VolumePool's `Ready` condition says what
  failed.
- **`NoProvider`**: no volume provider serves the pool. Start it.

The Machine then goes on by itself. A Volume created during the outage is
placed on no pool until one is Ready: its own `Scheduled=False` says so, and
the Machine can name no pool.

## A volume that another Machine has

A Volume is one Machine's at a time. `status.holder` names it, and
`kubectl get volumes` shows it. The Machine keeps the Volume while it is powered off,
and when it moves. It lets it go once it is deleted, or no longer names the Volume, and
its host and the backend are done.

Another Machine that names the Volume meanwhile says `VolumesReady=False/VolumeInUse`,
with the holder's name, and starts by itself once the Volume is free. With "(releasing
it)" the holder is on its way out; if that takes long, see
[above](#a-volume-that-its-last-host-did-not-let-go-of).

Two Machines of which each has the disk that the other one wants wait for each other
until you take one of the disks off its Machine.

## A plugin that lost its state

The Host says `VolumePluginsReady=False/PluginStateLost` (or
`NetworkPluginsReady`) if a plugin has no record of an attachment that it made
since the host's last start. The host may still have the device, and it has no
true word on what was written. So the grant's copy stays held, the volume does
not move, and a statement `NEVER_STAGED` is not passed on.

1. Restart the host. It has no device after that, and the plugin begins with empty
   records by itself. It says of the volume that it is of an earlier boot, which is no
   clean end: the backend cuts the old client off by itself and releases the volume.
   An interface is done with this too.
2. If the Machine has to go on at once, order its recovery first, as above. The host
   keeps the old copy until it restarts.

## A volume grant that was deleted by hand

A guest that runs keeps its disks as long as its instance names them: a guest
that lost one disk and ran on would go on writing to the others, and what it
left on them would no longer be the state of one moment. Central therefore takes
a data volume out of the instance first, when a Machine drops it, names another
Volume in its place, or its central VolumeAttachment is deleted, and puts it back
with the next attachment.

Nothing does that for a grant copy that is deleted in the cell, or for a central
grant whose finalizers were removed by force. The instance then stays
`Ready=False/WaitingForGrants`, its message names the volume, and the guest runs
on with the disk. Power the Machine off and on: the host lets the old grant go
once the guest is stopped, and the guest starts with the volume again.
The boot volume is the exception: its grant stays (`BootVolumeInUse`) until the
epoch ends, by an offline move or a recovery.

A disk is never plugged into a guest that runs. A volume that a running Machine
got since, new or in place of another, is attached to its host, and the guest
gets it with the next power cycle; until then the instance is
`Ready=True/VolumeNotPlugged`, names it, and does not migrate live, only
offline. At power on every volume the Machine names is plugged before the guest
starts. One whose grant is not Ready holds the start back, and the instance
names it (`WaitingForGrants`).

The Machine shows what its instance waits for in `InstanceReady=False`, with the
instance's reason, and the epoch it speaks of at the start of the message. The
condition is absent while the instance is Ready.
