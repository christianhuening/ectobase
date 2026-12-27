---
title: "Change or remove a provider"
description: "A provider that was registered again, and one that goes for good"
---

# Change or remove a provider

A storage provider is registered in central as a `VolumePool`, a network provider as a `NetworkPlugin`. As long
as something needs a provider, its registration has to stay: without it central refuses everything that the
provider writes. This page is for taking a provider out, and for a registration that was lost.

| What you see, or want | Read |
|---|---|
| you want to uninstall a provider | [Removing a provider](#removing-a-provider) |
| the deletion is refused with "is still needed by" | [Removing a provider](#removing-a-provider) |
| `Ready=False/NoProvider` on a NetworkAttachment, although a provider of that name runs | [A network provider that was registered again](#a-network-provider-that-was-registered-again) |
| the registration is gone, and the provider logs refused writes | [A registration that is missing](#a-registration-that-is-missing) |

All commands here are for central, unless a step says "in the cell".

## Removing a provider

The order matters: the registration goes last.

1. Delete the Machines and Volumes that the provider serves.
2. Wait until no Fence names it in `spec.enforcers`, in central and **in each cell**:

    ```sh
    kubectl get fences -A -o json | jq -r '.items[] | "\(.metadata.namespace)/\(.metadata.name): \(.spec.enforcers // [] | join(", "))"'
    ```

3. Uninstall the provider.
4. Delete its registration:

    ```sh
    kubectl delete volumepool <name>        # storage
    kubectl delete networkplugin <name>     # network
    ```

**If central refuses step 4** with "is still needed by …", a Volume, a grant or a Fence in central still needs
the provider. The message names one of each kind, and there may be more. Run the provider again until they are
gone. Central does not see the Fences and grants that a cell made for itself, so look there yourself.

**If the provider is gone for good** and its finalizer keeps a grant or a Volume, make sure at the backend that
nothing uses it any more, then remove the finalizer. A Fence that waits for the provider stays, also if you
[force its end](fences.md#forcing-the-end-of-a-fence).

!!! danger "What must be true before you remove a provider's finalizer"

    The finalizer is the provider's word that a volume or an interface may still be in use. Without it,
    ectobase takes it as free. If a VM still uses it at the backend, a second one can write to the same volume,
    or get the same address.

## A registration that is missing

**You see** that the provider runs, and changes nothing. It can report nothing either: it logs the refused
write and tries again, at last every quarter of an hour or so.

**It means** that its VolumePool or NetworkPlugin does not exist. Central refuses its deletion while something
needs it, but it can still be missing: central was restored from an older backup, or something was placed on
the provider in the moment of the deletion.

- **VolumePool:** create it again under its name, with the same `identityRef`. The provider goes on by itself.
- **NetworkPlugin:** create it again too, and then go through the next section. For ectobase it is another
  provider.

## A network provider that was registered again

**You see** `Ready=False/NoProvider` on NetworkAttachments that were made before the NetworkPlugin was deleted
and created again. Deleting them, or a Fence that covers them, waits. **This does not end by itself.** New
Machines are served by the new registration.

**It means** that nobody can confirm any more that the earlier provider took these attachments down. For each
such grant:

1. Make sure at the earlier provider's backend that the attachment is torn down.
2. Remove the finalizer `runtime.ectobase.dev/networkprovider` from the grant, with `kubectl edit`:

    ```sh
    kubectl -n <namespace> edit networkattachment <name>
    ```

The grant then goes, and with it what waited for it. What must be true first is the same as
[above](#removing-a-provider): if the interface is still on the network, its address may go to another VM while
the old one still sends.
