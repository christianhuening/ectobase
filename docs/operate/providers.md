---
title: "Connect providers"
description: "How a provider gets its identity, serves central and the cells, and reports that it is ready"
---

# Connect providers

## Provider identities

Central admits a provider's facts only from the identity an operator
registered for it: a ServiceAccount of the namespace `ectobase-providers`,
by name and UID. Register a volume provider on its VolumePool and a
network provider on a NetworkPlugin named after its plugin:

```yaml
apiVersion: storage.ectobase.dev/v1alpha1
kind: VolumePool
metadata: {name: ceph-a}
spec:
  identityRef: {name: ceph-a, uid: <ServiceAccount UID>}
---
apiVersion: networking.ectobase.dev/v1alpha1
kind: NetworkPlugin
metadata: {name: evpn}
spec:
  identityRef: {name: evpn, uid: <ServiceAccount UID>}
```

Every replica of a provider runs as that one ServiceAccount. Its facts
are the pool's status, a plugin's status, its own entry of each Fence, its
HostProviderStatus reports (whose `providerRef.uid` is the pool's or the
plugin's UID), the status of its grants and, for a volume provider, that of
its Volumes. A provider identity writes no spec and creates or deletes none
of these objects; of a grant or a Volume it may change its own finalizer
beside the status, of its VolumePool the labels. A Volume and its grants
are those of the pool of that name, a network grant is that of the plugin
its `spec.pluginRef` names by name and UID.
Recreating the ServiceAccount, or changing `identityRef`,
replaces the identity, and central refuses the old one at once. A report's
`status.exclusionGuarantee` (`Provided` or `NotProvided`) is the
provider's declaration; `Provided` cannot be withdrawn while a Fence names
the provider or a grant depends on it.

Central's chart creates the namespace and the ClusterRoles
`ectobase-volume-provider` and `ectobase-network-provider`. A provider's
own chart brings the rest: its ServiceAccount and the binding to its
ClusterRole, its registration, a Role on its provider Lease (below), its
leader election and, for a volume provider, the pull Secrets it reads (a
Volume whose pull Secret it may not read waits with
`Ready=False/SourcePullFailed`).
Whatever registers a provider, a chart's hook for example, runs in another
namespace than `ectobase-providers`, where every ServiceAccount counts as a
provider. It must be allowed to update the VolumePool or NetworkPlugin of
that name: central admits no other creation of one.

**Keep a registration across upgrades.** A VolumePool or NetworkPlugin
that is deleted and created again under its name is another provider. The
new network provider gets no call for its predecessor's grants: they show
`Ready=False/NoProvider` and wait for an operator ([A network provider that
was registered again](change-providers.md#a-network-provider-that-was-registered-again)).
Without its registration a provider writes nothing at all. So central refuses to delete
it while a Volume, a grant or a Fence needs it; see
[Removing a provider](change-providers.md#removing-a-provider).

**Provider Lease.** The leading replica of a provider renews
`network-plugin.<plugin>` or `volume-pool.<pool>` every 10s, for 40s, in
its `--provider-lease-namespace` (default `ectobase-system`), which must
equal the controller manager's flag of that name. The provider needs `get`,
`create`, `update` and `patch` on that one Lease by name; the chart's
admission policy `ectobase-provider-leases` lets nobody else create it. A
Pending grant whose provider has no live Lease shows
`ProviderAvailable=False/NoProvider`, and its Machine
`VolumesReady=False/NoProvider` or `NetworkReady=False/NoProvider`. The same
holds in a cell for the grants of its delegated Machines, by the Lease that the
provider renews there ([A provider that serves cells directly](#a-provider-that-serves-cells-directly)):
the Machine shows `HostScheduled=False/NoProvider`.

## Provider readiness and placement

A placement needs every provider it uses to be ready for the host: the
host's machine runtime, the storage provider of each volume and the
network provider of each interface. There is no opt-out, so every provider
must implement `AssessHosts`. A provider it does not use takes no part: a
Machine without volumes is placed while the storage is out.

Ready means a report (`HostProviderStatus`) of the host's present
incarnation that is current, has `Ready=True` and declares whether the
provider gives an exclusion guarantee, with `FenceIntegrityHealthy=True`
if it does. A storage or network provider's reports stay current only while
its Lease is renewed (a process runs) and the assessment sequence on it
advances at least every 90s (the assessments make progress). When either
stops, central makes all of the provider's reports stale until it has
assessed the hosts again.

The provider assesses every host at least every 10 s, but writes a report only
when it says something else than before, or when central made it stale. So the
age of a report means nothing: one written days ago is current as long as the
Lease is renewed and its sequence advances. To see whether a provider is alive,
look at its Lease. The same holds in a cell that a provider serves directly.

A Machine that waits says why in its conditions. The first three rows show
before central has placed it in a cell. A provider that is out as a whole
serves no new grant.

| Condition of the Machine | Meaning |
|---|---|
| `VolumesReady=False` or `NetworkReady=False`, `NoProvider` | no provider process serves the pool or the plugin; the message names it and the volume or interface |
| the same, `ProviderUnavailable` | the provider runs, but its backend is not ready (Ceph is out, for example); the message names the VolumePool or NetworkPlugin and the volume or interface |
| `HostScheduled=False`, `Unschedulable` | no cell takes the Machine; the message says how many cells central looked at, what ruled them out, and of those without room, how many hosts are schedulable, in quarantine or draining. For a delegated Machine it names a provider that does not serve the cell |
| `HostScheduled=False`, `NoProvider` | the Machine is delegated, and a provider does not serve its cell any more; the message names the cell, the volume or interface and the pool or plugin. Start the provider, or see in its log why it does not reach the cell |
| `HostScheduled=False`, `IntegrityIncident` | the storage provider refuses a volume under an integrity incident, before the Machine has a host; the message names the volume and gives the provider's answer. The Machine stays in its cell, as another one has the same storage, and starts by itself once the incident is resolved |
| `HostScheduled=False`, `ProviderIneligible` | a host of the cell has room, but a provider is not ready for it; the message names the provider and why. A delegated Machine is then given back to central, if the cell reaches it |
| `HostScheduled=False`, `NoFit` | no host of the cell has the capacity, the plugins or the volume drivers. A delegated Machine is then given back to central, if the cell reaches it |
| `InstanceReady=False` | the machine is placed and has not reached what it should do; the reason is the instance's (`WaitingForGrants`, or one of a refused call, below), and the message begins with the epoch it is of |

`ProviderUnavailable` shows only on a grant that is not Ready yet. The grants
of a running or placed Machine are not touched by an outage.

The reasons a message gives for a provider are `ProviderNotRegistered`,
`NoProviderReport`, `StaleProviderReport`, `ProviderNotReady`,
`ExclusionUndeclared` and `FenceIntegrityUnhealthy`.
A volume grant whose VolumePool is not registered fits no host either:
`ProviderIneligible` with `ProviderNotRegistered`, naming the pool.
The instance is placed on its own once a report changes for the better, or
once the pool is registered and its provider has assessed the hosts. Running
instances are never disturbed. When a provider is out on every host of a
cell, central can refuse the cell without naming that provider; the
reports show it (`kubectl get hostproviderstatuses`).

Central projects, on each ComputeCell's `status.providers`, the providers
that apply to the cell (reachable VolumePools, the network plugins of its profiles, the providers of its grants and of the Fences of its instances);
a cell's broker reads them there and reads no provider object.

## Host authorization

A Ready volume grant carries no credential. Once the
cell bound an execution to a host, it records that host on the execution's
grant (`status.hostBinding`), and the volume provider authorizes
exactly that host (`AuthorizeHost`) and writes the credential to
`status.authorization` there. Nothing of it reaches central. The computelet
stages the volume only with an authorization for its own Host incarnation.
Core refuses a provider that returns a credential from `Publish`, so upgrade
core and the volume provider together.

## Host fencing at the network

When a host is lost, its Machines run elsewhere only after it is cut off, at
the storage and at the network. Every network provider must be able to do that:
its backend declares `eri.ectobase.dev/subject-fencing`. There is no setting for
it, and nothing runs without it. evpn declares it.

A provider whose backend does not declare it is refused. Its NetworkPlugin is
`Ready=False/EndpointsUnavailable`, and the message names the capability and says
that the provider cannot cut off a lost host. No Machine with an interface of it
starts. If a backend stops declaring it later, running VMs stay, but nothing new
starts, and a Fence waits until the backend declares it again.

The cut is about the one interface: it loses its way into the network on every
host that had it. The provider needs to know nothing of the lost host. The
guest may still reach others on its own host. The lost host's other Machines
keep their network until they recover too.

evpn withdraws the routes, but does not stop a host from sending. Every host that
follows the fabric drops those frames ([The cell PoC](../get-started/status.md#known-limitations)).

The loss of a whole cell (`CellLost`) waits for no cut: the operator's
[confirmation of its exclusion](lost-cell.md#a-cells-loss)
stands for it, and the Fence says so. The `Manual` Fence of
`compute.ectobase.dev/recover` waits like any other for a lost host.

A provider may refuse a host that it cut off as a whole: such a host is not Ready
for that provider and takes no new Machine that needs it. When that ends is the
provider's to say.

## A provider that serves cells directly

A provider talks to central, and to every cell directly: with
`--cell-certificate-dir`, its client certificate for them. Central's grants only
delegate a volume or an interface to a cell. The grants and Fences that the cell makes
of it are in the cell's own API, and the provider serves them there, also while central
is away. No Machine that needs a provider starts in a cell which that provider does not
serve. [Before the first Machine](first-machine.md) has every step, in order.

**Which cells there are** the provider reads in central, from the ComputeCells. It
needs no list and no restart. It serves each cell that publishes where its API is
(`status.endpoint`, which the cell's broker writes) and has `hostRanges`:

| The ComputeCell | The provider |
|---|---|
| is new | connects |
| has another address or CA | connects anew |
| publishes a CA that another cell has already, or a host range of it | does not serve it, and goes on with the other one. It logs which cell that is and sets `ectobase_provider_cell_refused{cell}` to 1 |
| is `Retired` and empty (`Retired=True`), or gone | ends the connection. While something still names the cell the provider stays, because the grants end only with its answers |
| is `revoked` | ends the connection, until it is not revoked any more |

While central does not answer, nothing changes: the provider goes on with the cells it
knows.

**It keeps what it knows** in a ConfigMap in central's Kubernetes
(`--known-cells-configmap`): the name, UID, address, CA and ranges of each cell, 2 to
4 KiB, so about 250 cells fit. The ConfigMap is also mounted into the provider
(`--known-cells`), which reads it when it starts. So a container that restarts while
central is away serves its cells again. A new pod does too, as long as Kubernetes can
start it. The provider's chart makes the ConfigMap empty and lets the provider `get`
and `update` it, by its name. A cell that was revoked while the provider did not run is
served until central answers.

**Which cell a call is for** is decided by the ComputeCell, never by what the cell
says: its UID goes into every call the provider makes for the cell.

**The certificate.** In each cell the provider is `system:provider:<enforcer>`
in the group `ectobase:cell-providers`, by a client certificate of the
[providers' CA](certificates.md#the-providers-ca). The enforcer is `volumepool/<pool>` or the
network plugin's name, so every pool and every plugin has one certificate, for all
cells. The directory holds `tls.crt` and `tls.key`. They are mounted, so replace the
Secret to renew the certificate: the provider takes it up within a few minutes (the
kubelet updates the mounted files, and an open connection reads them again every five
minutes), without a restart. Keep the old certificate valid for that long. A stolen
one is [taken back](certificates.md#taking-back-a-providers-certificate) in each cell.

**The ranges** are `ComputeCell.spec.hostRanges`. An address outside them is never
used for the cell: the host is not Ready for the provider there, volumes are not
authorized, and a Fence that names it is `Failed`. Each message names the address. A
range shows that an address is in the cell's administrative domain. It does not show
that the cell named every address through which an old writer reaches the storage.

`hostRanges` are set when the ComputeCell is created and never change, and
no two cells' overlap. Choose them so that the cell can grow. A ComputeCell
without any is allowed, but no provider serves it directly, and no address of its hosts
is ever used, so a lost host of it is not cut off by address.

**The rate.** `--cell-api-qps` and `--cell-api-burst` (`50` and `100`) limit the
provider's requests to a cell's API. Each cell has a budget of its own, so a slow
cell takes nothing of another's. As in the other processes the limit counts for each
kind of object, not for the process as a whole.

**The network.** The provider connects to each cell's API, and nothing of the
cell connects to the provider. On the cell's side `cell.networkPolicy` limits
who reaches the cell-apiserver: `providers` and `nodes` are lists of CIDRs, and
each opens the cell-apiserver's port and nothing else of the cell. A NodePort
with `externalTrafficPolicy: Cluster` shows every client with a node's address;
set `cell.service.externalTrafficPolicy: Local` if the policy is to tell them
apart, with a `cell.server` that names the node of the cell-apiserver. On the
provider's side `egressPolicy` limits the provider to the networks you list, and the
cells' APIs have to be in one of them. It is off by default, since a policy
without Ceph or central in it cuts the provider off, and it does not apply to
the evpn controller while that runs in its node's network
(`controller.hostNetwork`, the default). Both need a network plugin that
enforces NetworkPolicies.

**One process for all cells.** One process serves all cells of a pool or plugin. What
that has to guarantee, each on its own:

| Guarantee | Today |
|---|---|
| a cell acts only on what central delegated to it | required |
| one writer per volume | required |
| a cell fences only addresses in its own ranges | required |
| the content of a request is bounded, and a malformed one stops only itself | required |
| a cell that sends many requests for long does not slow down the others | not yet |
| the others stay available when the shared provider, backend or network fails | no |

Everything of the **evpn** controller runs inside one election, and
`controller.replicas` adds standbys. The controller's own state (FabricSubjects, the
FabricEpoch, its election Lease) is in central's kube-apiserver by default, so
a cell recovers a Machine without central's ectobase API, but not without that
kube-apiserver. `controller.state.kubeconfigSecret` names another API server
for it. The chart then puts what that one needs into the ConfigMap
`<release>-controller-state`, for you to apply there. Decide it at the first
install: moving the state is not supported, and the controller refuses to
start on an empty state while central still has one.

## Adding a cell that providers serve directly

1. **Choose the ranges** of the storage addresses that the cell's hosts have
   and will have. They must not overlap another cell's.

2. **Create the ComputeCell** in central, with the ranges; they cannot be
   added later.

   ```yaml
   apiVersion: compute.ectobase.dev/v1alpha1
   kind: ComputeCell
   metadata: {name: cell-a}
   spec:
     lifecycle: Cordoned          # Active once the last step is done
     hostRanges: [10.1.0.0/24]
   ```

3. **Install the cell**: its certificates and its [chart](cell.md#a-cell), and
   [let it join central](central.md#the-broker-and-its-credentials).
   `cell.hosts[].storageAddresses` must be in the ranges. With
   `cell.networkPolicy`, list where the providers connect from.

4. **Wait for the providers.** The cell's broker publishes the address and the CA, and
   each provider then connects by itself and renews its Lease in the cell. The
   broker lists those that do on the ComputeCell:

   ```
   kubectl get computecell cell-a -o jsonpath='{.status.servingProviders}'
   ```

   If one is missing, look at the provider's log: it names the cell and what
   is wrong. Or it is well on none of the cell's hosts, which its
   `HostProviderStatus` objects in the cell say. Central places a delegated Machine only in a cell that lists every
   provider of its volumes and interfaces. Then set the ComputeCell's `lifecycle`
   to `Active`.

To remove a cell, retire and delete its ComputeCell ([Cells](central.md#cells)). The providers
need no change.
