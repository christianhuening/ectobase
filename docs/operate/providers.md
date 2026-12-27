---
title: "Connect providers"
description: "Install the providers for disks and networks, and how a provider is known, trusted and found ready"
---

# Connect providers

A provider brings the disks or the networks. Each has two halves: a **controller** in central, which talks
to the backend, and a **plugin** on every host, which gives a VM its disk or its interface. The first
sections install Ceph for disks and evpn for networks. The rest says how ectobase knows a provider and when
it takes it for ready. Read that when a Machine waits for a provider, or when you run a provider of your own.

Every VM needs at least one disk, so you need at least one storage provider. The guide of each provider has
all its settings and the operation of its backend:
[ceph](https://github.com/ectobase/ectobase-provider-ceph/blob/main/docs/operations.md),
[evpn](https://github.com/ectobase/ectobase-provider-evpn/blob/main/docs/operations.md),
[local-ephemeral](https://github.com/ectobase/ectobase-provider-local-ephemeral/blob/main/docs/operations.md).

What holds for all of them:

- Run each `helm` command in a checkout of the provider's repository. With images that you built, add
  `--set image.tag=<its revision>`.
- `certManager.enabled: true` lets cert-manager issue the certificate with which the controller reaches the
  cells. It needs the `Issuer` that [central](central.md#install-it) makes with the same setting. If it is
  missing, the installation fails and says so. With a PKI of your own, fill the Secret that the message
  names.
- The controllers always run in `ectobase-providers`. **Install the release in another namespace.** Every
  ServiceAccount in `ectobase-providers` counts as a provider, and central lets none of them register one.
- A job of the chart registers the provider in central after every installation and upgrade.

## Ceph, for persistent disks

You need a Ceph cluster that central and all hosts reach, a pool with the application `rbd` for ectobase
alone, and a user for the provider. The provider's guide has the
[pool](https://github.com/ectobase/ectobase-provider-ceph/blob/main/docs/operations.md#the-pool) and the
[user with its rights](https://github.com/ectobase/ectobase-provider-ceph/blob/main/docs/operations.md#the-providers-cephx-user).

1. **Give the controller its access to Ceph**, in central. The keys have to be named `ceph.conf` and
   `keyring`:

    ```sh
    kubectl --context central -n ectobase-providers create secret generic ceph-conf \
      --from-file=ceph.conf=ceph.conf
    kubectl --context central -n ectobase-providers create secret generic ceph-keyring \
      --from-file=keyring=ceph.client.ectobase.keyring
    ```

2. **Install the controller** in central, with `ceph-central.yaml`:

    ```yaml
    certManager:
      enabled: true
    volumePools:
      - name: ceph-a
        cephConfSecret: ceph-conf
        keyringSecret: ceph-keyring
        flags:
          pool: ceph-a                     # the VolumePool in ectobase, at most 37 characters
          provisioner: ceph.ectobase.dev   # what a VolumeClass names
          capacity: 1Ti
          ceph-pool: ectobase              # the pool in Ceph
          ceph-user: ectobase              # client.ectobase
    volumeprovider:
      secretNamespaces: []                 # namespaces whose Volumes import from a private registry
    ```

    ```sh
    helm --kube-context central install ceph deploy/helm/ectobase-provider-ceph \
      -n ectobase-system -f ceph-central.yaml
    ```

3. **Install the plugin** in the cell, in the namespace of the cell's release, with `ceph-cell.yaml`. It uses
   the Secret `ectobase-volumeplugin-<host>` that the cell's chart made:

    ```yaml
    volumeplugin:
      enabled: true
      hosts:                               # as in cell.hosts
        - {name: host-1, node: worker-1}
      nodeSelector: {ectobase.dev/host: "true"}
      tolerations:
        - {key: ectobase.dev/host, operator: Exists, effect: NoSchedule}
    ```

    ```sh
    helm --kube-context cell-a install ceph-hosts deploy/helm/ectobase-provider-ceph \
      -n ectobase-system -f ceph-cell.yaml
    ```

4. **Make the class** that users name in their Volumes:

    ```sh
    kubectl --context central apply -f - <<EOF
    apiVersion: storage.ectobase.dev/v1alpha1
    kind: VolumeClass
    metadata:
      name: ceph
    spec:
      provisioner: ceph.ectobase.dev
      allowExpansion: true
      liveMigration: true
    EOF
    ```

    `liveMigration: true` only allows it. [Live migration](live-migration.md) is off until you turn it on
    at the providers too.

## evpn, for networks

evpn connects the hosts with BGP and VXLAN. Beside the controller it has route reflectors, which every host
has to reach. They run on nodes of central's Kubernetes here.

!!! warning "Decide now where the controller keeps its records"
    By default they are in the kube-apiserver of central's Kubernetes. While that is away, no cell recovers a
    Machine with an evpn interface. `controller.state.kubeconfigSecret` names another API server, which you
    then run and back up. **The records cannot be moved once there are VMs**,
    and an old copy of them must not be restored: they keep a run that was cut off out of the network. The
    provider's guide says [what the other one needs](https://github.com/ectobase/ectobase-provider-evpn/blob/main/docs/operations.md#cells).

1. **Make two passwords** for the BGP sessions. The hosts get only the first one:

    ```sh
    for c in central cell-a; do
      kubectl --context $c create namespace ectobase-evpn-system
    done
    (umask 077; openssl rand -hex 16 | tr -d '\n' > clients; openssl rand -hex 16 | tr -d '\n' > originators)
    kubectl --context central -n ectobase-evpn-system create secret generic bgp-clients --from-file=password=clients
    kubectl --context cell-a  -n ectobase-evpn-system create secret generic bgp-clients --from-file=password=clients
    kubectl --context central -n ectobase-evpn-system create secret generic bgp-originators --from-file=password=originators
    kubectl --context central -n ectobase-providers   create secret generic bgp-originators --from-file=password=originators
    rm clients originators
    ```

2. **Install the controller and the reflector** in central, with `evpn-central.yaml`. Both run in the network
   of their node, here the node `central-1` with the address `10.0.1.1`:

    ```yaml
    certManager:
      enabled: true
    bgpPasswords:
      existingSecrets: {clients: bgp-clients, originators: bgp-originators}
    controller:
      nodeSelector: {kubernetes.io/hostname: central-1}
      flags:
        rr: [10.0.1.1]              # the reflectors
    rr:
      nodeSelector: {kubernetes.io/hostname: central-1}
      flags:
        clients: [10.0.0.0/24]      # the networks that the hosts connect from
        originator: [10.0.1.1]      # the nodes of the controller
    node:
      enabled: false
    ```

    ```sh
    helm --kube-context central install evpn deploy/helm/ectobase-provider-evpn \
      -n ectobase-evpn-system -f evpn-central.yaml
    ```

    With one reflector, its failure together with that of the controller stops the network. For production
    set `rr.replicas: 2`, a selector for two nodes, and both addresses in every `rr` list.

3. **Install the agent on the hosts** of the cell, with `evpn-cell.yaml`:

    ```yaml
    bgpPasswords:
      existingSecrets: {clients: bgp-clients, originators: bgp-originators}
    controller:
      enabled: false
    rr:
      enabled: false
    node:
      nodeSelector: {ectobase.dev/host: "true"}
      tolerations:
        - {key: ectobase.dev/host, operator: Exists, effect: NoSchedule}
      flags:
        rr: [10.0.1.1]
    ```

    ```sh
    helm --kube-context cell-a install evpn-hosts deploy/helm/ectobase-provider-evpn \
      -n ectobase-evpn-system -f evpn-cell.yaml
    ```

    The agent uses the node's IP as its address in the fabric (`node.flags.vtep-address`). That address has
    to be in the host's `storageAddresses`, or the controller refuses the host's interfaces.

4. **Say which cells the network spans.** evpn serves only cells with this label. `default` is the fabric
   (`controller.flags.fabric`):

    ```sh
    kubectl --context central label computecell cell-a evpn.ectobase.dev/fabric=default
    ```

5. **Make the class** that users name in their interfaces:

    ```sh
    kubectl --context central apply -f - <<EOF
    apiVersion: networking.ectobase.dev/v1alpha1
    kind: NetworkAttachmentClass
    metadata:
      name: evpn
    spec:
      plugin: evpn.ectobase.dev
      selectors:
        - cel:
            expression: 'plugin.attributes["evpn.ectobase.dev/fabric"].string == "default"'
      liveMigration: true
      deviceKinds: [TAP]
    EOF
    ```

## Disks on the host itself

The provider local-ephemeral makes disks on the VM's own host. **What is on them is gone when the VM starts
anew**, moves or loses its host. The provider's guide has the steps. In short:

- Each host needs a file system of its own, XFS or btrfs, at `/var/lib/ectobase/local-ephemeral`.
- The machine runtime needs `vm-writable-paths: /var/lib/ectobase/local-ephemeral/disks`
  ([Install the machine runtime](hosts.md#install-the-machine-runtime)).
- The chart is installed twice, as with Ceph: `volumeprovider.enabled` in central, `volumeplugin.enabled` in
  the cell.
- Decide before the first Volume where the records are (`volumeprovider.state.kubeconfigSecret`). They cannot
  be moved either.

## Check both sides

1. **In central** every provider is Ready:

    ```sh
    kubectl --context central wait volumepool/ceph-a networkplugin/evpn.ectobase.dev \
      --for=condition=Ready --timeout=5m
    ```

2. **The cell is served** by all of them. This lists the providers that central may use there:

    ```sh
    kubectl --context central get computecell cell-a -o jsonpath='{.status.servingProviders}'
    ```

    A new cell refuses every provider for up to two minutes, until it has their CA.

3. **On the host** both plugins are ready:

    ```sh
    kubectl --kubeconfig cell-a-admin.kubeconfig get host host-1 \
      -o jsonpath='{.status.volumePlugins}{"\n"}{.status.networkPlugins}{"\n"}'
    ```

If a provider is missing in step 2:

| Look at | It shows |
|---|---|
| the Lease that it renews in the cell: `kubectl --kubeconfig cell-a-admin.kubeconfig -n ectobase-election get lease volume-pool.ceph-a network-plugin.evpn.ectobase.dev` | whether it reaches the cell |
| the log of the provider's controller | the name of the cell, and what is wrong |
| `kubectl --kubeconfig cell-a-admin.kubeconfig get hostproviderstatuses -o yaml` | whether it is well on a host, and why not |

Then [create the first Machine](first-machine.md).

## Provider identities

Central takes what a provider reports only from the identity that is registered for it: a ServiceAccount of
the namespace `ectobase-providers`, by name **and UID**. The charts of the providers register it. Without the
chart, do it yourself: a volume provider on its VolumePool, a network provider on a NetworkPlugin with the
name of its plugin.

```yaml
apiVersion: storage.ectobase.dev/v1alpha1
kind: VolumePool
metadata:
  name: ceph-a
spec:
  identityRef: {name: ceph-a, uid: <ServiceAccount UID>}
---
apiVersion: networking.ectobase.dev/v1alpha1
kind: NetworkPlugin
metadata:
  name: evpn.ectobase.dev
spec:
  identityRef: {name: evpn, uid: <ServiceAccount UID>}
```

**What the identity may write.** A Volume and its grants belong to the pool of that name, a network grant to
the plugin that its `spec.pluginRef` names by name and UID. Of its own objects a provider writes

- the status of its VolumePool or NetworkPlugin, of its grants, and of its Volumes;
- its own entry on each Fence, and its reports on hosts (`HostProviderStatus`);
- its own finalizer on a grant or a Volume, and the labels of its VolumePool.

It writes no spec, and creates or deletes none of these objects.

**What a chart brings.** Central's chart makes the namespace and the ClusterRoles `ectobase-volume-provider`
and `ectobase-network-provider`. A provider's own chart brings its ServiceAccount and the binding to the
role, its registration, a Role for its Lease, its leader election, and for a volume provider the right to
read pull Secrets. A Volume whose pull Secret the provider may not read waits with
`Ready=False/SourcePullFailed`. Whatever registers a provider runs outside of `ectobase-providers`, and has to
be allowed to update the VolumePool or NetworkPlugin of that name.

!!! warning "Never delete a VolumePool or NetworkPlugin and create it again"
    Under the same name it is another provider. The new one gets no call for the grants of the old one:
    they show `Ready=False/NoProvider`, and wait for an operator
    ([A network provider that was registered again](change-providers.md#a-network-provider-that-was-registered-again)).
    Central refuses the deletion while a Volume, a grant or a Fence needs the provider
    ([Removing a provider](change-providers.md#removing-a-provider)).

A new ServiceAccount, or another `identityRef`, replaces the identity, and central refuses the old one at
once. Every replica of a provider runs as the same ServiceAccount.

**The provider's Lease.** The leading replica renews `volume-pool.<pool>` or `network-plugin.<plugin>` every
10 seconds, for 40 seconds. While nobody renews it, the grants that are not Ready yet show
`ProviderAvailable=False/NoProvider`. In central the Lease is in `--provider-lease-namespace`
(`ectobase-system`), which has to equal the flag of that name of the controller manager. The provider needs
`get`, `create`, `update` and `patch` on that one Lease, and the admission policy `ectobase-provider-leases`
lets nobody else create it. In a cell the Lease is in `ectobase-election`.

## Provider readiness and placement

A Machine is placed on a host only if every provider that it uses is ready for that host: the machine
runtime, the storage provider of each volume, and the network provider of each interface. A provider that it
does not use does not matter. A Machine without interfaces is placed while the network is out.

**A provider is ready for a host** if its report on the host (`HostProviderStatus`)

- is of the present incarnation of the host, and current;
- has `Ready=True`;
- says whether the provider guarantees to exclude a lost host (`status.exclusionGuarantee`, `Provided` or
  `NotProvided`), with `FenceIntegrityHealthy=True` if it does. `Provided` cannot be taken back while a Fence
  names the provider or a grant depends on it.

**The age of a report means nothing.** A provider looks at every host at least every 10 seconds, but writes
only when something changed. All its reports are current as long as it renews its Lease, and the number that
counts its rounds on that Lease rises at least every 90 seconds. When either stops, all of its reports are
out of date, until it has looked at the hosts again. So to see whether a provider is alive, look at its
Lease.

A Machine that waits for a provider says so. The first three rows show before it has a cell:

| Condition of the Machine | Meaning |
|---|---|
| `VolumesReady=False` or `NetworkReady=False`, `NoProvider` | no process of the provider runs for the pool or the plugin. The message names it and the volume or interface |
| the same, `ProviderUnavailable` | the provider runs, but its backend is not ready, for example because Ceph is out. The message names the VolumePool or NetworkPlugin and the volume or interface |
| `HostScheduled=False`, `Unschedulable` | no cell takes the Machine. The message says how many cells central looked at and what ruled them out, and of those without room, how many hosts are schedulable, in quarantine or draining. It names a provider that does not serve the cell |
| `HostScheduled=False`, `NoProvider` | a provider does not serve the Machine's cell any more. The message names the cell, the volume or interface and the pool or plugin. Start the provider, or see in its log why it does not reach the cell |
| `HostScheduled=False`, `IntegrityIncident` | the storage provider refuses a volume because of an integrity incident, before the Machine has a host. The message has the volume and the provider's answer. The Machine stays in its cell, as another one has the same storage, and starts by itself once the incident is resolved |
| `HostScheduled=False`, `ProviderIneligible` | a host has room, but a provider is not ready for it. The message names the provider and why. The cell gives the Machine back to central, if it reaches central |
| `HostScheduled=False`, `NoFit` | no host has the room, the plugins or the volume drivers. The cell gives the Machine back in the same way |
| `InstanceReady=False` | the Machine has a host and is not yet as it should be. The reason is the instance's: `WaitingForGrants`, or [that of a refused call](hosts.md#activation-needs-an-allocation). The message begins with the epoch |

What a message can say of a provider: `ProviderNotRegistered`, `NoProviderReport`, `StaleProviderReport`,
`ProviderNotReady`, `ExclusionUndeclared` or `FenceIntegrityUnhealthy`. A volume whose pool is not registered
fits no host (`ProviderIneligible` with `ProviderNotRegistered`).

The Machine is placed by itself once a report gets better. What runs is never disturbed by an outage. If a
provider is out on every host of a cell, central can refuse the cell without naming the provider. Its reports
show it: `kubectl --context central get hostproviderstatuses`.

Which providers matter to a cell is in its ComputeCell's `status.providers`: the pools that it can reach, the
network plugins of its hosts, and those of its grants and Fences.

## Host authorization

A volume grant that is Ready has no credential. Once a cell has chosen the host of a VM, it writes that host
on the VM's grant in the cell (`status.hostBinding`). The volume provider then authorizes exactly this host
and writes the credential beside it (`status.authorization`). The computelet uses a volume only with an
authorization for its own incarnation, and central never sees the credential.

**Upgrade core and the volume provider together.** Core refuses a provider that returns a credential from
`Publish`.

## Host fencing at the network

When a host is lost, its Machines run elsewhere only after it is cut off, at the storage and at the network.
Every network provider has to be able to do that: its backend declares `eri.ectobase.dev/subject-fencing`.
evpn does.

A provider that does not declare it is refused. Its NetworkPlugin is `Ready=False/EndpointsUnavailable`, the
message names the capability, and no Machine with one of its interfaces starts. If a backend stops declaring
it later, VMs that run stay, nothing new starts, and a Fence waits until the backend declares it again.

**What is cut off** is the one interface: it loses its way into the network on every host that had it. The
guest may still reach others on its own host. The other Machines of the lost host keep their network until
they are recovered too. evpn withdraws the routes, but does not stop a host from sending. Every host that
follows the fabric drops those frames
([Known limitations](../get-started/status.md#known-limitations)).

**The loss of a whole cell** (`CellLost`) waits for no cut at the network. The operator's
[confirmation](lost-cell.md#a-cells-loss) that nothing runs there stands for it, and the Fence says so. A
`Manual` Fence, from `compute.ectobase.dev/recover`, waits like that of a lost host.

A provider may refuse a host that it cut off as a whole. The host is then not ready for this provider, and
takes no new Machine that needs it. The provider says when that ends.

## A provider that serves cells directly

A provider talks to central and to every cell. Central's grants only lend a volume or an interface to a cell.
The cell then makes grants and Fences of its own, and the provider serves them there, also while central is
away. No Machine starts in a cell that one of its providers does not serve.

**Which cells there are** the provider reads in central, from the ComputeCells. It needs no list and no
restart. It serves each cell that has `hostRanges` and publishes where its API is (`status.endpoint`, which
the cell's broker writes):

| The ComputeCell | The provider |
|---|---|
| is new | connects |
| has another address or CA | connects anew |
| publishes a CA or a host range that another cell has already | does not serve it, and goes on with the other one. It logs which cell that is, and sets `ectobase_provider_cell_refused{cell}` to 1 |
| is `Retired` and empty (`Retired=True`), or gone | ends the connection. While something still names the cell it stays, because the grants end only with its answers |
| is `revoked` | ends the connection, until it is not revoked any more |

While central does not answer, the provider goes on with the cells that it knows.

**It keeps what it knows** in a ConfigMap in central's Kubernetes (`--known-cells-configmap`): the name, UID,
address, CA and ranges of each cell, 2 to 4 KiB each, so about 250 cells fit. The ConfigMap is also mounted
(`--known-cells`), so a pod that starts while central is away serves its cells again, as long as Kubernetes
can start it. The provider may `get` and `update` this ConfigMap only. A cell that was revoked while the
provider did not run is served until central answers.

**Which cell a call is for** follows from the ComputeCell, never from what the cell says. Its UID is in every
call that the provider makes for the cell.

**Its certificate** (`--cell-certificate-dir`, with `tls.crt` and `tls.key`) is of the
[providers' CA](certificates.md#the-providers-ca). In each cell the provider is `system:provider:<enforcer>` in
the group `ectobase:cell-providers`. The enforcer is `volumepool/<pool>` or the name of the network plugin, so
each pool and each plugin has one certificate for all cells. To renew it, replace the Secret. The provider
takes it up within a few minutes without a restart, so keep the old one valid for that long. A stolen one is
[taken back](certificates.md#taking-back-a-providers-certificate) in each cell.

**An address outside of `hostRanges`** is never used for the cell: the host is not ready for the provider,
its volumes are not authorized, and a Fence that names the address is `Failed`. Each message has the address.
See [Which addresses belong to a cell](central.md#which-addresses-belong-to-a-cell).

**How many requests it sends.** `--cell-api-qps` and `--cell-api-burst` (50 and 100) limit the requests to each
cell's API, counted for each kind of object. Each cell has a budget of its own, so a slow cell takes nothing
from another one.

### Limit the network between a provider and the cells

The provider connects to each cell's API. Nothing of a cell connects to the provider. You can limit both
sides, with a network plugin that enforces NetworkPolicies:

- **At the cell**, `cell.networkPolicy` limits who reaches the cell-apiserver. `providers` and `nodes` are
  lists of CIDRs, and each opens that one port. A NodePort with `externalTrafficPolicy: Cluster` shows every
  client with the address of a node. If the policy is to tell them apart, set
  `cell.service.externalTrafficPolicy: Local`, with a `cell.server` that names the node of the
  cell-apiserver.
- **At the provider**, `egressPolicy` limits the provider to the networks that you list. The APIs of the
  cells have to be in one of them, and so have central and the backend, or it is cut off from them. It is off
  by default. It does not apply to the evpn controller while that runs in its node's network
  (`controller.hostNetwork`, the default).

### One process for all cells

One process serves all cells of a pool or plugin. What that has to guarantee:

| Guarantee | Today |
|---|---|
| a cell acts only on what central lent to it | required |
| one writer per volume | required |
| a cell fences only addresses in its own ranges | required |
| the content of a request is bounded, and a malformed one stops only itself | required |
| a cell that sends many requests for long does not slow down the others | not yet |
| the others stay available when the shared provider, backend or network fails | no |

The whole **evpn** controller runs in one election, and `controller.replicas` adds standbys. Its records
(FabricSubjects, the FabricEpoch, its election Lease) are where you decided
[at the installation](#evpn-for-networks). By default a cell recovers a Machine without central's ectobase
API, but not without the kube-apiserver of central's Kubernetes. With `controller.state.kubeconfigSecret` the
chart puts what the other API server needs into the ConfigMap `<release>-controller-state`, for you to apply
there. The controller refuses to start with empty records while central's Kubernetes still has some.

## Adding a cell that providers serve directly

A cell that comes later is found by the providers on their own. To place nothing there before all is well:

1. Create its ComputeCell with `lifecycle: Cordoned`, and [install the cell](cell.md#installing-a-cell) and its
   [machine runtime](hosts.md#install-the-machine-runtime).
2. Install the host halves of the providers in the cell. For evpn also add the hosts' networks to
   `rr.flags.clients`, and label the ComputeCell. If you limit the network, open it for the new cell on
   [both sides](#limit-the-network-between-a-provider-and-the-cells).
3. [Check](#check-both-sides) that every provider serves it. Central gives the cell only Machines whose
   providers are all in its `status.servingProviders`.
4. Open the cell:

    ```sh
    kubectl --context central patch computecell <cell> --type=merge -p '{"spec":{"lifecycle":"Active"}}'
    ```

To remove a cell, see [Take a cell out of service](central.md#take-a-cell-out-of-service).
