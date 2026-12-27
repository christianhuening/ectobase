---
title: "Remove or lose a host"
description: "Taking a host out on purpose, and what to do when hosts are lost"
---

# Remove or lose a host

## Removing a host

A cell admin takes a host out of a cell in this order:

1. Drain it, and wait until all VMs have left:

   ```sh
   kubectl patch host <host> --type=merge -p '{"spec":{"drain":true}}'
   kubectl wait host/<host> --for=condition=Drained --timeout=1h
   ```

2. Shut the machine down. If it stays on, its computelet registers the host again within
   seconds, as a new one that is not drained and takes VMs.
3. Delete the Host: `kubectl delete host <host>`. What else is left of the host is in
   [After a host is gone for good](cleanup.md#after-a-host-is-gone-for-good).

The cell refuses the deletion while the host is in service, and while an instance, a grant
that the host holds, or a Fence still depends on it. The message names one of each.

**A lost host** cannot be drained. Its VMs are recovered first, and its Host can be deleted
once each of them is cut off and no Fence blocks the host any more. If the machine is off for
good, [confirm that](#confirming-that-a-lost-host-is-off) on the Fences that say `Stands`, and
delete them. Their label is `runtime.ectobase.dev/host=<host>`. A Fence with `Lifted=True` that
stays on record until the host let go is no obstacle: it goes with the Host.

**By force**, if you cannot wait. The order names the UID of this one registration of the host:

```sh
uid=$(kubectl get host <host> -o jsonpath='{.metadata.uid}')
kubectl annotate host <host> runtime.ectobase.dev/force-delete=$uid --overwrite
kubectl delete host <host>
```

Only a cell admin can do that. The log of the cell's apiserver says who did, and what still
depended on the host. Make sure that the machine is off. From the deletion on, the host counts
as lost, whatever its Lease says, and there is no way back:

- The VMs that it had are cut off and recovered on other hosts, as after any loss of a host.
  Nobody has to confirm that the host is off, unless a backend would ask for that after any
  other loss as well. The Machine then shows `Recovery=False/Fencing`, with the cell and the
  Fence there. That [many hosts are lost](#many-hosts-lost-at-once) holds none of them back.
- The Host stays until all of them are cut off, as the Fences need its addresses. It is
  `Lost=True/HostDeleted` meanwhile, and the message says what it waits for. Then it goes by
  itself. The cell controller manager does all of this, so nothing happens while that is away.
  To have the Host gone at once all the same, take the finalizer
  `runtime.ectobase.dev/host-cut-off` off it. A Fence that is made after that has no address,
  and a storage that cuts off by address waits until you
  [confirm on the Fence](#confirming-that-a-lost-host-is-off) that the host is off.
- A Fence that blocks the host stays until you [end it](fences.md#ending-a-fence-early): once the Host is
  gone, nobody can say any more that the host let go. Until then a machine that joins again
  with that address cannot use the volumes that it had.
- If the machine was on, or comes back, restart it before it joins again: nobody ends its old
  VMs ([A host whose generation has ended](repair-host.md#a-host-whose-generation-has-ended)).

## Many hosts lost at once

If more than half of a cell's hosts stop renewing their Leases, and more than one,
the cell has more likely lost its own network than its hosts, and the VMs still run
there. So no recovery starts in the cell, neither by central nor by the cell itself,
and nobody is cut off. Each Machine on a lost host says so:

- `Recovery=False/HostsLost`, with how many of the cell's hosts are lost;
- if its cell runs it, also `LocalRecovery=False/HostsLost`.

It goes on by itself once at least half of the hosts work: the Machines on the hosts
that stay away are recovered, and the VMs on the others never stopped. After a change
of the broker's leader it can also hold for a few seconds, until the new leader has
seen the hosts renew.

A drained host in such a cell still works, and its VMs run on. After 30 s, a Machine that
the cell runs says `NoPlaceInCell` and asks central for a place in another cell.

If the hosts do not come back, choose one:

- **They are gone for good:** delete their Hosts in the cell, [by force](#removing-a-host), as
  nothing of them is cut off yet. Their Machines are
  recovered, and those of the other lost hosts as soon as no more than half of the
  hosts left are lost. A Host that is being deleted does not count.

  If such a host comes back after all, boot it before it joins again: the cell knows
  nothing of its old VMs any more, so nobody ends them there
  ([foreign machines](repair-host.md#uncertain-operations-and-foreign-machines)).

- **Some Machines cannot wait, or all of them:** give them a new place, in central. One
  command does as many as its label selector names:

  ```sh
  kubectl -n <namespace> annotate machines -l <selector> \
    compute.ectobase.dev/reschedule="$(date +%s)" --overwrite
  ```

  This cuts off and recovers these Machines alone. The others wait on, also those on the
  same hosts: if a host comes back, it ends only the VMs that were recovered, and keeps
  the rest.

  Any value will do, but only a new one counts, set after the Machine showed
  `HostsLost`. An older one was the order for a planned move, and never cuts a host off.
  If central does not reach the cell, it cannot know that the hosts are lost: set another
  value once the ComputeCell is `Connected` again and the Machines show `HostsLost`.

  A Machine that was leaving its host already, and shows `Releasing`, takes no
  `reschedule`. If its host does not let go, annotate
  `compute.ectobase.dev/recover=<epoch>`: that cuts off this Machine too.

A host counts from the end of its Lease on, not only once it is Lost. So hosts that
vanish within one `hostGracePeriod` of each other are counted together. If they vanish
further apart, the first ones, up to half of the cell, are recovered as usual before
the rest is held.

## Confirming that a lost host is off

A Fence with `spec.hostExclusionRequired` waits until each provider that
needs it has excluded the host. If one cannot, it waits for your word. The
Machine's `Recovery` names the host on which the VM may still run, as far as
central knows it, and what is cut off already.

1. Make sure that the host is off, or was restarted since: nothing that ran on
   it may run any more. Nothing checks this. If a VM still runs there, two
   write to the same volume, or use the same MAC and IP address. A host that is
   only disconnected may come back with its VMs, so switch it off first.
2. Annotate the Fence with your evidence. Without a value the annotation
   confirms nothing:

   ```sh
   kubectl -n <namespace> annotate fence <fence> \
     runtime.ectobase.dev/host-exclusion-confirmed="powered off, ticket 4711"
   ```

The Machine's `Recovery` names the Fence. It is called
`<machine>.e<epoch>.<beginning of the Machine's UID>`.

The providers then enforce the Fence, and the Machine recovers. What they cut
off already stays cut off. A cell's own Fence has the same annotation, in the
cell. Asking for the recovery with `compute.ectobase.dev/recover` does not
replace it: the `Manual` Fence of a lost host waits too.

The word counts for this Fence alone. With it you can also [end the Fence
early](fences.md#ending-a-fence-early).
