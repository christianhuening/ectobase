---
title: "Clean up after yourself"
description: "What a provider has to remove, what it has to remember, and what core never tells it"
---

# Clean up after yourself

A provider makes devices, routes, users and blocks, in a backend that lives longer than any VM. This page has
the rules by which it takes them back, so that nothing piles up over the years and nothing is taken back too
early. Read it when you write a provider. [Who cleans up what](../operate/cleanup.md) is the operator's side.

## What the contract asks

The [ERI definitions](https://github.com/ectobase/ectobase/blob/main/eri/proto/ectobase/eri) have the exact
words of each call. For cleaning up they come to this:

1. **OK to a release means that it is done.** No device, no route and no right of that attachment is left,
   and a restart brings none back. If you cannot tell, do not answer OK. Core repeats the call.
2. **A release can be repeated**, and it succeeds for something that you never had. The one exception is a
   volume whose host has to confirm its writes. It is refused until the host does (`RELEASE_REQUIRED`), or, if
   the host does not know, until a Fence covers it (`RELEASE_UNSURE`). Once the host confirms, that ends the
   attachment, also while a Fence that covers it still waits for the address of a host.
3. **Remember what was released, and up to which epoch a volume or interface is fenced**, so that a late call
   brings nothing back. Keep that as long as the volume or the Machine exists. The record of a volume goes with
   the volume. That of an interface that was ever delegated to a cell stays for good.
4. **A plugin on a host may begin empty at a new boot**, as no device outlives one. If it lost its records
   without a reboot, it says so, and never that there was nothing.
5. **Refuse `DeleteVolume` while there is a holder** (`IN_USE`). Once you accept it, remove everything of the
   volume.

The package [`eri/subject`](https://github.com/ectobase/ectobase/blob/main/eri/subject) keeps the records of
rule 3. It never shortens its list of released attachments: your provider decides when a record goes.

## What we advise

Core does not check these, but state piles up without them:

1. **Write down first what you are about to make.** After a crash you then find it, and finish or remove it.
2. **After a reboot, make nothing in advance.** Make a device when core asks for it.
3. **Keep room for a Fence.** A record that is full must not stop the Fence that would cut somebody off. So
   bound what one cell can add to it.
4. **Look for your own leftovers.** Core has no call that asks a volume or network provider what it still
   holds, so nobody else finds them. Remove only what is surely yours, for example by a mark on the device, and
   report the rest.
5. **Show what only an operator can end**: with a condition or a metric, a command that lists and ends it, and
   a section in your guide.

## When a block may end

!!! danger "End the block of a client that could write again only on proof, never by time"
    Proof is the host's word that its client is gone, a check at the backend, or an operator's evidence. Say
    in your guide which of these you support.

Do not count on the host's word alone. Core brings it with the grant, and once the Machine of a lost host was
recovered, by central or by its cell, the provider has let go of the old grant. What the host says later
reaches nobody in that way.

For the block of a Fence core brings it in another way. It calls `Unfence` for each volume, with what is known
of the host, again and again until you answer that nothing stands:

- take back what is safe to take back
- say what still stands
- never lower the epoch up to which the volume is fenced

## Each provider

What the existing providers keep, and who removes it, is in their guides:

| Provider | What it keeps |
|---|---|
| [Ceph](https://github.com/ectobase/ectobase-provider-ceph/blob/main/docs/operations.md#what-stays-and-who-removes-it) | blocks on Ceph's blocklist, the records of a volume, cephx users, the plugin's state |
| [evpn](https://github.com/ectobase/ectobase-provider-evpn/blob/main/docs/operations.md#what-stays-and-who-removes-it) | addresses, routes, the records of interfaces, devices on a host |
| [Cloud Hypervisor](https://github.com/ectobase/ectobase-provider-cloud-hypervisor/blob/main/docs/operations.md#what-stays-and-who-removes-it) | VM directories, the runtime's records |
