---
title: "Install central"
description: "What central's Kubernetes needs, how to install central, and how cells are registered and connected"
---

# Install central

Central is where people create Machines, Volumes and networks, and where each Machine gets its cell. It
runs in a Kubernetes cluster of its own, behind that cluster's kube-apiserver. The first two sections
install it. The rest is for later: how central registers a cell, when it places Machines there, and how
a cell's agent keeps its connection.

## What central's Kubernetes needs { #central-requirements }

1. **Kubernetes 1.33 or later, with one flag set on the kube-apiserver**:
   `--requestheader-uid-headers=X-Remote-Uid`. With it ectobase learns the UID of each user. A provider
   is known by the UID of its ServiceAccount, so without the flag every provider is refused. With
   kubeadm and kind this is a patch of the `ClusterConfiguration`, as in
   [`hack/kind-central.yaml`](https://github.com/ectobase/ectobase/blob/main/hack/kind-central.yaml):

    ```yaml
    kind: ClusterConfiguration
    apiServer:
      extraArgs:
        requestheader-uid-headers: X-Remote-Uid
    ```

    Check it. This prints `["X-Remote-Uid"]`:

    ```sh
    kubectl --context central -n kube-system get configmap extension-apiserver-authentication \
      -o jsonpath='{.data.requestheader-uid-headers}'
    ```

2. **Bootstrap tokens and signed client certificates.** A cell joins with a bootstrap token, and gets a
   client certificate. The kube-apiserver needs `--enable-bootstrap-token-auth`, and the
   kube-controller-manager has to sign for `kubernetes.io/kube-apiserver-client`. kubeadm and kind have
   both. A certificate is valid for what `--cluster-signing-duration` says, one year by default.

3. **An address that every cell reaches.** The agents of the cells connect to central's kube-apiserver.

!!! danger "The group `ectobase:cells` belongs to the cells alone"
    Central treats every member of this group as a cell, and serves it only under a name that the
    ComputeCell has now.

    - Approve no request for a certificate with `O=ectobase:cells` by hand, unless it was made with
      `cell-join.sh --approve-by-hand`. The controller manager checks and approves the others.
    - Let no authenticator (OIDC claim mapping, an authentication webhook) map anybody to it.
    - Do not impersonate it. Central denies that. Use `system:masters` or an identity with a name.

    Whoever may approve requests for certificates of the signer `kubernetes.io/kube-apiserver-client` can
    become anybody in central, an administrator too. Give that right to administrators only.

## Install it

1. **Install cert-manager** in central's Kubernetes, as
   [its documentation](https://cert-manager.io/docs/installation/) says. It issues the API server's
   certificate, and those with which the providers reach the cells. Without it see
   [With a PKI of your own](certificates.md#with-a-pki-of-your-own).

2. **Write the values**, `central.yaml`:

    ```yaml
    certManager:
      enabled: true
    ```

3. **Install the chart.** With images that you built, add `--set image.tag=$TAG`
   ([Where the images and charts come from](install.md#where-the-images-and-charts-come-from)).

    ```sh
    helm --kube-context central install ectobase deploy/helm/ectobase \
      -n ectobase-system --create-namespace -f central.yaml
    ```

    Keep the namespace. The providers renew their Leases in `ectobase-system`. If you choose another one
    for them, set `controllerManager.flags.provider-lease-namespace` and the flag of the same name on
    every provider.

4. **See that it works**:

    ```sh
    kubectl --context central -n ectobase-system rollout status deployment/ectobase-apiserver
    kubectl --context central -n ectobase-system rollout status deployment/ectobase-controller-manager
    kubectl --context central wait --for=condition=Available --timeout=2m \
      apiservice/v1alpha1.{compute,storage,networking,runtime}.ectobase.dev
    kubectl --context central get computecells,machines,volumes -A
    ```

    The last command says `No resources found`. If it says that the server does not have such a resource
    type, an APIService is not available, and `kubectl describe apiservice` has the reason.

Now [install a cell](cell.md). To see who may do what in central, read [Access rights](rbac.md).

## How central knows a cell { #cells }

A cell is a `ComputeCell` in central. Central chooses a cell for each Machine, and the cell chooses the
host. An operator creates the ComputeCell before the cell is installed:

```yaml
apiVersion: compute.ectobase.dev/v1alpha1
kind: ComputeCell
metadata:
  name: cell-a                # a DNS label, at most 58 characters
  labels:                     # what Machines and providers select cells by
    topology.ectobase.dev/zone: zone-a
spec:
  lifecycle: Active           # Active (default) | Cordoned | Draining | Retired
  revoked: false              # true shuts the cell out at once
  failureDomain: {zone: zone-a}
  hostRanges: [10.20.0.0/16]  # the storage addresses of its hosts; fixed at creation
```

**Labels** are matched by a Machine's `spec.cellSelector`, by the topology that a grant's provider allows
(`status.allowedTopology`) and by a VolumePool's `status.reachableFrom`. They only filter, and give no
rights.

A cell is known by its name **and its UID**. If you delete a ComputeCell and create it again under the
same name, it is another cell: it gets none of the Machines of the old one, and the old certificate has no
rights.

### Which addresses belong to a cell

`hostRanges` say which host addresses central and the providers may cut off for this cell. When a host or
the whole cell is lost, central has those of its addresses fenced that are in the ranges, less any that
another host of the cell has too and that is not lost. It drops every other address, with the event
`ForeignHostAddressesNotFenced` on the Machine. So no cell can have the hosts of another one cut off, or
keep them from being cut off.

- List every network from which a host reaches the storage and the fabric.
- List no address that several hosts share, such as that of a bridge or a NAT.
- Leave room for hosts to come: **the ranges cannot be changed later.**
- Write each prefix in its canonical form. A cell has at most 64, and they overlap no other cell's.

!!! warning "A cell without ranges"
    No provider serves a cell without `hostRanges` directly, so no Machine starts there, and none of its
    hosts can be cut off by address.

A new ComputeCell is refused while a Fence of another cell names an address in its ranges.

A range proves that an address belongs to the cell. It does not prove that the cell named every address
from which an old VM reaches the storage. So the Fence of a lost host says `hostExclusionRequired`: a
provider that cannot tell from the addresses that the host is cut off reports `Failed`, and the recovery
waits until an operator [confirms that the host is off](remove-host.md#confirming-that-a-lost-host-is-off).

### When central places Machines in a cell

The ComputeCell has to be `Active`, not revoked and not `Lost`, and these conditions have to be `True`:

| Condition | `True` means |
|---|---|
| `Registered` | the cell has joined, and is not revoked |
| `Connected` | the cell renews its heartbeat Lease. Central trusts a Lease for at most `--cell-lease-duration-max` (2 minutes) |
| `HealthReported` | the cell agent's report advanced within `--cell-health-deadline` (100 seconds) |
| `Trusted` | every connected cell has the CA of this one, and it has theirs ([Trusted](certificates.md#trusted)) |
| `SchedulingReady` | the cell's scheduler works, and at least one host takes Machines |

Four more are for you to watch, and stop no placement:

| Condition | It says |
|---|---|
| `ExecutionHealthy` | whether the hosts in service are live and Ready |
| `RecoveryControllerReady` | whether the cell controller manager works, which recovers Machines |
| `CredentialRenewal` | until when the cell can reach central ([below](#watch-the-certificate)) |
| `DeliveryHealthy` | whether the cell takes what central sends ([below](#when-the-cell-refuses-a-change)) |

Among the cells that are left, central goes by the Machine's `cellSelector`, by where its grants may be,
and by what the cell reports in its status:

| Field | What it has |
|---|---|
| `classes` | how many Machines of each class fit, and how many are there |
| `networkProfiles` | the sets of network plugins that its healthy hosts have |
| `servingProviders` | the providers that serve the cell: their Lease in the cell is renewed, and they are well on a healthy host |

**A cell is lost** when its heartbeat has stayed expired for `--cell-grace` (5 minutes): `Lost=True`,
reason `HeartbeatLost`. If another holder or none is in the Lease, it counts as last renewed when central
first saw it like that. Only an operator ends a loss, and nothing on a lost cell is recovered before one
confirms that nothing runs there any more: [A lost cell](lost-cell.md).

### Take a cell out of service

`spec.lifecycle` is the operator's: `Active ↔ Cordoned ↔ Draining → Retired`. A new cell starts `Active`
or `Cordoned`. `ectoctl cell cordon`, `drain` and `activate` set the first three, and `ectoctl cell list` shows
them:

```sh
ectoctl --context central cell drain <cell>
# or one step at a time, from Active to Cordoned to Draining:
kubectl --context central patch computecell <cell> --type=merge -p '{"spec":{"lifecycle":"Cordoned"}}'
```

| Lifecycle | What happens |
|---|---|
| `Cordoned` | nothing new is placed there |
| `Draining` | the same. Now move or delete the cell's Machines. Those with `evictionStrategy: External` show `EvictionRequested=True/CellDrain`. The cell agent goes on reporting and cleaning up |
| `Retired` | allowed only from `Draining`. `Retired=False/NotEmpty` while a Machine or a grant names the cell. `Retired=True/Empty` once nothing does, and no [Fence](fences.md#a-fence-that-stays) of central's for the cell stands at a provider |

To remove a cell for good:

1. Set `Draining`, and move or delete its Machines.
2. Look for [Fences of the cell's own](fences.md#a-cell-that-is-gone-for-good). Central does not know them.
3. Set `Retired`, and wait for `Retired=True`. Until then you can go back to `Draining`. Afterwards it is
   final, and central denies the cell.
4. `kubectl --context central delete computecell <cell>`. A cell that is not retired and empty stays, with
   `Retired=False/DeletionWaits`. The providers need no change.

### Shut a cell out at once

```sh
kubectl --context central patch computecell <cell> --type=merge -p '{"spec":{"revoked":true}}'
```

Central denies the cell from then on, ends its open watches, gives it no further certificate, and places
nothing there (`Registered=False/Revoked`). The providers end their connections to it. Nothing is cleaned
up: you move or delete what ran there.

The heartbeat goes on, as its Lease is not part of ectobase's API. So the cell does not become `Lost` by
this alone. If somebody has taken it over, follow
[Shutting out a cell that somebody has taken over](lost-cell.md#shutting-out-a-cell-that-somebody-has-taken-over).

### What central makes for each cell

The controller manager makes these objects in `ectobase-cells`, and deletes them with the ComputeCell.
They have the labels `compute.ectobase.dev/cell` and `compute.ectobase.dev/cell-uid`:

- the heartbeat Lease `cell-<cell>`;
- the Role and RoleBinding `cell-<cell>-heartbeat`, with which the cell can `get`, `update` and `patch`
  that Lease and no other. The admission policy `ectobase-cell-leases` keeps it from changing the Lease's
  annotations, labels, owners and finalizers, as central has marks there, such as the cell's loss.

So the controller manager can renew the heartbeat of any cell, and it approves the cells' certificates.
Treat it as a component that you have to trust. It has no `escalate` or `bind` right, and can make no
ClusterRoleBinding.

## How a cell stays connected to central { #the-cell-agent-and-its-credentials }

Each cell runs one cell agent, `<release>-cell-agent`, in the Kubernetes that the cell runs in. In central it is
the cell: it has a client certificate in the group `ectobase:cells` with the name
`ectobase:cell:<cell>:<UID>:<number>`. The UID is that of the ComputeCell. The number is its
`spec.credentialGeneration`, 0 at first.

### Join

Once the ComputeCell exists, one command lets the cell join:

```sh
KUBECONFIG=central.kubeconfig hack/cell-join.sh cell-a | kubectl --context cell-a apply -f -
```

The script makes a bootstrap token in central that is valid for one hour. It prints the Secret
`ectobase-cell-central`, with central's address and CA, the name for the certificate, and the token.

| Option | For |
|---|---|
| `--server URL` | central's address, if the cell reaches it by another one than you do |
| `--namespace NAME` | the namespace of the cell's release, if that is not `ectobase-system` |
| `--approve-by-hand` | the token alone gets no certificate. An administrator of central looks at the request (`kubectl get csr`) and approves it (`kubectl certificate approve <name>`). Renewals are approved without them |

You can install the cell's chart before or after. The cell agent waits for the Secret, and is not ready
meanwhile.

The cell agent makes a key, and asks for the certificate with a CertificateSigningRequest. Central's
controller manager approves it if

- the token was made for this cell, or the request comes with the cell's own certificate;
- the ComputeCell has this UID and number, and is not revoked;
- the certificate has this name, the group `ectobase:cells`, the usages `digital signature` and
  `client auth`, and nothing else.

It denies everything else that a cell asks for, with the reason on the request, and leaves the requests of
others alone. The cell agent keeps certificate and key in the same Secret, and renews the certificate by
itself with 10 to 30 percent of its life left, which is after 8 to 11 months of a year.

A cell can read the requests of other cells. They contain names, UIDs and public keys, and no secret.

### Join again

A cell has to join again when its certificate has expired, when its key may be stolen, or when the
Kubernetes that it runs in was set up anew. Its registration stays, and its Machines run on.

1. If the key may be stolen, raise the number by one. The old certificate then loses its rights in
   ectobase's API at once, and on the heartbeat Lease within seconds. The number can never be lowered.

    ```sh
    kubectl --context central get computecell cell-a -o jsonpath='{.spec.credentialGeneration}'   # empty is 0
    kubectl --context central patch computecell cell-a --type=merge -p '{"spec":{"credentialGeneration":1}}'
    ```

    If nothing was stolen, leave this out: the cell then uses the old certificate until it has the new one.

2. Run the command under [Join](#join) again.

3. See that the ComputeCell is `Connected` again. If that takes longer than `--cell-grace`, the cell
   becomes `Lost`.

A second cell with the same Secret is refused, as its `CellIdentity` is another one.

If **central has a new address or a new CA**, run the script again too. The cell agent starts again with it. If
central's CA *for clients* was replaced, delete the Secret in the cell first, because central does not
know the old certificate any more.

### Watch the certificate

The cell agent reports the certificate in the ComputeCell's condition `CredentialRenewal`. Its message says
until when the cell can reach central:

| Status and reason | Meaning |
|---|---|
| `True/Renewing` | all is well |
| `False/RenewalFailing` | the last attempts at a new one failed |
| `False/CredentialExpiring` | less than a tenth of its life is left |
| `False/CredentialExpired` | it has expired. The cell has to [join again](#join-again) |

Set an alert on the cell agent's metrics `ectobase_cell_agent_central_certificate_expiry_timestamp_seconds` and
`ectobase_cell_agent_central_credential_renewal{reason}`. With an expired certificate the cell agent cannot renew
the heartbeat: `Connected` turns `False`, and after `--cell-grace` the cell is [lost](lost-cell.md). The
last `RenewalFailing` or `CredentialExpiring` stays visible meanwhile.

### Which central a cell belongs to

At its first registration the cell and central record each other. The cell has a `CellIdentity` named
`local`, and central keeps its UID in the ComputeCell's `status.registration`. The `CellIdentity` has
central's address and the fingerprints of its CAs (`spec.central`, which cannot be changed). The CAs that
the cell agent checks are in `status.trustAnchors`.

If one of them does not match any more, the `CellIdentity` reports `IdentityConflict`. That happens to a
cell that was restored from another cell's etcd, or that was given another central or a CA bundle without
any of the CAs it knew. The cell agent then stops delivering and reporting: it exits, starts again, stays
detached from central, and looks again every 30 seconds until you solve it. It tolerates a denial (401 or
403) for 60 seconds before it takes itself for not registered.

**To rotate central's CA**, let both overlap:

1. Put the old and the new CA into `ca.crt` of the Secret `ectobase-cell-central`, in every cell.
2. Wait until each cell's `CellIdentity` shows both in `status.trustAnchors`.
3. Put the new CA alone into the Secret.

**To register the same cell anew**, for example after its bundle was replaced without an overlap, or **to
move a cell to another central**, reset the registration. The cell agent never does that by itself:

```sh
kubectl --context central patch computecell <cell> --subresource=status --type=merge \
  -p '{"status":{"registration":null}}'
kubectl --kubeconfig cell-a-admin.kubeconfig delete cellidentity local
kubectl --context cell-a -n ectobase-system rollout restart deployment/ectobase-cell-agent
```

The first command goes to central, the second to the cell's API server as
[a cell admin](cell.md#become-a-cell-admin), the third to the Kubernetes that the cell runs in. The cell agent
then registers under a new identity.

### When central's API is away

If only ectobase's API in central is down, the cell agent goes on renewing the heartbeat, which is a Lease of
central's kube-apiserver. It delivers and reports again once `runtime.ectobase.dev` and
`compute.ectobase.dev` are served. The cell starts and recovers its Machines meanwhile. If the
kube-apiserver of central is down too, the heartbeat stops, and the cell still goes on.

### When the cell refuses a change

Once an instance has its host, the cell takes no change of what it was allocated: its class resources,
epoch, Machine, the grant of an interface that it has, and its binding. If central sends one, the cell agent
leaves that copy as it is, reports `DeliveryHealthy=False/FrozenFieldChange` with up to 10 copies by name,
and counts it in `ectobase_cell_agent_delivery_refused_total`. The refusal is forgotten once the copy is
delivered or gone. After a change of the cell agent's leader the condition is `Unknown/Recomputing` until it
has looked at every copy.

**Upgrade central before its cells**, so that an older central sends nothing that a newer cell refuses.

### Settings of the cell agent

They are in `cellAgent.flags`, and [the reference](../reference/cli/ectobase-cell-agent.md) has all of them. Some have
limits that depend on central:

| Flag | Default | Limit |
|---|---|---|
| `heartbeat-duration` | `40s` | at most 2 minutes, the longest that central trusts. The Lease is renewed every quarter of it |
| `health-interval`, `health-jitter` | `30s`, `10s` | their sum has to stay below central's `--cell-health-deadline` (100 seconds) |

The cell agent takes no Secret that names no CA, or another cell than its own.
