---
title: "Restore a database"
description: "Bringing back a cell's etcd or central's database without starting a VM twice"
---

# Restore a database

A backup of etcd is older than what runs. If you bring it back without care, a cell can place VMs on hosts that
are full, and central shuts down every VM that it does not know. ectobase does not notice that it was restored,
so **you have to follow these steps yourself**.

| What happened | Read |
|---|---|
| a cell's etcd was restored from a backup | [Restoring a cell's etcd](#restoring-a-cells-etcd) |
| `HostScheduled=False/AllocationQuarantined`, and the message says that the cell's etcd was restored | [Restoring a cell's etcd](#restoring-a-cells-etcd), from step 3 |
| central's database was restored from a backup | [Restoring central's database](#restoring-centrals-database) |
| central or a cell was only down, and has its data | Nothing to do: it goes on by itself |

## Restoring a cell's etcd

!!! danger "After any restore of the cell's etcd, step 1 comes before anything else of the cell runs"

    That is before the cell agent, the cell scheduler, the cell controller manager and the computelets. A restored
    record can look right although it lacks VMs that started after the backup. If you skip the step, the cell
    places VMs against such records.

1. **Close all hosts for new VMs.** Start the cell's API server only. Then run this as a cell admin:

    ```sh
    KUBECONFIG=cell-admin.kubeconfig hack/cell-restore-quarantine.sh "restored from <backup>"
    ```

    It runs `ectobase-cell-scheduler restore-quarantine`. `CELL_SCHEDULER` names that binary if it is not in the
    `PATH`. You can run the script again at any time, for example if it was interrupted.

    It worked if the last line is `>> established`, and the cell says so:

    ```sh
    kubectl get cellconfiguration local -o jsonpath='{.spec.restore.phase}'    # Established
    kubectl get hostallocations -o custom-columns=NAME:.metadata.name,PENDING:.spec.restorePending,QUARANTINE:.spec.quarantine.reason
    ```

    Every host has `restorePending: true` and a quarantine now.

2. **Start the other processes:** the cell agent, the cell scheduler, the cell controller manager and the
    computelets. Each computelet reports a fresh inventory of its host. Nothing is placed yet.

    If a host's journal was lost as well, run `ectobase-computelet journal init` there and restart the host
    ([The operation journal is not verified](repair-host.md#the-operation-journal-is-not-verified)). Without
    its journal the computelet does not see that the restored cell shows an old name for the host, and would
    work under it.

3. **Look at what does not fit**, host by host:

    | Quarantine or condition | Meaning | What to do |
    |---|---|---|
    | `MissingReservation` | An instance is bound to the host, and the record does not have it | [Repair the record](repair-host.md#repairing-an-inconsistent-host), but leave the quarantine |
    | `ForeignMachines` | A VM runs that the restored cell does not know. It started after the backup | [Decide about it](repair-host.md#uncertain-operations-and-foreign-machines) with the operator of the host |
    | `UnresolvedOperations` | Calls of which nobody knows what they did | Wait, or [resolve them](repair-host.md#resolve-an-entry-by-hand) |
    | `Ready=False/GenerationEnded` on the Host | The host works under a newer name than the restored one | [It lets go by itself](repair-host.md#a-host-whose-generation-has-ended) of what the cell knows |
    | `InventoryComplete=False` | The runtime does not answer, or the journal is not verified | Bring the runtime back |

4. **Open each host again** once nothing of step 3 is left on it, as a cell admin. Lower the barrier and clear the
    quarantine in one write:

    ```sh
    kubectl patch hostallocation <host> --type=merge -p '{"spec":{"restorePending":false,"quarantine":null}}'
    ```

    The cell refuses this while anything on the host is unexplained, or if the host's inventory is older than the
    quarantine. The refusal says what is missing. Without this write the quarantine never clears: neither the
    scheduler nor an admin can clear it alone while `restorePending` is set.

5. **End the procedure** when no host is `restorePending` any more:

    ```sh
    kubectl patch cellconfiguration local --type=json -p '[{"op":"remove","path":"/spec/restore"}]'
    ```

### What happens to the VMs meanwhile

- **On a host that did not restart since the backup**, the guests run on.
- **On a host that restarted, or returned from a loss, after the backup**, the cell shows the host's old name.
  The host ends that name and lets go of everything that the cell knows. So **the guests that the cell still
  knows there are stopped**, and their Machines start again. Those that it does not know go on, and keep the
  host from taking anything new until you end them.
- **A Machine without a place waits**, with `HostScheduled=False/AllocationQuarantined` on its execution. The cell
  does not give it back to central for want of room, as it may run on one of the hosts without the restored cell
  knowing it. That ends with step 5.

## Restoring central's database

**If central was only down and comes back with its data, do nothing.** Its cells go on.

!!! danger "An older backup of central shuts VMs down"

    Once the restored central is reachable, it decides
    ([Who decides](../how-it-works/state.md#who-decides)). A Machine that it does not contain, because it was
    created after the backup, is shut down. So is a run that it knows only at an earlier epoch. No cell keeps
    such a VM on its own. Look at what you would lose **before** any cell can reach it.

### Restore it

1. Before the restored API can be reached, stop central's controller manager (Deployment
    `<release>-controller-manager`) and the agent of every cell (`<release>-cell-agent`, in the Kubernetes that the
    cell runs in). Keep a cell whose cell agent you cannot stop away from central. Running guests go on. Nothing that
    needs a new permission does, such as a start or a new binding.

2. Restore the database, and start central's API server.
3. Compare each cell's instances with central's. A cell's copy names its original in the label
    `runtime.ectobase.dev/central-uid`:

    ```sh
    # in each cell
    kubectl get machineinstances -A -l runtime.ectobase.dev/central-uid -o json | jq -r '.items[]
      | "\(.metadata.namespace)/\(.metadata.name) \(.metadata.labels["runtime.ectobase.dev/central-uid"])"' | sort > cell.txt
    # in central
    kubectl get machineinstances -A -o json | jq -r '.items[]
      | "\(.metadata.namespace)/\(.metadata.name) \(.metadata.uid)"' | sort > central.txt

    comm -23 cell.txt central.txt    # these are shut down
    ```

4. Decide about those VMs. **There is no tool that adopts them.** To keep the data, save it now, or note the
    volumes: they stay at the backend.

5. Start the controller manager and the cell agents. The VMs of step 3 are shut down.
6. Do not create Machines before every cell has caught up, if a provider's records were rolled back too: an
    address could then be given away while a VM that is not stopped yet still uses it.

7. Clean up what stays, as in the table.

### What stays of a Machine that central does not know

| What | What happens |
|---|---|
| running VM, and its instance in the cell | The cell agent deletes the copy, and the host stops the VM |
| local ephemeral disk, room on the host | Released by the cell |
| persistent volume | **Stays** at the backend, and nothing lists it |
| storage credential | **Stays** until an operator fences or removes it at the backend |
| network attachment | **Stays announced** until an operator removes it at the provider |
| IP and MAC address | **Stay taken**, so they are not used again |

They stay because a provider releases a grant when central deletes it, and the restored central never had it. No
second VM gets any of them, but it needs cleaning up by hand.

**Do not delete a volume at a backend because the restored central does not know it.** Keep it until someone
decides about it.

The providers' records are not part of central's database. evpn keeps its addresses in Kubernetes objects of its
own, and Ceph's records are in the Ceph cluster. Restoring only central's database frees nothing there.
