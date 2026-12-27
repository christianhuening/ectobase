---
title: "Operate ectobase"
description: "Install central and the cells, connect providers, and find what to do when something waits"
---

# Operate ectobase

## Set up

1. [Install overview](install.md): the images, the one chart and its two profiles
2. [Install central](central.md): what its Kubernetes needs, and how cells are registered
3. [Install a cell](cell.md), and its [certificates](certificates.md)
4. [Hosts and the computelet](hosts.md)
5. [Connect providers](providers.md) for disks and networks
6. [The first Machine](first-machine.md)

[Live migration](live-migration.md) is off until you turn it on. [Access rights](rbac.md) lists the
roles that the chart brings.

## Something waits

ectobase continues by itself as soon as it safely can. A Machine that does not go on says in its
conditions what it waits for. [`ectoctl`](../get-started/ectoctl.md) says it in plain words, with the
condition and its reason:

```sh
ectoctl status web                 # kubectl get machine web -o yaml has all conditions
```

| What you see | Read |
|---|---|
| a Machine that does not start, move or go away | [Machines that wait](machines.md) |
| `VolumesReady` or `VolumesAuthorized` is `False` | [Volumes that wait](volumes.md) |
| a recovery that does not end, or a `Fence` that stays | [Recovery and fences](fences.md) |
| a host that takes no Machines, or an allocation record in quarantine | [Repair a host's records](repair-host.md) |
| a cell that is `Lost` | [A lost cell](lost-cell.md) |

## Planned work

| You want to | Read |
|---|---|
| take a host out | [Remove or lose a host](remove-host.md) |
| change or remove a provider | [Change or remove a provider](change-providers.md) |
| rotate a certificate or a CA | [Certificates](certificates.md) |
| bring back a backup | [Restore a database](restore.md) |
| know what is left behind, and who removes it | [Who cleans up what](cleanup.md) |

Each provider has a guide of its own for its backend: see
[the providers](../providers/index.md#the-providers-there-are).
