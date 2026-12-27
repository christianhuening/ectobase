---
title: "A cell and its processes"
description: "The broker, the scheduler and the controller manager of a cell, and what they decide on their own"
---

# A cell and its processes

A cell runs three controller processes, each its own Deployment under its
own certificate (cell-controllers spec §5.1), each reaching only the
cell-apiserver through `<release>-cell-kubeconfig` with its own Secret
mounted at `/etc/ectobase/cell`:

| Process | Deployment | Identity | Does | Election Lease |
|---|---|---|---|---|
| broker | `<release>-broker` | `ectobase:cell-broker` | registration, heartbeat, delivery, reflection, capacity, health | `ectobase-broker.ectobase.dev` |
| cell scheduler | `<release>-cell-scheduler` | `ectobase:cell-scheduler` | the host scheduler and the binding controller | `ectobase-cell-scheduler.ectobase.dev` |
| cell controller manager | `<release>-cell-controller-manager` | `ectobase:cell-controller-manager` | the hostwatch (host loss, recovery requests, the release of a deleted Host's copies, the drain), the lifecycle of delegated Machines, and the mark on their grants that no provider serves (below) | `ectobase-cell-controller-manager.ectobase.dev` |

The cell's permission matrix and field ownership (spec §5.3, §5.4) give
each identity only its own writes: the broker delivers copies unbound and
never binds; only the cell scheduler binds (spec.hostRef, the host label,
`HostScheduled`). With the binding of an instance copy, and with the host label
of a volume grant's copy, it puts on the computelet's finalizer: from then on
the copy goes only once that host let go of it, also if it never took it. Only
the cell controller manager declares a host Lost, asks for recovery with reason
`HostLost` or migration with reason `Drain`, and releases the holds of a deleted
Host's copies. The hold on a network grant is the exception: it stays until the
host is cut off
([A deleted host that never let go of an interface](../operate/fences.md#a-deleted-host-that-never-let-go-of-an-interface)).

Of a delegated Machine the broker delivers the copy of its assignment and
of the assignment's grants, and writes `status.delegation.phase`. The cell
controller manager writes the cell's record beside it
(`status.execution`), and alone makes and deletes the executions, their
grants and the cell's Fences. The scheduler places executions, never an
assignment. A provider answers for the grants and the Fence entries of its
own pool or plugin. The order of these steps is checked for every writer, a
cell admin included: an epoch follows only once the one before was released and
nothing of it is left, or once its Fence is Complete.

The cell takes a delegated Machine to its next epoch by itself, also while
central is away. How the old epoch ends depends on its host alone:

- **The host is alive** (the VM terminated for good, a backend answered with
  another binding or a later epoch, or the host is drained): the cell releases
  the epoch. It deletes the execution and its grants, and the next execution
  starts once the host let go of all of it. The release is final from the moment
  `status.execution.release` is set on the copy.
- **The host is alive, and has not stopped the VM or not let go within
  `--release-timeout`** (10 minutes unless you set it): the cell cuts that epoch off (a Fence
  with the reason `ReleaseUnsure`), and the next execution starts once that is `Complete`.
  The host has that time to stop the VM, counted from the order to stop. Once the VM is off,
  it has the same time to let go of the rest, counted from when it was told to let go of the
  last thing. Both count anew when the cell controller manager starts. A VM that its user
  only powered off is not cut off: its assignment says `StopOverdue=True`. A
  storage backend that can only cut off whole hosts, by their addresses, cannot tell
  whether this one still writes. The Machine then waits until the host lets go after all,
  or an operator confirms that it is off.
- **The host is alive, and let go of a volume without knowing whether every write
  arrived**: the cell cuts that epoch off (a Fence with the reason
  `ReleaseUnsure`), and the VM starts from its volumes. The cell's API accepts that only
  if the storage provider has recorded the host's word on a grant of exactly that epoch,
  if the guest of that epoch has left for another cell, or if the host was told to let go:
  the execution of that epoch is being deleted, or is gone and every volume of the epoch
  that is left is being deleted.
- **The host is alive, the guest left it live, and it says nothing of a volume**: it is cut
  off 5 seconds later, as the guest stands still. Inside a cell the provider does that at the
  target's request, and the cell neither makes a Fence nor waits. If the guest went to
  another cell, the source's cell makes the Fence (`ReleaseUnsure`). For an interface the
  host has `--release-timeout`.
- **The host is Lost**, also while it still has to let go of a released epoch:
  the storage and network backends cut the old epoch off (the cell's Fence with the
  reason `HostLost`), and the next execution starts then.

This guarantees that only one execution can write the volumes and has the
network. It does not guarantee that only one VM runs: a lost host may run the old
one until somebody reaches it. While the Machine waits, the assignment says why
in the condition `LocalRecovery=False`, in the cell and in central. While it is
`WaitingForFence`, the Machine shows the same as `Recovery=False/Fencing`, whatever ended the
old epoch, and `Recovery=True/Recovered` once it runs again:

| Reason | What it waits for |
|---|---|
| `HostsLost` | more than one host, and more than half of the cell's, are lost or do not renew their Leases. It goes on when hosts come back, or on [an operator's word](../operate/remove-host.md#many-hosts-lost-at-once). Central holds the recovery of its own Machines back for the same reason |
| `AwaitingOperator` | the Machine is to leave a drained host, and cannot by itself: it may only move live, which is refused, or its guest stands still. The message says which |
| `CentralUnavailable` | the Machine does not run, no healthy host of the cell has room for it, and the cell cannot reach central. The cell starts it as soon as a host has room, or gives it back once central is reached. The message has the cell scheduler's reasons |
| `NoPlaceInCell` | no other host of the cell takes the Machine, which is to leave a drained host. Its VM runs on, and the cell tries again. The message has the cell scheduler's reasons, or says that most of the cell's hosts are lost |
| `Stopping` | the guest, on a host that is drained or of an assignment that ends, has not stopped yet. The message says when the cell cuts it off by itself |
| `Releasing` | the host has not let go yet of what the message names. The message says when the cell cuts it off by itself |
| `InUse` | a backend still has another holder of the volume or interface, which neither let go nor was cut off |
| `DelegationEnded` | an operator, who orders the Machine's recovery: a backend has ended the cell's right to a volume or interface, and central knows nothing of that |
| `WaitingForFence` | the enforcers in the message have not cut the old epoch off yet |
| `WaitingForGrants` | a volume or interface the Machine had is not Ready in the cell |

`LocalRecovery=True` waits for nothing. It says that the VM started again from its volumes
and may miss its last writes: `ReleaseUnsure` after an epoch whose host was not sure of
them, `MemoryDropped` after a live migration that ended without the guest's memory. It
stays until the next epoch. The Volumes say it until somebody acknowledges it
([operations.md](../operate/machines.md#a-host-that-is-not-sure-of-the-last-writes)).

What to do about `Stopping`, `Releasing`, `InUse` and `DelegationEnded` is in
[A delegated Machine that waits in its cell](../operate/machines.md#a-delegated-machine-that-waits-in-its-cell).

**A cell without room gives the Machine back.** That is for a Machine that does not run:
at its first start, or once its lost host is cut off. The cell looks at all its hosts
once. A host's room for local ephemeral disks shows only when it is asked for one: if it
refuses, the cell tries the next. If no healthy one takes the execution, the cell deletes
that, says so in `status.execution.release` (reason `NoRoom`), and never starts the
Machine by itself again, whatever becomes free. Only central looks for a place from then on: it ends the
range, without a Fence, and places the Machine like a new one. (If the last host that
refused it is lost before the providers let go of its grants, the cell cuts that host off
first, and central waits for this as well.) A cell that gave it back
is chosen again only if no other one fits, and among those the first to have done so. If
no cell has room, the Machine waits in central, and starts as soon as one reports some.
A VM that runs is never given back: see the drain below.

A host that is not healthy does not count, whatever fails there and on however many
hosts. That is one that does not renew its Lease, is `Lost`, drained, not `Ready` or
quarantined, has no usable allocation record, or still lets go of something after a loss.
For a Machine that needs them, it is also one on which a volume plugin, a network plugin
or a provider fails. So a short outage of one of these can move a VM that is about to
start to another cell. It touches none that runs. After a start of the cell's scheduler,
the word waits until each host had the time of one Lease to renew it. After a
[restore of the cell's etcd](../operate/restore.md#restoring-a-cells-etcd) it waits until that
procedure is over: before, the cell does not know that the Machine never ran there.

While the cell cannot reach central, it gives nothing back: nobody else could start the
Machine then. The execution stays, the cell goes on looking on its own hosts, and starts
the Machine as soon as a healthy one has room (`LocalRecovery=False/CentralUnavailable`).
No time ends that. Once central is reached and there is still no room, the cell gives the
Machine back. A Machine that was given back shortly before central went away waits for
central.

The broker says in the cell that central is reached: it asks central's ectobase API every
10 seconds, and after each answer renews the Lease `ectobase-broker-central` in
`ectobase-election`, which lasts for 30 seconds. Only a renewal that the cell controller
manager saw itself counts. So after a power loss of the whole cell, and while the broker is
down, central counts as not reached.

Central goes by the same hosts: what a cell reports as its room, its network plugins and
its providers (`status.servingProviders`) is that of healthy ones. It cannot see all of
it, for example not that a volume plugin fails. If every cell in which it sees room gave
the Machine back, it asks them all once more, and then backs off before each further
round, by the `--advance-backoff` and `--max-advance-backoff` of a Machine that keeps
getting lost (10 seconds, doubled up to 5 minutes). The Machine says so in
`Recovery=False/BackingOff`. Room that appears meanwhile is used only when that wait
ends, so at most 5 minutes later.

An assignment has 1000 epochs. From 900 on it
says `LocalEpochsLow`, and at the last one the cell no longer moves the
Machine: a move by central gives it a new range.

A drain of a host (`spec.drain`) moves its delegated Machines inside the
cell. The next execution is made first and only holds a place on another host. Once it
has one, the VM goes there.

It goes live if its class, its volumes, its networks and its host allow that, by the
same rules as for a move between cells, and while it is running. The next
execution is then a `MigrationTarget`, on a host of the same migration group, and the
copy says in `status.execution.migration` how far the move is. The word of the old
host decides: once it reports that the guest has left, the epoch of the target is the
current one, and only then its grants become Active. If the move is given up, its
epoch stays used (`status.execution.lastEpoch`). If the old host is lost before it
said anything, its epoch is cut off like any other, and the VM starts anew. It does so
too if the VM ended on the old host, say as that was restarted, and the host cannot say
whether the guest had left: the host asks for the recovery (`RecoveryRequested=True`,
reason `Terminated`; the message says it) and lets go of the epoch. A VM that is to be off
does the same, so that it keeps no place on the new host. What it says later
changes nothing, and the target is never promoted. In a move to another cell, central
then asks the backend of the first disk, which gives the Machine either to the other cell
or to nobody, and in that case the VM starts anew. After two
transfers that failed, or if no host can receive the guest, the VM moves offline if
its class allows that.

Offline, the VM is powered off, its epoch is released when the host reports that the
guest has stopped, and the VM starts at the place that was held for it. A guest may
take as long as it needs, and nothing is cut off.

A Machine that finds no place runs on where it is and says
`NoPlaceInCell`. After 30 s the cell tries again. If the host of the place is lost,
the place is given up at once, however long that host stays away: it has nothing of
the VM yet.
`--drain-concurrency` of `ectobase-cell-controller-manager` (default 1) is how
many Machines of the cell are on their way at once. Two drained hosts of a cell share
it. Until the epoch is released, ending the drain powers the VM on again. A host
drained for good shows `Drained=True`.

A Machine with `spec.evictionStrategy: External` stays. Its assignment says
`EvictionRequested=True/HostDrain`, the Machine shows that, and the message of `Drained`
names it: its own controller replaces and deletes it
([operations.md](../operate/machines.md#machines-that-their-own-controller-replaces)).

While an assignment says `NoPlaceInCell`, it also has `MigrationRequested=True`
with that reason, and the broker reports it. Central then moves the Machine to
another cell. An instance of role `Reservation` holds the place there first, while the
VM runs on. It never runs itself. Once it has a host, the VM goes there: live if the same rules as for any migration allow
that, otherwise offline.

Live, central prepares the next range for the other cell at every backend, beside the
one that is valid, and then tells the old cell where the guest goes. From then on the
move ends without central. The old cell gives the Machine up on its own copy before its
host sends the guest (`status.execution.handover`). The other cell has the Machine once
the backend of its first volume made the new range the valid one. It does that in one
write, when it promotes the guest that arrived, and only after the old host let go or
was cut off. If the guest stayed, the old cell goes on.

If the two cells cannot settle it, central does: a cell or a host of the move is lost
after the guest was sent, or the other cell says that it has no guest. As in any loss of
a cell, an operator first confirms that nothing of it runs any more; while the move is on
its way, `Migration` says so. Central's Fence then goes to the backend of that first
volume alone. Either it ends both ranges, and the VM starts anew at an epoch above them,
or the other cell was first. Then the backend refuses the Fence, and the Machine is that
cell's. While a VM is sent, its old cell cannot recover it by itself.

`status.responsible` says who has the Machine: on the Machine `central` or the cell, on
an assignment its cell. `name` is empty while the Machine changes hands, and `movingTo`
is the cell it goes to. It is for people to read, and nothing is decided by it. A cell
that is cut off shows what it knew last.

Offline, the VM stops, its cell and the backends let go of everything, and the Machine
gets its next range in the other cell. The first run there takes over the room that was
held.

Without central no such move starts, and the VM runs on. If central goes away once the
VM was told to stop for an offline move, the VM stays off until central is back
([Operations](../operate/machines.md#a-planned-move)). The cell goes on trying itself: if it finds
a place before its epoch is released, it uses that, and central gives its attempt up.

The cell and central count their moves apart. Up to `--drain-concurrency` Machines
move inside the cell, and at the same time up to `--drain-concurrency` of
`ectobase-controller-manager` leave it for other cells.

When a volume or an interface is taken from such a Machine, or the Machine
from the cell, the broker keeps the copy of its grant until the assignment
no longer names it, the record has no entry of it and no execution's grant
refers to it. Central's grant, and with it the claim at the backend, is held
as long (`runtime.ectobase.dev/broker`). In central the assignment shows the
current execution: its epoch and host, its state, and the conditions
`LocalEpochsAvailable` and `LocalRecovery`. While a provider refuses that execution's
host a volume, it shows `VolumesAuthorized=False` as well, and so does the Machine.

All Leases are in the cell's `ectobase-election`, which is the only
namespace the cell admits them in: each binary refuses another
`--leader-election-namespace`, and the two new ones refuse
`--leader-elect=false` (two replicas without election would both bind).
`replicas` (`cellScheduler.replicas`, `cellControllerManager.replicas`, 1
by default) adds standbys; a standby is Ready (it has no progress to
report). The pods stop within 30 s (`terminationGracePeriodSeconds`; the
processes shut down within 15 s and hand their lead back). The chart
renders no PodDisruptionBudget: with one replica `minAvailable: 1` would
block every node drain.

The flags of both (`cellScheduler.flags`, `cellControllerManager.flags`;
the chart sets `--cell-kubeconfig`):

| Flag | Default | |
|---|---|---|
| `--cell-kubeconfig` | `/etc/ectobase/cell-kubeconfig/kubeconfig` | the cell-apiserver, with the process's certificate |
| `--lease-namespace` | `ectobase-system` | the hosts' Leases |
| `--leader-elect` | `true` | must stay true |
| `--leader-election-namespace` | `ectobase-election` | must stay `ectobase-election` |
| `--progress-stall-bound` | `2m` | how long one reconcile may run before the progress Lease stops being renewed |
| `--drain-concurrency` | `1` | controller manager only: how many delegated Machines of the cell leave a drained host at once. The drained hosts of a cell share it |
| `--release-timeout` | `10m` | controller manager only: how long a host that is alive may take to stop a VM that is to leave it, and then to let go of it. Then the cell cuts that VM off by itself, and its last writes may be missing. Set it well above the grace period of the runtime provider (Cloud Hypervisor: `--graceful-stop-timeout`, 60 seconds), after which that ends the guest by force. A storage outage counts too, so set it to more than the outages that you expect. `0`: no limit |
| `--cell-api-qps`, `--cell-api-burst` | scheduler `100`, `200`; controller manager `50`, `100` | the client-side rate limit of the process's cell-apiserver clients; a placement costs the scheduler about 8 requests |
| `--metrics-bind-address`, `--health-probe-bind-address` | `:8080`, `:8081` | |

The cell scheduler binds each instance copy that central placed on the
cell (`spec.cellRef`) to any of the cell's Hosts: hosts carry no pool or
cell label, and how a cell groups its hosts is its own.

**Leadership fencing tokens.** When the cell scheduler or the cell
controller manager wins its election, it records its tenure: the election
Lease's UID, holder identity (the host name and a UUID, new for each
process) and `leaseTransitions`. Every write it sends afterwards carries
that tenure in the `Ectobase-Fencing-Token` header, except writes to its
Leases. The cell-apiserver reads the role's election Lease from etcd and
admits the write only if the Lease still records the same UID, holder and
transitions, and this cell-apiserver saw the Lease written (renewed,
taken, created) within its duration, by its own clock: it reads both
election Leases every second. The holder's `renewTime` is compared for
change only, never with a clock. A tenure not seen renewed in time is
answered 429 and retried; a replica that just started waits for the next
renewal (at most 2 s). A tenure that is not the Lease's is answered
403 with the reason (`missing fencing token`, `malformed
fencing token`, `stale fencing token: …`). A process sends no such write
before it leads, and it exits as soon as its election Lease shows another
tenure (another holder, a re-acquisition, a deleted or recreated Lease).
The pod then restarts as a standby. The token is checked when a write is
admitted, not when it commits, and capacity does not depend on it.
No clock skew, the holder's or the server's, decides a tenure. A cell admin's writes
need no token, and the header is ignored on them. Deleting an election
Lease by hand ends the current tenure: its holder exits and a new
election follows.

**Progress Leases.** The leading cell scheduler and cell controller
manager each renew a progress Lease, `ectobase-cell-scheduler-progress`
and `ectobase-cell-controller-manager-progress`, every 5 s for 20 s, held
as their election identity, but only while their caches are synced and no
reconcile has run longer than `--progress-stall-bound`. Idle is progress.
A leader stalled for the bound plus the Lease's duration exits, so a
standby takes over (the pod restarts). Their readiness check `progress`
fails while the leader has not renewed within the Lease's duration. A
fresh progress Lease is evidence of liveness and progress, not of correct
reconciliation.

**The two readiness conditions.** The broker writes, into its
`ComputeCell`'s status, `SchedulingReady` (True: the cell scheduler's
election and progress Leases are fresh and at least one host is
schedulable: Ready, its Lease live, not Lost or draining, and
its allocation record not quarantined (by its journal or inventory, say); else `SchedulerUnavailable`, `SchedulerStalled`,
`CellConfigurationMissing` or `NoEligibleHosts`) and
`RecoveryControllerReady` (True: the cell controller manager's are fresh;
else `ControllerManagerUnavailable` or `ControllerManagerStalled`). Fresh
means renewed as the broker saw it, by the election Lease's holder for a
progress Lease: a Lease the broker only found at its start, or one handed
back without a holder, is not. Central places nothing while
`SchedulingReady` is False; `RecoveryControllerReady` is reported for
operators and does not gate placement. Guests on the cell's hosts run on
while either process is down.
