---
title: "Restore a database"
description: "Bringing back a cell's etcd or central's database without starting a VM twice"
---

# Restore a database

## Restoring a cell's etcd

The cell detects no restore by itself: a restored record may claim to be
consistent while it lacks entries for machines that ran after the
snapshot. After **any** restore of the cell's etcd, this procedure is
mandatory, before anything else of the cell runs again:

1. **Establish the barrier.** Start the cell-apiserver only. As a cell
   admin, run:

   ```sh
   KUBECONFIG=cell-admin.kubeconfig hack/cell-restore-quarantine.sh "restored from <snapshot>"
   ```

   It sets `CellConfiguration` `spec.restore.phase` to `Establishing`
   (the broker then neither delivers nor reflects), sets `restorePending`
   on every `HostAllocation` (with an `InventoryPending` quarantine where
   the record has none), creates a quarantined, `restorePending` record
   for every Host without one, repeats until every Host is covered, and
   sets the phase to `Established`. It runs the `restore-quarantine`
   subcommand of `ectobase-cell-scheduler` (`CELL_SCHEDULER` names the
   binary). Every step is idempotent and lowers no barrier: if the script
   is interrupted, run it again. While `spec.restore` is present, every
   record the scheduler creates is `restorePending` too.
2. **Start the processes.** The broker resumes once the phase is
   `Established`. Each computelet starts a new session and reports a
   fresh inventory. The scheduler places nothing until its first sweep
   has classified every host.
3. **Reconcile.** Unexplained bindings become `MissingReservation`
   (repair them as above), unexplained machines `ForeignMachines`. A host
   that works under a newer name than the restored one says so by
   [ending the restored name](repair-host.md#a-host-whose-generation-has-ended).
4. **Resolve** with the host's operator wherever the evidence is
   incomplete: an unavailable runtime, an incomplete inventory, unresolved
   operations (`ectobase-computelet journal resolve`).
5. **Clear** `restorePending` per host as a cell admin. While a record is
   `restorePending` the scheduler keeps its quarantine standing: it drops
   each inventory reason whose evidence holds, but never the last reason,
   and never clears the quarantine. The cell refuses any clear of that
   quarantine, the scheduler's or an admin's, that does not also lower
   `restorePending`. The cell admits the restore clear only while the
   record is quarantined and that quarantine is clearable: the host is
   consistent, and the inventory of its current session is complete and
   echoes the quarantine's nonce. Clear the quarantine in the same write,
   or lower `restorePending` alone and let the scheduler clear the
   quarantine after. The scheduler can keep running throughout. When no
   record is `restorePending`, remove `spec.restore` from the
   `CellConfiguration`.

What this means for the guests that run: on a host that restarted, or
returned from a loss, after the snapshot was taken, the restored cell shows
the host's old name. The host ends that name and lets go of everything that
the cell's instances explain, so **the guests there that the cell still knows
are stopped**, and their Machines start again. Those that it does not know go on, and keep the host from taking
anything new, until you end them. On a host that still works under the name of
the snapshot, the guests run on.

If a host's journal was lost as well, run `ectobase-computelet journal init` and
then restart the host. Without its journal the computelet does not see that the
restored name is an old one, and would work under it.

A restored record admits no reservation, NIC grow or bind until step 5.
Until then the cell also gives no delegated Machine back to central for want of room, as
the Machine may run on one of its hosts without the restored cell knowing it. Such a
Machine waits, with `HostScheduled=False/AllocationQuarantined` on its execution. If the
cell still has no room after step 5, it gives the Machine back.
Skipping step 1 leaves the cell placing against records that may miss
running machines until the next sweep and inventory.

## Restoring central's database

A central that was only down and comes back with its data needs nothing:
its cells go on.

**Restoring central's database from an older backup is a disaster-recovery
operation.** Once it is activated, the restored central is authoritative
([Who decides](../how-it-works/state.md#who-decides)): a Machine it does not
contain, because it was created after the backup, is shut down, and so is
an execution it knows only in an earlier epoch. Nothing recognizes a
restore, and no cell adopts or keeps such a VM on its own.

| Resource of a Machine the restored central does not contain | What should happen | This version |
|---|---|---|
| running VM, instance in the cell | shut down, removed | the cell's broker deletes the copy, the host stops the VM |
| ephemeral disk, host reservation | released after the teardown | released by the cell |
| persistent volume | kept, as orphaned | kept at the backend; nothing lists it |
| storage credential | revoked | **stays**, until an operator fences or removes it at the backend |
| network attachment | withdrawn | **stays announced**, until an operator removes it at the provider |
| IP and MAC address | released after the teardown or an exclusion | **stay leased**, so they are not reused |

The last three stay because a provider releases a grant when central
deletes it, and the restored central never had it. That errs on the safe
side: nothing is reused, but it needs cleaning up by hand.

The providers' records are not part of central's database. evpn keeps its
leases and address claims in Kubernetes objects of its own, and checks
them before it allocates; Ceph's are in the Ceph cluster. Restoring only
central's database frees nothing there. If a provider's records are rolled
back too, an address can be allocated again while a VM that is not stopped
yet still uses it: do not create Machines before every cell has converged.

**To preserve VMs created after the backup**, decide so before central is
activated. Stop central's controller manager
(`<release>-controller-manager`) and the broker of every cell
(`<release>-broker`, in the cell's cluster) before the restored API can be
reached, and keep a cell whose broker you cannot stop away from it. Then
compare each cell's `MachineInstance`s with central's: a copy whose label
`runtime.ectobase.dev/central-uid` is not the UID of the central instance
of its name is shut down as soon as that cell's broker runs. Meanwhile
running guests keep running, but nothing gated (a start, a new binding)
goes ahead. There is no tool yet that adopts such an instance; controlled
recovery is planned for [M6](../contribute/roadmap.md#m6-engineering-preview).

Do not delete a volume at a backend because the restored central does not
know it: keep it until someone decides about it.
