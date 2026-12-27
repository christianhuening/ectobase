---
title: "A lost cell"
description: "When a cell counts as lost, how to exclude it, and how to take it back"
---

# A lost cell

## A cell's loss

A cell starts, moves and recovers the Machines that central assigned to it without
asking central, also while it cannot reach it, and also once central has declared it
lost. What each start needs lies in the cell: the epoch from the assignment's range, the
record of what the epoch before had, and grants that the providers answered for exactly
this epoch, host and binding ([Activation needs an
allocation](hosts.md#activation-needs-an-allocation)). The cell takes from its broker only
assignments and places held for a move, and nothing that runs.

What ends a cell's right to run a Machine is central's Fence of the whole range of
epochs at the storage and network providers. Central gives the Machine to another cell
only after every one of them has confirmed it. No clock takes part in that: a cell that
comes back late, or never heard of its loss, writes nothing any more.

**A Lost cell.** The CellReconciler declares a loss by writing a UUID, the
loss ID, and the time on the cell's heartbeat Lease
(`compute.ectobase.dev/lost`, `compute.ectobase.dev/lost-at`), by an
update conditional on the resourceVersion at which it saw the Lease
expired: a renewal that commits first wins. `Lost=True` is the marker's
projection, repaired on every pass, and its message starts `loss <ID>:`.
While a cell is Lost, nothing fences, recovers or migrates away a Machine
placed on it, whatever the Machine's
`compute.ectobase.dev/recover` annotation: its `Recovery` is
`False/AwaitingExclusion`. A Fence created before the loss completes as it
would. Host losses inside a cell that is not Lost recover as before. The
operator's two ComputeCell annotations go on from there. They take the verb
`confirm-exclusion` on ComputeCells ([RBAC](rbac.md)), and a cell never has it; see
[A Lost cell](#a-lost-cell-confirming-exclusion-and-readmitting):

- `compute.ectobase.dev/exclusion-confirmed: <loss ID>`: nothing of the
  cell executes any more, for that loss. Recovery then fences
  (`CellLost`, at the hosts' storage addresses) and recovers. An ID of
  another loss confirms nothing.
- `compute.ectobase.dev/readmit: <loss ID>`: the CellReconciler removes
  the marker from the Lease and clears `Lost`, once no Machine whose
  current epoch is on the cell has a Fence in progress. Central places
  Machines on the cell again.

## A Lost cell: confirming exclusion and readmitting

Central declares a cell lost when its heartbeat stayed expired for
`--cell-grace` ([A cell's
loss](#a-cells-loss)). Nothing
recovers on its own across a cell's loss: an operator decides, for that
loss, with two annotations on the `ComputeCell`. Both name the **loss
ID**, a UUID; an annotation naming an earlier loss does nothing. To edit the
`ComputeCell` is not enough for them: they take the verb `confirm-exclusion` on
`computecells` in `compute.ectobase.dev`, which a cluster admin has
([RBAC](rbac.md)).

Keep the duration of the Lease and its grace period together above 60 seconds, for a cell
(`--heartbeat-duration` and `--cell-grace`) as for a host (`--lease-duration` and
`hostGracePeriod`). If a connection goes silent without being closed, because the machine
behind it died for example, a healthy cell or host renews nothing until its client gives the
connection up, which takes up to 55 seconds. With a shorter time it would be declared lost.
A cell has 40 s and 5 min by default, a host 40 s; its grace period has no default, and the
guide uses 2 min.

What you see:

- the `ComputeCell` is `Lost=True/HeartbeatLost`, its message starting
  `loss <ID>:`;
- each Machine placed on it reports `Recovery=False/AwaitingExclusion`.

The cell itself notices nothing: it goes on running, starting and recovering
its Machines.

Read the loss ID from the condition or from the Lease that decides it:

```sh
kubectl get computecell C -o jsonpath='{.status.conditions[?(@.type=="Lost")].message}'
kubectl -n ectobase-cells get lease cell-C -o jsonpath='{.metadata.annotations.compute\.ectobase\.dev/lost}'
```

Never remove the Lease's `compute.ectobase.dev/lost` marker by hand, and do not delete
a Lease that has it: both take the loss back without a readmission. The readmission
below removes the marker, after its checks.

### The cell is healthy again: readmit it

A partition healed, and the cell's Machines kept running there. Readmit
it without recovering anything:

1. Check that the cell is `Connected=True` again and that you did not
   confirm its exclusion for this loss (no Machine of it was recovered
   elsewhere).
2. Readmit it:

   ```sh
   kubectl annotate computecell C compute.ectobase.dev/readmit=<ID>
   ```

3. `Lost` clears, and central places Machines on the cell again.

The readmission waits, and `Lost`'s message says why, while a Machine
whose current epoch is on the cell has a Fence in progress: its recovery
from this loss is not over.

### The cell failed: confirm its exclusion, recover, then readmit

1. Make sure nothing of the cell executes any more: power its hosts off,
   or cut them off from storage and the network. The confirmation is your
   claim; nothing checks it.
2. Confirm the exclusion of this loss:

   ```sh
   kubectl annotate computecell C compute.ectobase.dev/exclusion-confirmed=<ID>
   ```

3. Central fences each Machine placed on the cell (`CellLost`), and starts it in another
   cell that takes it. Nobody in the lost cell is asked. Each storage and network provider
   cuts off the old runs of these Machines. The Fence also names storage addresses, for a
   storage that cuts off whole hosts: those of the Machine's host, and for a delegated
   Machine those of all the cell's hosts, as it may run on any of them. A Machine that no
   other cell takes starts in this one again after the readmission.

   One Fence names at most 16384 addresses, enough for 1000 hosts with 16 each. If the
   cell states more, there is no Fence, and the `Recovery` condition of its delegated
   Machines is `AwaitingOperator` and says how many there are. If only an earlier epoch
   of a Machine is still there, as after a live move, an event on the Machine says so.
   Only a cell with more than 1000 hosts of 16 addresses each states so many honestly.
   Otherwise
   [shut the cell out](#shutting-out-a-cell-that-somebody-has-taken-over) if you have not,
   so that it cannot write them again. Then remove from central the addresses that no host
   of the cell has. If you do not know which these are, remove all of them: central then
   relies on your word alone that its hosts are off.

   ```sh
   kubectl patch computecell C --subresource=status --type=merge -p '{"status":{"hosts":null}}'
   kubectl get machineinstances -A -l runtime.ectobase.dev/cell=C --no-headers \
     -o custom-columns=NS:.metadata.namespace,NAME:.metadata.name |
   while read -r ns name; do
     kubectl -n "$ns" patch machineinstance "$name" --subresource=status --type=merge \
       -p '{"status":{"hostAddresses":null}}' </dev/null
   done
   ```

   Central tries again within 30 seconds.
4. When the cell comes back, its broker reconnects and deletes the copies
   central retired, and the cell stops what still runs of them. Until then it
   runs without its disks and its network. Check in the cell that none of the
   recovered epochs remains:

   ```sh
   kubectl get machineinstances -A
   ```

5. Readmit it (`compute.ectobase.dev/readmit=<ID>`, as above). It waits
   for the Machines whose current epoch is still on the cell with a Fence
   in progress: recover or delete them first. Readmission never brings an
   obsolete copy back: its epochs stay fenced at the providers.
6. With Ceph and evpn the hosts can take new work at once. What cut off the old runs stays
   on Ceph's blocklist for a while, and blocks no host and no new disk. The provider removes
   it by itself once no old client can write any more, after about 3 to 4 hours (from
   Ceph 20.2.4). If it cannot, `ectobase_ceph_fence_removal_held` is above 0, and the Ceph
   provider's operations guide says why, and how to end one by hand with
   `fence release`. Never edit the blocklist itself: the provider puts the entry back, opens
   an integrity incident and refuses new storage access.

### Shutting out a cell that somebody has taken over

Whoever controls a cell has its identity in central, and can keep its heartbeat going. So
the cell does not become Lost by itself, and without a loss nobody can confirm its
exclusion. Take its identity away first:

1. Close central to it, and stop placement there. `revoked` closes Ectobase's API and denies it
   every new certificate. The higher number takes the right to renew the heartbeat from the
   certificate that it has:

   ```sh
   kubectl get computecell C -o jsonpath='{.spec.credentialGeneration}'   # N; empty is 0
   kubectl patch computecell C --type=merge -p '{"spec":{"revoked":true,"credentialGeneration":N+1}}'
   ```

2. Check that the heartbeat has ended. This takes about
   a minute with the defaults, and up to two and a half with a longer
   `--heartbeat-duration`:

   ```sh
   kubectl wait computecell C --for=condition=Connected=False --timeout=3m
   ```

   If `Connected` does not turn `False`, look whether the RoleBinding
   `cell-C-heartbeat` in `ectobase-cells` has the new number: the controller manager writes it.
3. Wait for `Lost`. It comes `--cell-grace` after the last renewal ran out, so after about 7
   minutes at the latest with the defaults. Do not reset the cell's registration before
   that: a cell that is not registered does not become Lost.
4. Power its hosts off, or cut them off from storage and the network. Until central has
   fenced its Machines, the cell can go on running them, and it can start and recover
   those that are delegated to it.
5. Confirm the exclusion, as in [The cell
   failed](#the-cell-failed-confirm-its-exclusion-recover-then-readmit). Central then
   fences the Machines and starts them in other cells, and asks nobody in the lost cell.

Do not readmit such a cell. When nothing is on it any more, set its lifecycle to
`Draining`, then to `Retired`, and delete the ComputeCell. If you set the cell up again,
do so as a new cell with a new CA: with the key of the old one, somebody can still speak for
its hosts and administrators.
