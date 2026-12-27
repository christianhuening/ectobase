---
title: "Install central"
description: "What central's Kubernetes needs, and how cells and their brokers are registered"
---

# Install central

## Central requirements

Central's kube-apiserver must run with `--requestheader-uid-headers=X-Remote-Uid`
(kube-apiserver 1.33 or later). It then publishes the header in
`kube-system/extension-apiserver-authentication`, and the aggregated
ectobase apiserver reads each user's UID from it. A provider is pinned to
its ServiceAccount's UID, so its request without a UID is denied. On kubeadm (and kind) set it with a
`ClusterConfiguration` patch, as `hack/kind-central.yaml` does:

```yaml
kind: ClusterConfiguration
apiServer:
  extraArgs:
    requestheader-uid-headers: X-Remote-Uid
```

Check it with `kubectl -n kube-system get configmap
extension-apiserver-authentication -o
jsonpath='{.data.requestheader-uid-headers}'`, which should print
`["X-Remote-Uid"]`.

A cell joins with a bootstrap token and gets a client certificate. For that
central's kube-apiserver needs `--enable-bootstrap-token-auth`, and its
kube-controller-manager signs for `kubernetes.io/kube-apiserver-client`. kubeadm and
kind have both. The certificates are valid for what
`--cluster-signing-duration` says: one year by default.

**The cells' group is reserved.** The chart binds the cells' ClusterRole
`<release>-cell` once, to the group `ectobase:cells`, and central treats
every member of that group as a cell: it serves a member only if its name is
`ectobase:cell:<cell>:<UID>:<number>`, with the UID and the
`spec.credentialGeneration` that the ComputeCell has now. It denies every other
member. Nothing but the certificates of the cells may carry that group:

- nobody approves a request for a certificate with `O=ectobase:cells` by hand,
  unless it was made with `cell-join.sh --approve-by-hand`. The controller
  manager approves the others, after it has checked them;
- no authenticator (OIDC claim mapping, an authentication webhook) may map
  an identity to it;
- an operator who impersonates the group is denied by central. Use
  `system:masters` or a named identity instead.

Whoever may approve requests for certificates of that signer can become anybody
in central, a cell and an administrator alike. Give that right to administrators only.

## Cells

A cell is registered in central as a `ComputeCell`, central's unit of
compute placement: central selects a cell, and the cell selects a host. It
is cluster-scoped and created by an operator:

```yaml
apiVersion: compute.ectobase.dev/v1alpha1
kind: ComputeCell
metadata:
  name: cell-a                # a DNS-1123 label, at most 58 characters
  labels:                     # placement topology: what selectors match
    topology.ectobase.dev/zone: zone-a
spec:
  lifecycle: Active           # Active (default) | Cordoned | Draining | Retired
  revoked: false              # emergency revocation
  failureDomain: {zone: zone-a}
  hostRanges: [10.20.0.0/16]  # the storage addresses of its hosts; fixed at creation
```

`hostRanges` say which host addresses are the cell's to have fenced. When a
host or the whole cell is lost, central cuts off those of the addresses the
cell states that are in its ranges, less any that another host of the cell
which is not lost has too. It drops every other address, with the event
`ForeignHostAddressesNotFenced` on the Machine, so no cell can have another
cell's hosts cut off, or keep them from being cut off. List every network a
host reaches the storage and the fabric from, and no address that hosts share
(a bridge's, a NAT's). The prefixes are canonical, at most 64, and overlap no
other cell's; they cannot be changed, and a cell without them has no address
fenced. A cell created with ranges that contain an address a standing Fence of
another cell names is refused until that Fence is gone. A range proves that an
address is in the cell's administrative domain, not that the cell disclosed
every address through which an old writer reaches the storage. A provider that
serves the cell directly has its own copy of the ranges: see [A provider that
serves cells directly](providers.md#a-provider-that-serves-cells-directly).

The Fence of a lost host therefore says `hostExclusionRequired`. A provider
that cannot establish from the addresses that the host is cut off reports
`Failed`, and the recovery waits: the Machine's `Recovery` condition (in the
cell, the assignment's `LocalRecovery`) names the Fence, what is missing and
the way out. Once the host is off, or was restarted since, an operator
annotates that Fence with the evidence. That the host is only disconnected is
not enough. If the operator deletes the Fence as well, what it blocks is taken back
([Ending a Fence early](fences.md#ending-a-fence-early)):

```sh
kubectl -n <namespace> annotate fence <fence> \
  runtime.ectobase.dev/host-exclusion-confirmed="powered off, ticket 4711"
```

On a Fence of central's that takes the RBAC verb `confirm-exclusion` on
`fences` in `runtime.ectobase.dev`, which a cluster admin has and no role of
the chart. On a cell's own Fence it takes a cell admin. No controller, broker
or provider can set it, and no Fence is created with it.

The cell's labels are its placement topology: a Machine's
`spec.cellSelector`, a grant's `status.allowedTopology` (its provider's) and
a VolumePool's `status.reachableFrom` select over them. Labels only filter;
they authorize nothing.

Central commits an instance and its grants to a cell by name and UID
(`spec.cellRef: {name, uid}`, set once, with the index label
`runtime.ectobase.dev/cell=<name>`). A cell reaches only
what names its cell's current UID: a cell deleted and created again under
the same name is another cell and inherits no assignment. A cell is
deleted only once it is Retired and empty (below).

How a cell groups its hosts is its own. There is no central `MachinePool`
any more (removed; hard cutover): recreate labs that had one.

**What central makes per cell.** The controller manager (its
CellReconciler) creates these objects for each `ComputeCell`, and deletes
them when it releases the cell:

- the heartbeat Lease `ectobase-cells/cell-<cell>`;
- the Role and RoleBinding `cell-<cell>-heartbeat`, which let the name in the cell's
  certificate `get`, `update` and `patch` that Lease only. RBAC does not tell the fields of a
  Lease apart, so the chart's admission policy `ectobase-cell-leases` lets a cell
  change no annotation, label, owner or finalizer of it: central keeps its own
  marks there, the cell's loss among them.

Each object carries the labels `compute.ectobase.dev/cell` and
`compute.ectobase.dev/cell-uid` and an ownerReference to its
`ComputeCell`. A cell recreated under the same name therefore gets new
objects, and the certificate of its predecessor names another UID and has no
rights. Kubernetes' garbage
collector deletes any object left behind once its `ComputeCell` is gone.
To make these objects, the controller manager holds the same rights in the
namespace (Kubernetes' escalation prevention), but no `escalate`,
`bind` or ClusterRoleBinding rights. It can renew any cell's heartbeat, and
it approves the cells' certificates, so treat it as a trusted central
component.

**Conditions.** The CellReconciler writes `Registered` (the cell is registered and
not revoked), `Connected` (the
heartbeat Lease is renewed by the registered `CellIdentity`; a cell's
Lease duration counts as at most `--cell-lease-duration-max`, 2m),
`HealthReported` (the broker's report advanced within
`--cell-health-deadline`, 100s), `Trusted` (every connected cell has the CA of this
one, and it has theirs: [below](certificates.md#trusted)) and `Retired`. The broker writes
`SchedulingReady`, `ExecutionHealthy`, `RecoveryControllerReady` and
`CredentialRenewal`, and the cell's capacity report: `status.classes`
(allocatable and allocated per machine class), `status.networkProfiles`
(the plugin sets of its healthy hosts) and `status.servingProviders`, the providers
whose Lease in the cell it saw renewed and that are well on a healthy host. Central places on a cell only if it is
`Active`, not revoked, not `Lost`, and `Registered`, `Connected`,
`HealthReported`, `SchedulingReady` and `Trusted` are True; among those, by the
Machine's `cellSelector`, its grants' allowed topology, the network
profiles and the class's capacity, and for a delegated Machine by
`status.servingProviders`. A heartbeat expired for `--cell-grace`
(5m) makes central declare the cell lost: a loss marker on the heartbeat
Lease, which `Lost=True/HeartbeatLost` projects, naming the loss ID. The Lease
of a registered cell that shows no renewal by it, because another holder or none
is in it, counts as one that was last renewed when central first saw it like that,
for `--cell-lease-duration-max`. Only
the operator's readmission clears it, and nothing placed on a Lost cell is
recovered before the operator confirms its exclusion ([A cell's
loss](lost-cell.md#a-cells-loss)).

**Lifecycle and retirement.** `spec.lifecycle` is the operator's:
`Active ↔ Cordoned ↔ Draining → Retired`. A new cell starts `Active` or
`Cordoned`.

- **Cordoned** and **Draining** place nothing new. Draining is where the
  operator migrates or deletes the cell's Machines. Those with
  `evictionStrategy: External` show `EvictionRequested=True/CellDrain`. The broker keeps its
  full scope to reflect and clean up.
- **Retired** is admitted from Draining. The CellReconciler then checks
  that no instance or grant names the cell and sets `Retired=True/Empty`
  (`NotEmpty` while some remain). It waits as well until nothing stands at a provider of a
  [Fence](fences.md#a-fence-that-stays) of central's that names the cell. Look for the cell's
  [own Fences](fences.md#a-cell-that-is-gone-for-good) first: central does not know them.
  Until it is empty, the cell may go back
  to Draining; once `Retired=True`, Retired is final and the cell is
  denied.
- **Deletion.** `kubectl delete computecell <cell>` waits on the finalizer
  `compute.ectobase.dev/cell-protection` until the cell is Retired and
  empty (`Retired=False/DeletionWaits` meanwhile). The CellReconciler then
  deletes the cell's objects and releases it.

**Emergency revocation.** `kubectl patch computecell <cell> --type=merge -p
'{"spec":{"revoked":true}}'` denies the cell at once and closes
its open watches. It gets no further certificate. The cell is `Registered=False/Revoked` and placement
stops. Nothing is cleaned up for you: the operator removes or moves what
ran there. The heartbeat goes on, as its Lease is not part of ectobase's API, so
the cell does not become Lost by this alone. For a cell that somebody has taken
over, see [Shutting out a cell that somebody has taken
over](lost-cell.md#shutting-out-a-cell-that-somebody-has-taken-over).

**Registration.** The cell's broker creates the cell-local `CellIdentity`
`local` and records its UID in the
`ComputeCell`'s `status.registration` (a compare-and-swap). A cell whose
identity no longer matches reports `IdentityConflict` on its
`CellIdentity` and stops ([below](#the-broker-and-its-credentials)). That
happens to a cell restored from another cell's etcd, pointed at another
or pointed at another central.

**Resetting a registration** (`status.registration: null`) stops the cell
that held it: its broker now finds central empty while it holds a
confirmed identity, which is a conflict (fail closed, never a silent
re-registration). To bring the same cell back, delete its local
`CellIdentity` and restart its broker:

```
kubectl patch computecell <cell> --subresource=status --type=merge \
  -p '{"status":{"registration":null}}'                        # central
kubectl --kubeconfig <cell admin> delete cellidentity local    # the cell
kubectl -n ectobase-system rollout restart deployment/ectobase-broker   # the cell's cluster
```

The broker then registers again under a new identity.

## The broker and its credentials

Each cell runs one broker, `<release>-broker`, in the Kubernetes the cell
runs in. In central it is the cell, with a client certificate of the user
`ectobase:cell:<cell>:<UID>:<number>` in the group `ectobase:cells`: the UID is that
of the ComputeCell, the number its `spec.credentialGeneration` (0 at first).
Brokers no longer run in central: `brokerAccess` and `brokers` fail the render, and so
do the values of the earlier credentials, `credentialAgent` and `cell.central`.

**A cell joins central** in one command, once its ComputeCell exists:

```
KUBECONFIG=<central> hack/cell-join.sh <cell> |
  kubectl --context <the cell's Kubernetes> apply -f -
```

The script makes a bootstrap token in central, valid for one hour, and prints the Secret
`ectobase-cell-central`: central's address and CA, the name for the certificate, and the
token. `--server` gives the address if the cell reaches central by another one than the
operator, `--namespace` the namespace of the cell's chart. The chart may be installed
before or after: the broker waits for the Secret, alive and not ready.

The broker makes a key and asks central for the certificate with a
CertificateSigningRequest. Central's controller manager approves it if

- the token was made for this cell, or the request comes with the cell's own certificate;
- the ComputeCell has this UID and number and is not revoked;
- the certificate has this name, the group `ectobase:cells` and nothing else: no other
  name, and no usage but `digital signature` and `client auth`.

It denies everything else that a cell asks for, with the reason on the request, and leaves
the requests of others alone. kube-controller-manager signs. The broker writes certificate
and key into the same Secret, and renews the certificate by itself with 10 to 30 percent of
its life left: after 8 to 11 months of a year. It does not need the bootstrap token any more. A
new broker pod starts with the certificate in the Secret.

With `--approve-by-hand` the token alone gets no certificate: an administrator of central
looks at the request (`kubectl get csr`) and approves it (`kubectl certificate approve`).
The renewals are approved without them.

A cell can read the requests of other cells: they contain names, UIDs and public keys, no
secret. The kubelets of a Kubernetes cluster can do the same.

**A cell joins again** when its certificate has expired, when its key may be stolen, or
when the Kubernetes that it runs in was set up anew:

```
kubectl patch computecell <cell> --type=merge -p '{"spec":{"credentialGeneration":1}}'   # one more than it has
KUBECONFIG=<central> hack/cell-join.sh <cell> | kubectl --context <the cell's Kubernetes> apply -f -
```

With the higher number the certificate that the cell has loses its rights: in Ectobase's API
at once, on the heartbeat Lease within seconds. The number can never be lowered. If nothing
was stolen, leave out the first command: then the cell goes on with its certificate until it
has the new one. The registration stays in both cases, and the cell's Machines run on. The
cell has to be back within `--cell-grace`, or it becomes Lost. A second cell
with the same Secret is refused: its `CellIdentity` is another one ([Registration](#cells)).

If central moved or has a new CA, run the script again too: the broker starts again with the
new address or CA. If central's CA *for clients* was replaced, delete the Secret in the cell
first, because central does not know the old certificate any more.

The broker's flags (`broker.flags`; the chart sets the first two):

| Flag | Default | |
|---|---|---|
| `--cell` | `cell.name` | the cell's ComputeCell; central's cache selects `runtime.ectobase.dev/cell=<cell>` |
| `--cell-kubeconfig` | `/etc/ectobase/cell-kubeconfig/kubeconfig` | the cell-apiserver, with `cell.brokerSecret` |
| `--heartbeat-duration` | `40s` | the heartbeat Lease's duration, at most 2m (the longest central trusts); renewed every quarter of it |
| `--health-interval`, `--health-jitter` | `30s`, `10s` | how often the health report is written when nothing changed; their sum must stay below central's health deadline (100s) |
| `--cell-api-qps`, `--cell-api-burst`, `--central-api-qps`, `--central-api-burst` | `50`, `100`, `50`, `100` | the client-side rate limits of the broker's clients of its cell and of central |

`--pool`, `--pools`, `--pool-lease-duration`, `--pool-lease-namespace`,
`--central-kubeconfig`, `--central-credential-status` and `--host-grace` were removed
and are refused by name (the last one is in the cell's `CellConfiguration`; the chart also
refuses `broker.flags.host-grace`).

The broker does not take a Secret that names no CA, or another cell than `--cell`.

**Central's endpoint is pinned.** At its first registration the broker
records central in its `CellIdentity`'s `spec.central`: the normalized
server URL and the trust anchors of the configured CA bundle (the SHA-256
of each CA's SubjectPublicKeyInfo). `spec.central` is immutable. The
pinned set the broker checks is `status.trustAnchors`, which it rolls
forward to the configured bundle's anchors only after a pass that
verified the cell is still Registered. A different server, or a bundle
that shares no anchor with the pinned set, is an identity conflict.

- **Rotating central's CA** works by overlap: put the old and the new CA
  into `ca.crt` of the Secret `ectobase-cell-central`, wait until every cell's `CellIdentity`
  shows both anchors in `status.trustAnchors`, then replace the bundle
  with the new CA alone.
- **Moving a cell to another central**, or re-pinning after a disjoint
  bundle: delete its `CellIdentity` and reset the registration (above).
- **Hard cutover:** a `CellIdentity` written before trust anchors existed
  (`spec.central.caSHA256`) is not read any more. Delete it, reset its
  cell's registration and restart the broker.

**A lost registration stops the broker.** When a broker that has
confirmed its identity finds an identity conflict, or a registration it
holds no identity for, it exits with code 1. Its delivery, reflection and
capacity reports stop with it. Kubernetes restarts it, and the restarted
broker finds the conflict at its first pass and stays detached from
central, logging the state once per change and retrying every 30s until
an operator resolves it. A denial (401 or 403) from central is tolerated
for 60s from the first one, as a revocation in progress or a moment of an
apiserver replica lagging. If it lasts longer, the broker turns
Unregistered and reports the error.

**Refused deliveries.** The cell refuses a delivery that changes a bound
copy's allocation fields (its class resources, epoch, Machine, an existing
interface's grant, its binding). The broker backs that copy off, keeps
reflecting its status and deleting it with its original, counts the
refusal in `ectobase_broker_delivery_refused_total`, and reports
`DeliveryHealthy=False/FrozenFieldChange` on the `CellIdentity` and to
central, naming up to 10 copies. A refusal is forgotten once the copy is
delivered, or its original and the copy are both gone. A broker that
starts leading reports `DeliveryHealthy=Unknown/Recomputing` until it has
looked at every copy, since it does not inherit its predecessor's
refusals. **Upgrade central before its cells**: a cell that already
freezes these fields refuses what an older central still changes.

**Observing the certificate.** The broker reports it as the cell's
`CredentialRenewal` condition, whose message says until when the cell can reach central:
`True/Renewing`; `False/RenewalFailing` when the last attempts at a new one failed;
`False/CredentialExpiring` with under a tenth of its life left; `False/CredentialExpired`.
It also exports `ectobase_broker_central_certificate_expiry_timestamp_seconds`
and `ectobase_broker_central_credential_renewal{reason}`. Alert on these.
An expired certificate stops the broker's writes: the heartbeat is no longer
renewed, `Connected` turns False, and after `--cell-grace` the cell is
declared Lost; its Machines wait for the operator ([A cell's
loss](lost-cell.md#a-cells-loss)). The last `RenewalFailing` or
`CredentialExpiring` stays visible in the meantime. The cell has to join again.

**Central's ectobase API down.** The broker keeps going when central's
ectobase API is down (its `ectobase-apiserver`, behind the APIServices).
The heartbeat Lease is a Lease of central's kube-apiserver, and a broker
whose identity is already confirmed keeps renewing it, also after a
restart, while it runs its host scheduler and hostwatch. It delivers,
reflects and reports once central serves `runtime.ectobase.dev` and
`compute.ectobase.dev` again. A denial (401 or 403) is retried like an
outage for 60s only (above). The cell goes on starting and recovering its
Machines meanwhile.
