---
title: "Machines that wait"
description: "Moves, new places and deletion, and what a Machine that does not go on is waiting for"
---

# Machines that wait

## A planned move

A Machine moves because its host is drained (`spec.drain` of the Host), or because
somebody asks for it. Inside its cell the cell moves it by itself. Central moves it to
another cell: if its own has no place for it, or if you ask with the annotation
`compute.ectobase.dev/migrate`. No annotation names a cell or a host. To send a Machine to
a certain cell, [say so in its selector](#a-new-place-for-machines). To get a VM off a
certain host, drain that host. (`compute.ectobase.dev/migrate-cell` and `migrate-host` are
gone: they are ignored.) Live or offline, the course is the same, inside a cell and between
cells:

1. The next instance is made first (`<machine>.e<next epoch>`). It only holds a
   place, on a host with room: `spec.reservation` says what its network and
   storage will need, and nothing is granted to it yet.
2. Once it has a host, the old one is stopped (offline), or its memory is sent
   (live).
3. The new one gets its network and its volumes, and runs.

If there is no place, the old instance is not touched. The Machine says so in
`Migration=False/RolledBack` ("no place for the target", with the reason of the
last cell that was asked), and it is tried again after a while for as long as the
drain lasts. In a drain the other Machines get their turns meanwhile: who looked for a
place longest ago goes first. While a Machine waits for its next turn it shows `Queued`
instead.

If the host of the new instance is lost while the old one is being stopped, the
move is taken back and the old one is powered on again. If the old one is
released already, the Machine gets another place at a new epoch: `Migration`
names the lost host and that epoch. The move is also taken back if the cell of the
new instance is disconnected before the old one is released.

If a delegated Machine is to go live to a cell that is lost before the guest was
sent, the Machine runs on where it is, and central takes back what it prepared.
There is nothing to confirm for it, unless the Machine's own cell is lost as well: its
next start may then wait for the exclusion of both, and `Recovery` names the cell that
is still open. Central says of each grant that it takes back that nobody took over under
it (`spec.delegation.withdrawn`), and a provider refuses if somebody did. So this cannot
take the disk or the network from a VM that runs in the other cell. If a provider
refuses, `Migration` stays `RollingBack` and says that the lost cell has the Machine
(`DelegationTakenOver` on the volume grant). Central cuts nobody off then.
Make sure that nothing of the lost cell runs, and
[confirm its exclusion](lost-cell.md#the-cell-failed-confirm-its-exclusion-recover-then-readmit):
the volume is then taken from both cells, and the Machine starts anew. If the cell
comes back instead, central has it let go, and the Machine starts anew as well.

`--drain-concurrency` of `ectobase-controller-manager` (default 1) is how many
Machines of one cell leave a drained host at the same time. It counts for the
cell, not for the host: if two hosts of a cell are drained at once, they share it.
The others show `Migration=False/Queued`. Each of them takes room twice while it
moves, so a higher value needs more free room in the cells.

A guest that is told to stop gets a grace period, and the host ends it by force after that.
A host that does not even manage that is cut off after 10 minutes, and the move goes on
([below](#a-machine-that-waits-for-its-last-host-to-let-go)). Such a move keeps its turn
meanwhile, and at the default of 1 no other Machine leaves a drained host of that cell.

If central goes away while an offline move is `Stopping`, the VM stays off for as long
as that lasts, although the Machine's `spec.power` says `On`. This holds for a
move to another cell: the old one cannot tell this stop from the user's. There is nothing to do in
the cell. Bring central back: the move goes on, and the VM starts at its new place, or
at the old one if the move is given up. A move inside the cell does not need
central.

A Machine with `spec.evictionStrategy: External` is not moved by a drain
([below](#machines-that-their-own-controller-replaces)).

`Queued` with `waiting to move live` means that the Machine's own cell is not `Connected`,
or not `Trusted`: then the hosts of other cells may not know the CA of its hosts. The move
starts by itself once both are True. If the cell is cut off while the target is being made
ready in another cell, the guest stays where it is as well, and the message of `Migration`
says so; the time limit of the attempt still counts. A move within the cell goes on.

`Queued` for a drain says only how many Machines are on their way, or that others go first,
as a tenant reads it and the others may be another tenant's. To find the one that holds the turn, look for a Machine of the
cell whose `Migration` is `Stopping`. Its message names the host and what that still
has. Then go on as in the next section, or take its request back: end the drain of its
host, which works until its epoch is released.

## A new place for Machines

To move Machines without naming a target, annotate them in central. One command does
as many as its label selector names:

```sh
kubectl -n <namespace> annotate machines -l <selector> \
  compute.ectobase.dev/reschedule="$(date +%s)" --overwrite
```

The value is any text. Each value asks once, for the place that a Machine has then: a
Machine moves once, however long the annotation stays, and a new value asks again.
`status.reschedule` shows the value that was seen last and the epoch that it asks to
leave. A value that a Machine was created with asks for nothing. The annotation takes
the RBAC verb `recover`.

A Machine whose host works makes a planned move, as above: live if it can, never cut
off, and without a time limit. If it cannot leave, nothing forces it. All of the
Machines move at once, and each takes room twice meanwhile, so choose a selector that
fits the room that is left. If the cells hold the recovery back because
[many hosts are lost](remove-host.md#many-hosts-lost-at-once), a new value is your go-ahead.

To send Machines to a certain cell, first change `spec.cellSelector` so that it allows only
that cell. Nothing moves by that alone. Then ask for a new place as above. The selector also
counts for a recovery later, so widen it again once the Machines are there:

```sh
kubectl -n <namespace> patch machine <name> --type merge \
  -p '{"spec":{"cellSelector":{"matchLabels":{"<label>":"<value of that cell>"}}}}'
```

## Machines that their own controller replaces

The VMs of a tenant's Kubernetes cluster are better replaced than moved: their controller
adds a node, drains the old one inside the cluster and deletes its Machine. Give such
Machines `spec.evictionStrategy: External`. It can be changed at any time. It concerns
planned drains only:

- **Their host is drained** (`spec.drain`): the Machine shows
  `EvictionRequested=True/HostDrain`. Its VM runs on, no place is held for it, and it takes
  no turn from the others (`--drain-concurrency`). Its controller makes a replacement and
  deletes it.
- **Their cell is drained** (`spec.lifecycle: Draining`): it shows
  `EvictionRequested=True/CellDrain`. Nothing else in a drained cell moves by itself either.
- **The drain is taken back**, or the Machine runs elsewhere: the condition goes.
- **Nobody answers**: the drain waits, without a limit. `Drained=False` on the Host names the
  Machines it waits for, up to ten of them. For a cell, look for the condition:

  ```sh
  kubectl get machines -A -o json | jq -r '.items[] | select(any(.status.conditions[]?;
    .type=="EvictionRequested" and .status=="True")) | "\(.metadata.namespace)/\(.metadata.name)"'
  ```

  To go on without the controller, have the Machine moved with
  [`compute.ectobase.dev/reschedule`](#a-new-place-for-machines).

Such a Machine is never moved live, whoever asks: `reschedule`, and `migrate` in the mode
`Auto`, move it offline, and `migrate-mode: Live` shows `Migration=False/Blocked`. If its host or
its cell is lost, or its host does not let go, it recovers like any other Machine.

## A Machine that waits for its last host to let go

An epoch whose host is alive ends by that host: its VM is stopped, everything the
host had of it is deleted, and the Machine goes on to its next epoch once the
host let go of all of it. That is how an offline move, a VM that terminated, a
host that answered another network binding, and a deleted Machine end their
epoch. An offline move can be taken back (remove its annotations)
until its guest is off, also while that shuts down, but no longer than its host has for
that (10 minutes, see below). After that the end is final.

A VM gets to shut down in order. There are two limits for it:

1. **The grace period of the guest** is the runtime provider's. The one for Cloud Hypervisor
   presses the power button, waits for `--graceful-stop-timeout` (60 seconds), and then ends
   the VM by force.
2. **The limit of the host** is core's: `--release-timeout` of the cell controller manager
   (10 minutes, [deployment.md](index.md)). It is for a host that is alive, but whose
   hard stop does not work either.

Keep the first well below the second. Else healthy hosts are cut off from VMs that were
still shutting down, and their last writes may be missing.

Meanwhile the Machine says which host it waits for, and for what:
`Recovery=False/Releasing`, or the message of `Migration` for a move. The wait ends by
itself:

- When the host is declared `Lost`, the epoch is fenced by itself, and the Machine goes
  on.
- When the host let go of everything but
  [does not know whether every write arrived](#a-host-that-is-not-sure-of-the-last-writes),
  the epoch is fenced by itself as well.
- When the host is alive and does not do its part in 10 minutes, the cell fences the epoch
  by itself, at the storage and at the network, and the Machine goes on, or goes if it is
  being deleted. The host has that time to stop the VM, counted from the order to stop, and
  once more to let go of the rest after the VM is off. The cell's `LocalRecovery` on the
  assignment says when the time is over. The last
  writes [may be missing](#a-host-that-is-not-sure-of-the-last-writes), as after the loss
  of a host. The old VM may even still run on that host: it reaches
  neither its disks nor its network any more. So look at the host's computelet and at
  the plugin of the volume or interface, or restart the host.

The times count anew when the cell controller manager starts, as the cell's API may have been
away before that.

One thing has no limit. A storage that can only cut off whole hosts, by their
addresses, cannot tell whether a host that is alive still writes: the Machine then says that
the host "is alive and has not let go". It goes on by itself once the host lets go. If you
switched the host off, say so on the Fence that the message names.

A Machine that its user only powers off (`spec.power: "Off"`) keeps its host and its epoch,
and nothing waits for it. So nobody is cut off, however long that takes. After the 10 minutes
the assignment says `StopOverdue=True` and names the host: look at that. If the Machine is
then moved or deleted, or its host is drained and another one has a place for it, its host
has had its time, and the epoch is cut off at once.

To give up on a host earlier, order the recovery of the Machine's current epoch (below), also
for a Machine that is being deleted.

## A host that is not sure of the last writes

A volume plugin can let go of a volume and still not know whether every write that the
guest was told is done has arrived, for example because the last flush failed. It says so
(`ReleaseUnsure`), and will never know more. The Machine does not wait for anything better
when it moves, live or offline, inside a cell and between cells, when its VM ended by
itself, and when it is deleted:

1. Once the host let go of the rest too, the cell, or central for a move to another
   cell, fences the old epoch by itself (a Fence with the reason `ReleaseUnsure`). So no
   late write can come any more. The host stays in service.
2. The VM starts from its volumes, after a move at the place that it was moving to. If that
   is gone, it gets another. A live migration has failed then: the guest's memory is not
   used. A deleted Machine goes.

**The last writes that the guest was told are done may be missing in its volumes.** Each
Volume says so, with the condition `LastWritesMissing=True`. It names the Volume's epoch,
the Machine and the host:

```sh
kubectl get volumes -A -o json | jq -r '.items[] | select(any(.status.conditions[]?; .type == "LastWritesMissing"))
  | "\(.metadata.namespace)/\(.metadata.name): \(.status.conditions[] | select(.type == "LastWritesMissing").message)"'
```

It also does if its Machine was deleted and the Volume is kept, and before another Machine
gets it. Check the guest's data, look on the host why the flush failed, and acknowledge the
epoch that the message names:

```sh
kubectl annotate volume <name> --overwrite storage.ectobase.dev/missing-writes-acknowledged=<epoch>
```

The condition then goes. It comes back only for a later epoch. Nothing waits for it: the
Machine runs meanwhile.

A Warning event on the Machine, `LastWritesMissing`, says it once. Kubernetes keeps it for
an hour by default. The Machine itself says how it went on:

| What happened | Where it shows |
|---|---|
| an offline move between cells | in the message of `Migration`, which is `Succeeded` or, if the VM got another place, `RolledBack` |
| a live move between cells | `Migration=False/RolledBack`, though the VM runs where it moved to |
| a move or a VM that ended, inside the cell | in the message of `Recovery=True/Recovered`, and as `LocalRecovery=True` on the assignment |

If central is away, the cell keeps the word for it, also of a Machine that is deleted
meanwhile: the copy of its assignment stays in the cell until central knows.

While the Fence waits for a backend, the Machine waits as well, and nothing of the new
epoch can write.

A host that says nothing at all although it is alive may still write, so it is given its
10 minutes first, as above. A volume that is detached from a VM that runs on stays with
that VM until its next start ([below](volumes.md#a-volume-that-its-last-host-did-not-let-go-of)).

A live migration does not wait for such a host. Its guest stands still, so the volume
provider cuts the old host off from the volume after `--handover-deadline`
([deployment.md](index.md)). If a delegated Machine moves to another cell, the cell that
it leaves does that after 5 seconds. The Machine goes on as described here: its VM starts
from its volumes where it moved to, and nobody waits for the old host any more, also not
when the Machine is deleted. The old grant in the cell says so with
`Ready=False/ReleaseUnsure`. It stays until its host lets go. Until then a drain of that
host does not end, so look at its volume plugin, or restart the host. For an interface the
host has the 10 minutes.

A cell cannot cut off the last epoch of its range, the 1000th since central gave it the
Machine. If the host of that one is not sure, order the recovery of the Machine's epoch in
central (`compute.ectobase.dev/recover=<epoch>`).

## A delegated Machine that has no place

A delegated Machine that does not run, in a cell where no healthy host has room, does not
wait there: the cell gives it back at once, and central places it in another one
([deployment.md](index.md)). If it stays `Pending`, no cell has room.
`HostScheduled=False/Unschedulable` says what ruled each cell out. Make room in any of
them, or let the Machine's selector allow more cells. It then starts by itself.

While a cell cannot reach central's ectobase API, or its broker is down, it keeps such a
Machine and says `LocalRecovery=False/CentralUnavailable` on the assignment there. Bring
central or the broker back, or make room on a host of the cell. Either way it goes on by itself.

If it says `Recovery=False/BackingOff` with `NoRoom` while it is `Pending`, central counts
room in cells that do not take it, for example because the plugin of its volume fails or
is missing on the hosts there (look at `VolumePluginsReady` of the cells' `Host`s), or
because they have no room for its local ephemeral disk. Once that is well, the VM starts when the wait ends, at most 5 minutes later. To have it at
once, order the recovery of its epoch (`compute.ectobase.dev/recover=<epoch>`).

## A delegated Machine that waits in its cell

A delegated Machine ends its epochs in its cell by the same rules: a host that is
alive lets go itself, and only a lost one is cut off, or an epoch whose host is not sure
of the last writes. Its assignment says what it
waits for in `LocalRecovery=False` (the reasons are in
[deployment.md](index.md)). Five of them can stay:

- **`NoPlaceInCell`**: the host is drained, and no other host of the cell takes the
  Machine. Its VM is not touched, and central looks for a place in another cell. If
  there is none either, the Machine says so in `Migration=False/RolledBack`. Then
  check which cells its selector allows, make room, or end the drain. If several VMs have
  no place, they get this answer one after the other, about 30 seconds each (at the
  default `--drain-concurrency` of 1). One that says nothing yet waits for its turn.
- **`Stopping`**: the guest on a drained host does not stop. Shut it down from
  inside, or end the drain: until the epoch is released, that powers the VM on
  again. A Machine that is being deleted waits for its guest in the same way.
  `Recovery` in central then names the host, and the annotation that cuts it off.
- **`Releasing`**: the host does not let go. Look at its computelet and at the
  plugin of the volume or interface that the message names.
- **`InUse`**: a backend has an earlier holder on record that the cell does not
  know, or whose host does not answer. This can follow a restore of the cell's
  etcd: a restored record may lag behind what the cell had done. The backend
  refuses the new holder until the old one is gone, so there are never two
  writers. If the message names an epoch above the cell's range, that holder is the
  target of a live move to another cell that was given up, and it could write already.
  Its host lets go of it, or central ends it if that cell is Lost. If only that host
  is lost, it ends once the host is back: an order to recover the Machine does not
  help.
- **`DelegationEnded`**: a backend has ended the cell's right to a volume or
  interface, and central knows nothing of it. This should not happen. One way is
  known: a live move to another cell was given up, that cell took the Machine over
  all the same, and it let go again before central looked. `Migration` then says
  `RolledBack`, and the VM is down. Order the recovery, as below.

If it does not end, order the recovery of the Machine's epoch in central
(`compute.ectobase.dev/recover=<epoch>`, the message names the number). It cuts
off everything the cell was given for the Machine, and central starts it with a
new range.

A move that central orders waits for the guest as well. A `Stopped` counts for it
only if the host reported it after it was told to power off: a guest that ended by
itself before can still be started again.

Deleting only the central VolumeAttachment of a running delegated Machine does
not unplug the disk, as the cell cannot tell that from the start of a whole
deletion. Take the volume out of the Machine instead, or power the Machine off:
the host then lets the grant go.

## A Machine whose power off had to be forced

While the guest still runs, powering the Machine on again takes the power off
back. If neither the guest nor the storage answers, the runtime ends the machine's
process: the Machine shows `Pending` until that is certain, then `Terminated`, and
stays off. That machine does not start again, so the next power-on releases its
epoch and starts the Machine at the next one.

## Deleting a Machine

The volumes outlive the Machine, so its guest is shut down first, as for an
offline move: its power is turned off, and the epoch ends once its host says that
the guest has stopped. `Recovery=False/Stopping` says so meanwhile. A guest that
does not react to the power button costs the runtime's graceful timeout, 60
seconds by default, and is then ended. Nothing is waited for when the guest is
off already or was never started, when its host or cell is lost, or when you order
the recovery of the epoch (`compute.ectobase.dev/recover`), which is also the way
out if the host does not answer.

The guest still ends at once, and loses what it has not written to its volumes,
when:

- **the Machine is deleted while it migrates live**, until the migration ended or
  was rolled back. During one, the hosts decide between them where the guest runs,
  and a power off from outside would have to wait for that. Wait for the end of
  the migration, or cancel it (remove its annotations) and wait for
  `Migration=RolledBack`, and delete the Machine then;
- **its MachineInstance is deleted**: by hand, with the namespace, or by a
  deletion of the Machine with `--cascade=foreground`, for which the garbage
  collector deletes the instance first. Delete the Machines, without that option,
  and wait until they are gone before you delete a namespace.

A Machine whose guest's memory a live migration dropped (`Releasing`, reason
`MemoryDropped` in the message) starts again from its volumes, as nothing
else can continue it. The Warning event
`LastWritesMissing` on the Machine records it, and its Volumes
[say so](#a-host-that-is-not-sure-of-the-last-writes) until somebody acknowledges it.

## A Machine that is Paused

A live migration that fails can leave the guest standing still on its host. The
usual cause is storage that does not answer: the runtime cannot finish the
guest's outstanding writes, fails the migration, and cannot let the guest go on.
The Machine then shows state `Paused`, and its instance `Ready=False` with reason
`Paused` and the runtime's message. It keeps its host, its volumes and its
memory.

The host gets the guest to run again once the storage answers. Nothing else
happens by itself: no recovery, no fencing, and no new migration, also not for a
drain, whose Machine shows `Migration=Blocked` meanwhile. Look at the storage
first. If you cannot wait, set `spec.power: Off`, or move the Machine with the
annotations `compute.ectobase.dev/migrate-mode: Offline` and
`compute.ectobase.dev/migrate`. Both power the guest off, and lose what is only
in its memory.
