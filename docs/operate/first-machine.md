---
title: "The first Machine"
description: "Classes, pools, a network and a disk, and then a VM"
---

# The first Machine

**Every Machine is delegated to its cell**: the cell runs it, recovers it and moves it
off a drained host by itself, also while central is away. Central picks the cell and
gives it a range of epochs for each Machine
([what the cell does with it](../how-it-works/cell.md)). There is nothing to switch on. This
section lists all it takes; the details are behind the links.

- **The provider's backend takes delegations.** It has to advertise
  `eri.ectobase.dev/delegation`, as Ceph and evpn do. Without it the VolumePool or the
  NetworkPlugin is not Ready and says why, and its backend gets no call for a grant or a
  Fence.
- **The Machine has a Volume.** The API takes none without: nothing else would keep two
  runs of it apart. A disk on the VM's own host is a Volume of the class `local-ephemeral`.
- **The provider's certificate** for the cells lets it connect to them. Each cell reports
  which providers serve it (`status.servingProviders`), and central places a delegated
  Machine only where all of its own do.

**What does not stop a cell.** The [loss of the cell](lost-cell.md#a-cells-loss) does not stop it
from starting and recovering its Machines. `spec.revoked` on its
ComputeCell does: it closes central's API to the cell and ends the providers'
connections to it. The cell gets no volume and no interface any more, so it starts
nothing new that needs one. What runs there ends when central has fenced its epochs at
the providers, or when it is deleted.

**In this order:**

1. **With evpn, decide where the controller keeps its state.** By default a cell
   recovers nothing while central's kube-apiserver is away, and the state
   cannot be moved later
   ([One process for all cells](providers.md#a-provider-that-serves-cells-directly)).

2. **Check the cell.** Its ComputeCell needs `hostRanges`, which cannot be added
   later. Its cell controller manager has to run, as it does the recovery:
   `RecoveryControllerReady=True` on the ComputeCell. For Ceph, the hosts' volume
   plugins need their certificates, or a drained host never gets rid of a volume
   ([Release statements](certificates.md#release-statements)).

3. **Issue a client certificate for each provider**, one for all cells, of the
   [providers' CA](certificates.md#the-providers-ca): `system:provider:volumepool/<pool>` for each
   pool and `system:provider:evpn.ectobase.dev` for evpn. With cert-manager its Secret
   is in central already.

   Let only operators read the Secrets of the providers' namespace: whoever reads
   one has the provider's identity in every cell, and it cannot be retired before it
   expires.

4. **Let the provider reach the cell's API**, if `cell.networkPolicy` or the
   provider's `egressPolicy` is set
   ([The network](providers.md#a-provider-that-serves-cells-directly)).

5. **Check both sides before you go on.** In central, each provider is `Ready`:

   ```sh
   kubectl wait volumepool/ceph-a networkplugin/evpn.ectobase.dev --for=condition=Ready --timeout=10s
   ```

   In each cell, every provider renews a Lease:

   ```sh
   kubectl --kubeconfig <cell admin> -n ectobase-election get lease \
     volume-pool.ceph-a network-plugin.evpn.ectobase.dev
   ```

6. **Make a MachineClass.** `spec.migration` can stay unset: that
   allows `Live` and `Offline`. When a host is drained, its Machine then moves live
   if the volumes, the networks and both hosts allow that, and offline otherwise.
   With `Live` alone it never moves offline. That holds inside the cell and, if the
   cell has no other place for it, for a move to another cell, which needs central
   to start.

   ```yaml
   apiVersion: compute.ectobase.dev/v1alpha1
   kind: MachineClass
   metadata: {name: small}
   spec:
     resources: {cpu: "1", memory: 1Gi}
   ```

7. **Create a Machine of this class** with at least one Volume (`volumeRef`).

**How you see that it works.** A healthy delegated Machine shows:

| Where | What |
|---|---|
| Machine | `DelegationReady=True/Delegated`; the message has the range of epochs |
| Machine | `LocalEpochsAvailable=True` |
| Machine | `status.executionEpoch`, the epoch that its cell runs, is above `status.epoch` |
| its MachineInstance in central, `<machine>.e<epoch>` | the role `Assignment`, `status.delegation.phase: Active`, and no `LocalRecovery` |

To see it at work, drain the Machine's host
(`spec.drain` of the Host, in [the cell](../how-it-works/cell.md)). `status.executionEpoch`
goes up and `status.epoch` stays.

**What a forgotten step looks like:**

| Forgotten | What you see |
|---|---|
| a provider that runs | `DelegationReady=False/NoProvider`; the message names the pool or plugin. The Machine does not start. For a volume or interface that is added later, `VolumesReady` or `NetworkReady` has this reason |
| a backend that the provider reaches and that takes delegations | the same with the reason `ProviderUnavailable`; the message has what the provider's check found |
| the provider's certificate for the cells, a valid one, or the way to the cell's API | `DelegationReady=True`, but the Machine does not start: `HostScheduled=False/Unschedulable`, and the message names the provider that does not serve the cell ([Provider readiness and placement](providers.md#provider-readiness-and-placement)). It is missing in the ComputeCell's `status.servingProviders`, and the provider's log names the cell and the cause |
| a host's address in the provider's `hostRanges` | the provider refuses the host: `HostScheduled=False/ProviderIneligible` if no other host takes the Machine; the message names the provider and why |
| the volume plugin's certificate or the cell's CA at the Ceph provider | the Machine runs. A drain gets stuck: `LocalRecovery=False/Releasing` on the MachineInstance |
| the cell controller manager | `RecoveryControllerReady=False` on the ComputeCell. New delegated Machines do not start there, and none is recovered |

`DelegationReady=False/DelegationPreparing` is normal for a moment. If it stays, the
message names the grant that its provider has not accepted, and why.

**Restoring a backup.** While Machines are delegated, never bring back an old copy of
evpn's own state: it is what keeps a fenced epoch out. After every restore of a cell's
etcd, [the procedure for it](restore.md#restoring-a-cells-etcd) comes before anything
else of that cell runs.

**Before you retire a provider**, delete its Machines and wait until this lists none of
them. Without their provider nobody recovers them, and none can be deleted:

```sh
kubectl get machineinstances -A -o json |
  jq -r '.items[] | select(.spec.role == "Assignment") | "\(.metadata.namespace)/\(.metadata.name)"'
```

Do not go back to a provider release that does not know delegation. The Ceph
provider's guide says what happens to volumes that were ever delegated (*Cells and
delegation* in its `docs/operations.md`).
