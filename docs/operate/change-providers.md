---
title: "Change or remove a provider"
description: "A provider that was registered again, and one that goes for good"
---

# Change or remove a provider

## A network provider that was registered again

A NetworkPlugin that was deleted and created under the same name is another
provider. (Central refuses that deletion [while something needs the
provider](#removing-a-provider).) Grants of the earlier one show
`Ready=False/NoProvider`; deleting them, and any Fence that covers them, waits.
Nobody can confirm any more that their attachments are gone, so for each such grant:

1. Make sure at the earlier provider's backend that the attachment is torn
   down.
2. Remove the finalizer `runtime.ectobase.dev/networkprovider` from the
   grant.

New Machines are served by the new provider.

While no NetworkPlugin of the name exists, the provider can write nothing,
this message included: it logs the refused write and tries again, at last
every quarter of an hour or so.

## Removing a provider

Delete the Machines and Volumes it serves first, and wait until no Fence names it in
`spec.enforcers`, in central and in the cells. Then uninstall it, and
delete its VolumePool or NetworkPlugin last: without the registration
central refuses the provider's writes, so its finalizer stays on every grant
and Volume that is left, and a Fence that waits for it stays, also if you force it.

Central refuses to delete a VolumePool or NetworkPlugin while a Volume, a grant or a
Fence in central needs its provider. The refusal names one of each kind; there may be
more. It does not know a Fence that a cell made for itself, so look into the cells
yourself. If the provider is gone for good and its finalizer keeps a grant or a
Volume, make sure at the backend that nothing uses it any more, then remove the
finalizer.

A registration can still be missing: central was restored from an older backup, or
something was placed on the provider in the moment of the deletion. Then create a
VolumePool again under its name with the same `identityRef`, and the
provider goes on; for a NetworkPlugin see
[above](#a-network-provider-that-was-registered-again).
