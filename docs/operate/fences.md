---
title: "Recovery and fences"
description: "A recovery that waits for the network or the storage, and a Fence that stays"
---

# Recovery and fences

## A recovery that waits for the network

A lost host's Machine recovers only after the network provider cut its interfaces
off from the network there. Until then the Machine shows `Recovery=False` and names
the Fence and the provider.

If the provider does not run or its backend is away, bring it back: the recovery then
goes on by itself. If its NetworkPlugin is `Ready=False/EndpointsUnavailable` and the message
says that the provider `cannot cut off a lost host`, its backend does not declare
`eri.ectobase.dev/subject-fencing`. Such a provider is refused ([Host fencing at the
network](providers.md#host-fencing-at-the-network)): no Machine starts on it, and it
enforces no Fence. Use a version of it that can.

A Fence is about one Machine. The host's other Machines
keep the network until they are fenced themselves, so a host that is lost but
still runs may go on serving them.

The message of the network provider's entry in the Fence's status says what it cut off:

```sh
kubectl -n <namespace> get fence <machine>.e<epoch>.<beginning of the Machine's UID> -o yaml
```

A provider may fence the host as a whole. Such a host takes no new Machine that
needs the provider until that fence ends, even once it is back:
`HostScheduled=False/ProviderIneligible` names the provider, with
`OutstandingHostFence` as its reason. [A Fence that stays](#a-fence-that-stays) says what
it waits for.

## A deleted host that never let go of an interface

Deleting a Host says that it does not come back under that name. It does not say
that its VM is off the network. So the host's hold on a network grant stays, on
the grant's copy in the cell and with it on the instance's copy, until the
interface was cut off. That happens by itself, as after any host loss, also while
the Machine is being deleted.

The cell refuses to drop the hold by hand, for a cell admin too. Two other
finalizers of a NetworkAttachment say that the interface is off the network. Nothing
checks that when you remove one by hand, so it is then your word for it, and the
interface's address may go to another VM while the old one still sends:

- `runtime.ectobase.dev/broker`, in central;
- `runtime.ectobase.dev/networkprovider`, in the cell, on a grant that the cell made
  itself for a delegated Machine.

While the hold stays, so does the old incarnation's allocation record. **A host
that registers again under the same name gets no VM until then**; under another
name it gets them at once. Nothing else waits for the hold: later epochs of the
Machine have objects of their own, and a cell has no namespaces to delete.

If central is gone for good, or the cell stays disconnected, nobody answers for the
copies that central delivered, and they stay. Nothing in the cell can end them, a
Fence there neither, as that covers delegated Machines only. Register the host
under another name. A delegated Machine is cut off by its cell, without central.

## A recovery that waits for the storage

`Recovery=False/FenceFailed` with `the lost host may still write` means: the
storage revoked the lost host's access to the volumes, but could not
establish that clients there have stopped writing, because the Fence names no
address it can cut off. No other host gets the volumes until you
[confirm that the host is off](remove-host.md#confirming-that-a-lost-host-is-off). Correct
the hosts' `--storage-address` as well.

## A Fence that stays

A Fence ends by itself. Normally there is nothing to do.

Once it is `Complete`, the old run is cut off and the Machine goes on elsewhere. The Fence
stays as long as something of it stands at a backend that has to be taken back. Its
conditions say how far it is, in central or, for a Fence of the cell's own, in the cell:

```sh
kubectl get fences -A
kubectl -n <namespace> describe fence <fence>
```

| `HostHealthy` | Meaning |
|---|---|
| `True` | the host is there, and has nothing left of the old run |
| `False` | it is lost, was deleted, or still has something of the old run |
| `Unknown` | nobody can say, as the cell is not connected or was deleted |

| Reason of `Lifted` | Meaning |
|---|---|
| `NotEnforced` | the Fence is not `Complete` yet. The message names who is missing |
| `Stands` | a block stands that its provider takes back once `HostHealthy` is `True`. A storage that blocks by address does that. Until then it takes the host for nothing, so no new VM that needs it comes to that host |
| `EndsByItself` | the backend ends the block without anybody, as Ceph does after some hours. If the Machine is deleted, the Fence does not wait for that |
| `Lifted` | nothing stands but the number of the last epoch that was cut off, which the provider keeps. The Fence goes, unless something still needs it as the proof that the old run was cut off. In a cell the message says what |

- **The host comes back:** it ends the old VMs and lets go of their disks and interfaces.
  Then the providers take their blocks back, and the Fence goes. If the host stays
  `False` with the reason `HostHolds`, the message says what it still has.
- **The host does not come back, or its Host object was deleted:** a Fence with `Stands` stays, also after its Machine was
  deleted. Deleting the Machine does not wait for it, but deleting its namespace does.
  [End it early](#ending-a-fence-early).
- **A provider cannot be reached:** its entry in `status.enforcers` says so. It goes on by
  itself once the backend answers.

When central's Fence ends, an event `FenceEnded` says why, and who forced it if somebody
did. A cell serves no events: there the log of the cell controller manager has that line.

### Ending a Fence early

Deleting a Fence asks for its end. It is completed first if it is not `Complete` yet, so
that no epoch stays half cut off. Then:

| What you know of the host | What to do |
|---|---|
| it is back and healthy | nothing: the Fence ends without you |
| it is off, or was restarted since | [confirm that](remove-host.md#confirming-that-a-lost-host-is-off) on the Fence, and delete it |
| nothing, or you cannot wait | [force it](#forcing-the-end-of-a-fence) |

```sh
kubectl -n <namespace> delete fence <fence> --wait=false
```

Without any of these it stays `Terminating`, and `Lifted` says what it waits for. Each
Fence is ended on its own: if two block the same host, it stays blocked until both have ended.

The block is what ends at once. A cell's own Fence can stay `Terminating` longer, with
`Lifted=True` and `stays on record until host ... let go`: the lost host still has its hold on
the old run's disks and interfaces. Nothing is blocked by that, and it goes once the host is back.
If the host is gone for good, [delete its Host](remove-host.md#removing-a-host).

The confirmation that a whole *cell* is out of service completes its Fences and takes no
block back.

**Never remove the finalizer by hand** to be rid of a Fence. No provider takes
its block back then, and nothing shows any more that there is one.

### Forcing the end of a Fence

This is for disaster recovery. It takes back what stands, whatever the host does.

**If the old VM still runs on the host, it can then write to a disk that another
host uses, and the data on it is destroyed.** Nothing checks that, and the order does
not count as a confirmation. So before you force:

1. Try to switch the host off, by its management controller or at the power supply. If you
   can, you need no force: confirm that it is off.
2. If you cannot, cut it off from the storage network and the network of the VMs in
   another way, for example at the switch, and keep it so until it was restarted.
3. Look at what the Machine does now. While it is stopped (`spec.power: Off`), no second VM
   writes.
4. Name the Fence's own epoch, from `spec.epoch`. With another value the order does nothing.

```sh
epoch=$(kubectl -n <namespace> get fence <fence> -o jsonpath='{.spec.epoch}')
kubectl -n <namespace> annotate fence <fence> runtime.ectobase.dev/force-lift=$epoch --overwrite
kubectl -n <namespace> delete fence <fence> --wait=false
```

In central that takes the verb `recover` on `fences`, besides `patch` and `delete`
([RBAC](rbac.md)). In a cell it takes a cell admin. The apiserver writes who set it into
`runtime.ectobase.dev/force-lift-by`.

- **On a Fence that is not `Complete`:** each provider records the epoch as cut off and
  blocks nothing. The Machine can then run elsewhere although the old host may
  still write.
- **If a backend cannot be reached:** the Fence waits for it. The force does not skip that
  record, as otherwise a late call of the old run would be let in.
- **If a block still stands after the force:** the backend cannot tell whose it is, or
  refused. The message has the backend's words, and its guide says how to end the block there.

### A cell that is gone for good

A cell's own Fences go with its database. If a storage blocks by address and the cell
is gone for good, nobody can order the end of those blocks any more. That matters only
if the hosts are used again: their new cell shows them as not ready for that storage, with
`OutstandingHostFence`. Take the blocks back at the backend then, once the hosts
were restarted. Blocks of Ceph end by themselves.

The same happens to a cell that you retire in order while it has such a Fence. A cell
does not become `Retired=True` while something stands of a Fence of *central's* that names it, but
central does not know the cell's own ones. So look before you retire it, and end
what is there while the cell still runs:

```sh
kubectl get fences -A    # in the cell: none has Lifted=False/Stands
```
