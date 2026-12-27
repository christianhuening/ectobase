---
title: "A lost cell"
description: "When a cell counts as lost, how to exclude it, and how to take it back"
---

# A lost cell

This page is for a cell that central no longer hears from. **Central recovers nothing by itself across the
loss of a cell.** The cell's Machines usually run on, and only an operator can know whether they do. So
there is a decision for you to make: take the cell back, or confirm that nothing runs there any more.

| What you see | Read |
|---|---|
| `Lost=True/HeartbeatLost` on a ComputeCell, or `Recovery=False/AwaitingExclusion` on Machines | [What to do](#a-lost-cell-confirming-exclusion-and-readmitting) |
| the cell is `Lost=True`, and `Connected=True` again | [Readmit it](#the-cell-is-healthy-again-readmit-it) |
| the cell is gone, or its hosts are off | [Confirm its exclusion](#the-cell-failed-confirm-its-exclusion-recover-then-readmit) |
| the message of `Lost` says "its readmission waits" | [The readmission waits](#the-readmission-waits) |
| `Recovery=False/AwaitingOperator`, and the message counts the addresses of a cell's hosts | [Too many addresses](#too-many-addresses) |
| somebody else controls the cell | [Shut it out](#shutting-out-a-cell-that-somebody-has-taken-over) |
| `Recovery=False/HostsLost` | hosts are lost, not the cell: [Many hosts lost at once](remove-host.md#many-hosts-lost-at-once) |

All commands here are for central, unless a step says "in the cell".

## A cell's loss

A cell renews a heartbeat Lease in central (`cell-<cell>` in the namespace `ectobase-cells`). Central
declares the cell lost when that Lease has been expired for `--cell-grace`: with the defaults, a Lease of 40
seconds and a grace of 5 minutes.

**What a loss changes for the VMs: nothing.** The cell itself does not notice it. It goes on running,
starting, moving and recovering its Machines, as it needs only what it has
([Activation needs an allocation](hosts.md#activation-needs-an-allocation)).

**What it changes in central:** nothing fences, recovers or moves away a Machine that is placed on the cell,
also if you order it with `compute.ectobase.dev/recover`. A Fence that was made before the loss completes as
it would. No new Machine is placed there.

**What ends a cell's right to run a Machine** is central's Fence at the storage and network providers. It
covers all epochs that the cell was given. Central gives the Machine to another cell only after every
provider confirmed it. No clock takes part in that: a cell that comes back late, or never heard of its loss,
writes nothing any more.

!!! note "If you change the times"

    Keep the duration of the Lease and its grace period together above 60 seconds, for a cell
    (`--heartbeat-duration` and `--cell-grace`) as for a host (`--lease-duration` and `hostGracePeriod`).
    If a connection goes silent without being closed, a healthy cell or host renews nothing until its client
    gives the connection up, which takes up to 55 seconds. With a shorter time it would be declared lost. A
    host has 40 seconds by default. Its grace period has no default, and the guide uses 2 minutes.

## A lost cell: confirming exclusion and readmitting

**You see** `Lost=True/HeartbeatLost` on the ComputeCell, its message starting with `loss <ID>:`. Each Machine
placed on it says `Recovery=False/AwaitingExclusion`, and names the annotation. **It does not end by itself**,
also not when the cell is connected again.

1. Read the ID of this loss. An order that names an earlier loss does nothing.

    ```sh
    kubectl get computecell C -o jsonpath='{.status.conditions[?(@.type=="Lost")].message}'
    ```

2. Find out whether the cell still runs, and choose:

    | What you find | What to do |
    |---|---|
    | the cell works, and only its connection to central was away | [Readmit it](#the-cell-is-healthy-again-readmit-it). No VM is touched |
    | the cell will be back soon | Wait. Its VMs run meanwhile. Then readmit it |
    | the cell is gone, or its VMs have to run elsewhere now | [Confirm its exclusion](#the-cell-failed-confirm-its-exclusion-recover-then-readmit) |

Both orders are annotations on the ComputeCell. They take the verb `confirm-exclusion` on `computecells` in
`compute.ectobase.dev`, which a cluster admin has and a cell never gets ([Access rights](rbac.md)).

!!! warning "Leave the heartbeat Lease alone"

    The loss is recorded on it, as `compute.ectobase.dev/lost` and `compute.ectobase.dev/lost-at`. Never
    remove these by hand, and do not delete a Lease that has them: both take the loss back without the
    checks of a readmission.

### The cell is healthy again: readmit it

Use this if the cell's Machines kept running there. Nothing is recovered.

1. Check that the cell is `Connected=True` again.
2. Check that you did not confirm its exclusion for this loss, so that no Machine of it was recovered
    elsewhere.

3. Readmit it. `ectoctl` finds the ID of the loss, checks step 1, asks, and waits until it is over:

    ```sh
    ectoctl readmit C
    ```

    With `kubectl`:

    ```sh
    kubectl annotate computecell C --overwrite compute.ectobase.dev/readmit=<ID>
    ```

4. It is over when the condition `Lost` is gone. Central then places Machines on the cell again.

#### The readmission waits

**You see** that `Lost` stays, and its message says "its readmission waits: Machine …, whose current epoch …
is on the cell, has fence … in progress". The recovery of that Machine from this loss is not over. **It goes
on by itself** once the Fence is over and the Machine is at its next epoch. If the Fence does not end, see
[Recovery and fences](fences.md), or delete the Machine.

### The cell failed: confirm its exclusion, recover, then readmit

!!! danger "What must be true before you confirm"

    **Nothing of the cell runs any more, or can reach the storage and the network:** every host of it is
    powered off, or is cut off from both. The confirmation is your claim, and nothing checks it. A storage
    that cannot end a client by itself relies on it alone. If a VM still runs and reaches its disk, two VMs
    write to it, and the data is destroyed.

1. Power the cell's hosts off, or cut them off from the storage and the network. Check that it happened.
2. Confirm the exclusion of this loss:

    ```sh
    kubectl annotate computecell C --overwrite compute.ectobase.dev/exclusion-confirmed=<ID>
    ```

3. Wait. Central fences each Machine placed on the cell (reason `CellLost`), and starts it in another cell
    that takes it. Nobody in the lost cell is asked. A Machine that no other cell takes starts in this one
    again after the readmission.

    ```sh
    kubectl get machines -A
    ```

    A Machine is well again when `Recovery` is `True/Recovered`.

4. When the cell comes back, its broker reconnects and deletes the copies that central retired, and the
    cell stops what still runs of them. Until then it runs without its disks and its network. Check in the
    cell that none of the recovered epochs remains:

    ```sh
    kubectl get machineinstances -A    # in the cell
    ```

5. Readmit the cell, [as above](#the-cell-is-healthy-again-readmit-it). It never brings an obsolete copy
    back: its epochs stay fenced at the providers.

6. The hosts can take new work at once with Ceph and evpn. What cut off the old runs stays on Ceph's
    blocklist for a while, and blocks no host and no new disk. The provider removes it by itself after about
    3 to 4 hours (from Ceph 20.2.4). If `ectobase_ceph_fence_removal_held` is above 0, the Ceph provider's
    operations guide says why, and how to end an entry by hand with `fence release`. **Never edit the
    blocklist itself:** the provider puts the entry back, opens an integrity incident and refuses new storage
    access.

#### Too many addresses

**You see** `Recovery=False/AwaitingOperator` with "epoch … is not fenced: cell C states … addresses of its
hosts, and a Fence names at most 16384". If only an earlier epoch of a Machine is still there, as after a live
move, an event on the Machine says so instead.

**It means** that central makes no Fence, for a storage that cuts off whole hosts by address. The Fence of a
Machine names the addresses of all the cell's hosts, as the Machine may run on any of them. 16384 is enough
for 1000 hosts with 16 addresses each. Unless your cell is larger, it stated addresses that are not its own.
**This does not end by itself.**

1. [Shut the cell out](#shutting-out-a-cell-that-somebody-has-taken-over) if you have not, so that it cannot
    write them again.

2. Remove from central the addresses that no host of the cell has. If you do not know which these are, remove
    all of them:

    ```sh
    kubectl patch computecell C --subresource=status --type=merge -p '{"status":{"hosts":null}}'
    kubectl get machineinstances -A -l runtime.ectobase.dev/cell=C --no-headers \
      -o custom-columns=NS:.metadata.namespace,NAME:.metadata.name |
    while read -r ns name; do
      kubectl -n "$ns" patch machineinstance "$name" --subresource=status --type=merge \
        -p '{"status":{"hostAddresses":null}}' </dev/null
    done
    ```

    **If you remove all, central relies on your word alone that its hosts are off.**

3. Central tries again within 30 seconds.

## Shutting out a cell that somebody has taken over

Whoever controls a cell has its identity in central, and can keep its heartbeat going. So the cell does not
become `Lost` by itself, and without a loss nobody can confirm its exclusion. **Until central has fenced its
Machines, the cell can go on running, starting and recovering them.** Take its identity away first:

1. Close central to it, and stop placement there. `revoked` closes ectobase's API and denies the cell every
    new certificate. The higher number takes the right to renew the heartbeat from the certificate that it has:

    ```sh
    kubectl get computecell C -o jsonpath='{.spec.credentialGeneration}'   # N; empty is 0
    kubectl patch computecell C --type=merge -p '{"spec":{"revoked":true,"credentialGeneration":<N+1>}}'
    ```

2. Check that the heartbeat has ended. This takes about a minute with the defaults, and up to two and a half
    with a longer `--heartbeat-duration`:

    ```sh
    kubectl wait computecell C --for=condition=Connected=False --timeout=3m
    ```

    If `Connected` does not turn `False`, look whether the RoleBinding `cell-C-heartbeat` in `ectobase-cells`
    has the new number. The controller manager writes it.

3. Wait for `Lost`. With the defaults it comes after about 7 minutes at the latest. **Do not reset the cell's
    registration before that:** a cell that is not registered does not become `Lost`.

4. Power its hosts off, or cut them off from the storage and the network.
5. [Confirm the exclusion](#the-cell-failed-confirm-its-exclusion-recover-then-readmit). Central then fences
    the Machines and starts them in other cells.

**Do not readmit such a cell.** When nothing is on it any more, set `spec.lifecycle` to `Draining`, then to
`Retired`, and delete the ComputeCell. If you set the cell up again, do so as a new cell with a new CA: with the
key of the old one, somebody can still speak for its hosts and administrators.
