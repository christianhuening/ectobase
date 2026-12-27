---
title: "Recovery and fences"
description: "A recovery that waits for the network or the storage, and a Fence that stays"
---

# Recovery and fences

When a run of a Machine cannot be ended by its host, ectobase cuts it off at the storage and at the
network, and then starts the Machine elsewhere. The order to do so is a `Fence`: one for each run
(epoch) of a Machine. This page is for a recovery that waits, and for a Fence that does not go away.
**Both normally end by themselves, without you.**

| What you see | Read |
|---|---|
| `Recovery=False/Fencing` or `FenceFailed`, and the message names a network plugin | [A recovery that waits for the network](#a-recovery-that-waits-for-the-network) |
| `Recovery=False/FenceFailed`, and the message says that the host "may still write" | [A recovery that waits for the storage](#a-recovery-that-waits-for-the-storage) |
| `Recovery=False/Fencing`, and the message asks you to annotate the Fence | [Confirming that a lost host is off](remove-host.md#confirming-that-a-lost-host-is-off) |
| a Fence that is still there although the Machine runs again | [A Fence that stays](#a-fence-that-stays) |
| a Fence that is `Terminating` | [Ending a Fence early](#ending-a-fence-early) |
| `OutstandingHostFence` on a host | [A Fence that stays](#a-fence-that-stays); if its cell no longer exists, [A cell that is gone for good](#a-cell-that-is-gone-for-good) |
| a host that registered again under its name and gets no VM | [A deleted host that never let go of an interface](#a-deleted-host-that-never-let-go-of-an-interface) |

## Find the Fence

The Machine's `Recovery` names the Fence and the providers that it waits for, and
`ectoctl status <machine>` shows it. A Fence is called
`<machine>.e<epoch>.<beginning of the Machine's UID>`. If the message says "in cell C", the Fence is the
cell's own: use the kubeconfig of that cell.

```sh
kubectl get fences -A
kubectl -n <namespace> describe fence <fence>
```

`status.enforcers` has an entry for each provider, with its state and its own words on what it cut off or
why it could not. The condition `Complete` is `True` once all of them have.

## A recovery that waits for the network

**You see** `Recovery=False`, and the message waits for a network plugin, or has its failure.

**It means** that a lost host's Machine runs elsewhere only after the network provider cut its interfaces
off. **It goes on by itself** as soon as the provider answers.

1. Look whether the network provider runs, and whether its backend answers. Bring it back.
2. Look at its NetworkPlugin. `Ready=False/EndpointsUnavailable` with "so it cannot cut off a lost host"
    means that its backend does not declare `eri.ectobase.dev/subject-fencing`. Such a provider is refused:
    no Machine starts on it, and it enforces no Fence. Use a version of it that can
    ([Host fencing at the network](providers.md#host-fencing-at-the-network)).

3. It is over when `Recovery` is `True/Recovered`.

A Fence is about one Machine. The host's other Machines keep the network until they are fenced
themselves, so a host that is lost but still runs may go on serving them.

A provider may also cut off the host as a whole. Such a host takes no new Machine that needs the provider
until that ends, even once the host is back. `HostScheduled=False/ProviderIneligible` names the provider,
with `OutstandingHostFence` as its reason. [A Fence that stays](#a-fence-that-stays) says what it waits
for.

## A recovery that waits for the storage

**You see** `Recovery=False/FenceFailed`, and the message says "but the lost host may still write".

**It means** that the storage took the lost host's access to the volumes away, but could not establish that
clients there have stopped writing. It cuts off by address, and the Fence names no address that it can cut
off. No other host gets the volumes.

**This does not end by itself.** It needs your word that the host is off:

1. [Confirm that the host is off](remove-host.md#confirming-that-a-lost-host-is-off). That section says
    exactly what must be true first.

2. Correct the `--storage-address` of the cell's hosts, so that the next loss needs nobody.

If the message says "but the host, which is alive, may still write", it does end by itself, once the host
lets go. See [The one wait without a limit](machines.md#the-one-wait-without-a-limit).

## A Fence that stays

**A Fence ends by itself. Normally there is nothing to do.** Once it is `Complete`, the old run is cut off
and the Machine goes on elsewhere. The Fence stays as long as something of it stands at a backend that has
to be taken back.

Read the two conditions that say how far it is:

| `HostHealthy` | Meaning |
|---|---|
| `True` | The host is there, and has nothing left of the old run |
| `False` | It is lost (`HostStillLost`), was deleted (`HostDeleted`), or still has something of the old run (`HostHolds`) |
| `Unknown` | Nobody can say, as the cell is not connected or was deleted (`CellSilent`) |

| Reason of `Lifted` | Meaning |
|---|---|
| `NotEnforced` | The Fence is not `Complete` yet. The message names who is missing |
| `Stands` | A block stands that its provider takes back once `HostHealthy` is `True`. A storage that blocks by address does that. Until then no new VM that needs this storage comes to that host |
| `EndsByItself` | The backend ends the block without anybody, as Ceph does after some hours. If the Machine is deleted, the Fence does not wait for that |
| `Lifted` | Nothing stands but the number of the last epoch that was cut off, which the provider keeps. The Fence goes, unless something still needs it as the proof that the old run was cut off. In a cell the message says what |

What happens next depends on the host:

- **It comes back:** it ends the old VMs and lets go of their disks and interfaces. Then the providers take
  their blocks back, and the Fence goes. If `HostHolds` stays, the message says what the host still has:
  look at its computelet and its plugins.
- **It does not come back, or its Host object was deleted:** a Fence with `Stands` stays, also after its
  Machine was deleted. Deleting the Machine does not wait for it, but deleting its namespace does.
  [End it early](#ending-a-fence-early).
- **A provider cannot be reached:** its entry in `status.enforcers` says so. It goes on by itself once the
  backend answers.

When central's Fence ends, an event `FenceEnded` says why, and who forced it if somebody did. A cell serves
no events: there the log of the cell controller manager has that line.

### Ending a Fence early

Do this only for a Fence that says `Stands`, or that keeps something you need, such as a namespace or a
Host, from going.

1. Decide by what you know of the host:

    | What you know | What to do |
    |---|---|
    | it is back and healthy | Nothing: the Fence ends without you |
    | it is off, or was restarted since | [Confirm that](remove-host.md#confirming-that-a-lost-host-is-off) on the Fence, then step 2 |
    | nothing, and you cannot find out or cannot wait | [Force it](#forcing-the-end-of-a-fence) |

2. Delete the Fence:

    ```sh
    kubectl -n <namespace> delete fence <fence> --wait=false
    ```

3. The block is gone when `Lifted` is `True`, or the Fence is.

Deleting a Fence only asks for its end. It is completed first if it is not `Complete` yet, so that no epoch
stays half cut off. Without a confirmation or a force it then stays `Terminating`, and `Lifted` says what it
waits for. Each Fence is ended on its own: if two block the same host, it stays blocked until both have
ended.

A cell's own Fence can stay `Terminating` with `Lifted=True` and "The Fence stays on record until host … let
go". The lost host still has its hold on the old run's disks and interfaces. **Nothing is blocked by that**,
and it goes once the host is back. If the host is gone for good,
[delete its Host](remove-host.md#removing-a-host).

The confirmation that a whole *cell* is out of service completes its Fences and takes no block back.

!!! warning "Never remove the finalizer of a Fence by hand"

    No provider takes its block back then, and nothing shows any more that there is one.

### Forcing the end of a Fence

This is for disaster recovery. It takes back what stands, whatever the host does.

!!! danger "It can destroy the data on a disk"

    **It must be true that the old VM cannot write any more**: the host is cut off from the storage
    network, or the VM does not run. If the old VM still runs there and reaches the storage, it can write
    to a disk that another host uses, and the data on it is destroyed. Nothing checks that, and the order
    does not count as a confirmation.

1. Try to switch the host off, by its management controller or at the power supply. If you can, you need
    no force: [confirm that it is off](remove-host.md#confirming-that-a-lost-host-is-off).

2. If you cannot, cut it off from the storage network and the network of the VMs in another way, for
    example at the switch, and keep it so until it was restarted.

3. Look at what the Machine does now. While it is stopped (`spec.power: "Off"`), no second VM writes.
4. Give the order. It names the Fence's own epoch, from `spec.epoch`. With another value it does nothing.

    ```sh
    epoch=$(kubectl -n <namespace> get fence <fence> -o jsonpath='{.spec.epoch}')
    kubectl -n <namespace> annotate fence <fence> runtime.ectobase.dev/force-lift=$epoch --overwrite
    kubectl -n <namespace> delete fence <fence> --wait=false
    ```

5. Look at `Lifted`, or at whether the Fence is gone.

In central the order takes the verb `recover` on `fences`, besides `patch` and `delete`
([Access rights](rbac.md)). In a cell it takes a cell admin. The apiserver writes who gave it into
`runtime.ectobase.dev/force-lift-by`.

| If | Then |
|---|---|
| the Fence is not `Complete` | Each provider records the epoch as cut off and blocks nothing. The Machine can then run elsewhere although the old host may still write |
| a backend cannot be reached | The Fence waits for it. The force does not skip that record, as otherwise a late call of the old run would be let in |
| a block still stands after the force | The backend cannot tell whose it is, or refused. The message has the backend's words, and its guide says how to end the block there |

### A cell that is gone for good

A cell's own Fences go with its database. If a storage blocks by address and the cell is gone for good,
nobody can order the end of those blocks any more. That matters only if the hosts are used again: their new
cell shows them as not ready for that storage, with `OutstandingHostFence`.

1. Restart the hosts.
2. Take the blocks back at the backend. Blocks of Ceph end by themselves.

**Before you retire a cell in order**, look for such Fences, and end them while the cell still runs. Central
does not know the cell's own ones: `Retired=True` waits only for the Fences of *central's* that name the
cell.

```sh
kubectl get fences -A    # in the cell: none has Lifted=False/Stands
```

## A deleted host that never let go of an interface

**You see** a Host that was deleted by force and registered again under its name, and it gets no VM. The
allocation record of its old registration is still there, and so is a NetworkAttachment in the cell that is
being deleted.

**It means** that the old registration still counts as the holder of an interface. Deleting a Host says that
it does not come back under that name. It does not say that its VM is off the network. **The hold goes by
itself once the interface is cut off**, as after any host loss, also while the Machine is being deleted. The
cell does that without central. If it takes long, look at the Fence of that run
([A recovery that waits for the network](#a-recovery-that-waits-for-the-network)).

If you cannot wait, register the host under another name: it gets VMs at once. Nothing else waits for the
hold, as later runs of the Machine have objects of their own.

The cell refuses to drop the hold by hand, for a cell admin too.

!!! danger "Two finalizers of a NetworkAttachment are somebody's word"

    `runtime.ectobase.dev/cell-agent` in central, and `runtime.ectobase.dev/networkprovider` in the cell, say
    that the interface may still be on the network. Nothing checks that when you remove one by hand. It is
    then your word that the interface is off, and if it is not, its address may go to another VM while
    the old one still sends.
