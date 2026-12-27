---
title: "Remove or lose a host"
description: "Taking a host out on purpose, and what to do when hosts are lost"
---

# Remove or lose a host

This page is for taking a host out of a cell, and for hosts that died. **When a single host is lost, you do
not have to do anything for its VMs:** the cell cuts them off and starts them on other hosts by itself. You
are needed when a storage cannot tell whether a lost host still writes, when most of a cell is lost, and to
delete the `Host` of a machine that does not come back.

| What you see, or want | Read |
|---|---|
| you want to take a host out of service | [Removing a host](#removing-a-host) |
| `kubectl delete host` is refused with "something still depends on host" | [The deletion is refused](#the-deletion-is-refused) |
| the machine is gone for good, and you cannot wait | [Deleting a Host by force](#deleting-a-host-by-force) |
| `Recovery=False/HostsLost` on Machines | [Many hosts lost at once](#many-hosts-lost-at-once) |
| `Recovery=False`, and the message asks for `runtime.ectobase.dev/host-exclusion-confirmed` | [Confirming that a lost host is off](#confirming-that-a-lost-host-is-off) |
| a drain that does not end | [A drain that does not go on](machines.md#a-drain-that-does-not-go-on) |

`Host` objects are in the cell. The commands for them need a cell admin's kubeconfig.

## Removing a host

1. Drain it, and wait until all VMs have left:

    ```sh
    ectoctl host drain <host>
    ```

    With `kubectl`:

    ```sh
    kubectl patch host <host> --type=merge -p '{"spec":{"drain":true}}'
    kubectl wait host/<host> --for=condition=Drained --timeout=1h
    ```

    `Drained=False/Draining` says how many instances are still there. If the number does not go down, see
    [A drain that does not go on](machines.md#a-drain-that-does-not-go-on).

2. Shut the machine down. **Do not skip this.** If it stays on, its computelet registers the host again
    within seconds, as a new one that is not drained and takes VMs.

3. Delete the Host:

    ```sh
    kubectl delete host <host>
    ```

4. Remove what else is left of it: [After a host is gone for good](cleanup.md#after-a-host-is-gone-for-good).

### The deletion is refused

**You see** "something still depends on host …" with one thing of each kind. **Most of them go by
themselves.** Delete the Host again once they are gone.

| The message says | What to do |
|---|---|
| "it is in service: set spec.drain …" | Drain it first, as above |
| "the instance … of the Machine … is on it", or "it holds the VolumeAttachment …" (or NetworkAttachment) | Wait until the host is `Drained`. If the host is lost, wait until that is cut off |
| "a place is reserved for the instance …" | Wait until the instance is bound, or goes elsewhere |
| "the Fence … is not over" | See below |

**A lost host** cannot be drained. Its VMs are recovered first, and its Host can be deleted once each of
them is cut off and no Fence blocks the host any more:

1. List the Fences of the host, in the cell:

    ```sh
    kubectl get fences -A -l runtime.ectobase.dev/host=<host>
    ```

2. If the machine is off for good, [confirm that](#confirming-that-a-lost-host-is-off) on the ones whose
    condition `Lifted` says `Stands`, and delete them.

3. Delete the Host.

A Fence with `Lifted=True` that stays on record until the host let go is no obstacle: it goes with the Host.

### Deleting a Host by force

Use this if the machine is gone for good and you cannot wait. Only a cell admin can do it.

!!! danger "The machine must be off, and there is no way back"

    From the deletion on, the host counts as lost, whatever its Lease says, and its VMs are cut off and
    started elsewhere. If the machine is on, its old VMs run on there, without anybody who ends them, and
    the last writes of its guests may be missing. Make sure that the machine is off, and restart it before
    it ever joins again.

1. Give the order. It names the UID of this one registration of the host:

    ```sh
    uid=$(kubectl get host <host> -o jsonpath='{.metadata.uid}')
    kubectl annotate host <host> runtime.ectobase.dev/force-delete=$uid --overwrite
    kubectl delete host <host> --wait=false
    ```

2. Wait until the Host is gone. Until then it is `Lost=True/HostDeleted`, and the message says what it
    waits for:

    ```sh
    kubectl wait host/<host> --for=delete --timeout=10m
    ```

What happens meanwhile:

- **Its VMs are cut off and recovered on other hosts**, as after any loss of a host. Their Machines show
  `Recovery=False/Fencing`, with the cell and the Fence there. Nobody has to confirm that the host is off,
  unless a backend would ask for that after any other loss as well. That
  [many hosts are lost](#many-hosts-lost-at-once) holds none of them back.
- **The Host stays until all of them are cut off**, as the Fences need its addresses. Then it goes by
  itself. The cell controller manager does all of this, so nothing happens while that is away.
- **A Fence that blocks the host stays** until you [end it](fences.md#ending-a-fence-early): once the Host
  is gone, nobody can say any more that the host let go. Until then a machine that joins again with that
  address cannot use the volumes that it had.
- The log of the cell's apiserver says who forced it, and what still depended on the host.

If the host was on after all, or comes back without a restart, see
[A host whose generation has ended](repair-host.md#a-host-whose-generation-has-ended).

!!! warning "Do not take the finalizer off unless you must"

    To have the Host gone at once all the same, a cell admin can take the finalizer
    `runtime.ectobase.dev/host-cut-off` off it. A Fence that is made after that has no address, and a
    storage that cuts off by address waits until you
    [confirm on the Fence](#confirming-that-a-lost-host-is-off) that the host is off.

## Many hosts lost at once

**You see** `Recovery=False/HostsLost` on the Machines of the lost hosts, with how many of the cell's hosts
are lost. Their assignments say `LocalRecovery=False/HostsLost`.

**It means** that more than one host, and more than half of the cell's, stopped renewing their Leases. The
cell has then more likely lost its own network than its hosts, and the VMs still run there. So no recovery
starts in the cell, neither by central nor by the cell itself, and nobody is cut off.

**It goes on by itself once at least half of the hosts work.** The Machines on the hosts that stay away are
recovered, and the VMs on the others never stopped. After a change of the cell controller manager's leader
it can also hold for a few seconds, until the new leader has seen the hosts renew.

1. Look at the cell's own network, its API server and its power first. Bring the hosts back if you can.
2. If they do not come back, choose one:

    - **The hosts are gone for good:** delete their Hosts in the cell,
      [by force](#deleting-a-host-by-force), as nothing of them is cut off yet. Their Machines are
      recovered, and those of the other lost hosts as soon as no more than half of the hosts left are lost.
      A Host that is being deleted does not count.
    - **Some or all Machines cannot wait:** give them a new place, in central. One command does as many as
      its label selector names:

        ```sh
        kubectl -n <namespace> annotate machines -l <selector> \
          compute.ectobase.dev/reschedule="$(date +%s)" --overwrite
        ```

        This cuts off and recovers these Machines alone. The others wait on, also those on the same hosts:
      if a host comes back, it ends only the VMs that were recovered, and keeps the rest.

3. It is over when `Recovery` is `True/Recovered`.

!!! danger "Both choices cut VMs off that may still run"

    They lose the writes that have not arrived at the storage. No second VM can write, as the storage and
    the network confirm the cut first.

Why a `reschedule` may do nothing:

- **It was set before the Machine showed `HostsLost`.** Such a value was the order for a planned move, and
  never cuts a host off. Set a new value.
- **Central does not reach the cell.** It cannot know then that the hosts are lost. Set another value once
  the ComputeCell is `Connected` again and the Machines show `HostsLost`.
- **The Machine was leaving its host already**, and shows `Releasing`. If its host does not let go,
  [order the recovery of the epoch](machines.md#order-the-recovery-of-an-epoch): that cuts off this Machine
  too.

What counts as lost here: a host counts from the end of its Lease on, not only once it is `Lost`. So hosts
that vanish within one `hostGracePeriod` of each other are counted together. If they vanish further apart,
the first ones, up to half of the cell, are recovered as usual before the rest is held.

A drained host in such a cell still works, and its VMs run on. After 30 seconds, a Machine on it says
`NoPlaceInCell` and asks central for a place in another cell.

If a host whose Host you deleted comes back after all, boot it before it joins again: the cell knows nothing
of its old VMs any more, so nobody ends them there
([foreign machines](repair-host.md#uncertain-operations-and-foreign-machines)).

## Confirming that a lost host is off

**You see** `Recovery=False/Fencing` or `FenceFailed`, and the message asks you to annotate a Fence with
`runtime.ectobase.dev/host-exclusion-confirmed=<evidence>`. It names the Fence, the host on which the VM may
still run, as far as that is known, and what is cut off already.

**It means** that a storage cannot cut the lost host off for sure, for example because the Fence names no
address of it (`spec.hostExclusionRequired`). **It does not end by itself, unless the host comes back and
lets go.** It waits for your word.

!!! danger "What must be true before you confirm"

    **The host is switched off, or it was restarted since it was lost, so that no VM that ran there runs any
    more.** Nothing checks this. If a VM still runs there, two VMs write to the same volume, which destroys
    the data, or use the same MAC and IP address. A host that is only disconnected may come back with its
    VMs: switch it off first.

1. Switch the host off, or restart it, and check that it happened.
2. Say so on the Fence, with your evidence. If the message says "in cell C", the Fence is in that cell.
    `ectoctl` asks you to confirm the statement above, and waits until the Fence is `Complete`:

    ```sh
    ectoctl -n <namespace> confirm-off <fence> --evidence "powered off, ticket 4711"
    ```

    With `kubectl` it is an annotation. An empty value confirms nothing:

    ```sh
    kubectl -n <namespace> annotate fence <fence> \
      runtime.ectobase.dev/host-exclusion-confirmed="powered off, ticket 4711"
    ```

3. The Fence becomes `Complete`, and the Machine recovers. What the providers cut off already stays cut
    off.

In central this takes the verb `confirm-exclusion` on `fences` ([Access rights](rbac.md)), and in a cell a
cell admin.

The word counts for this Fence alone, so do the same for each Fence of the host that asks. With it you can
also [end the Fence early](fences.md#ending-a-fence-early).

An order to recover the Machine (`compute.ectobase.dev/recover`) does not replace the confirmation: the
Fence that it makes waits for a lost host too.
