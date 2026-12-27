---
title: "Install a cell"
description: "A cell's API server, controllers and certificates, step by step"
---

# Install a cell

## A cell

A cell is central's unit of compute placement with its own execution API:
the cell-apiserver (`apiserver.mode:
cell`) serves the runtime group (without central's Fences) and Leases,
standalone on its own TLS endpoint, on its own etcd. Nothing of it is
aggregated into the kube-apiserver of the Kubernetes it runs in, which
only runs the pods. The cell's broker alone has rights there: it reads and updates
the one Secret `ectobase-cell-central`, in which it keeps the cell's certificate
for central, and the one ConfigMap `ectobase-central-trust`, its copy of [the CAs that
central hands out](certificates.md#the-providers-ca). No other ServiceAccount's token is mounted.

```yaml
apiserver:
  mode: cell
controllerManager:
  enabled: false
certManager:
  enabled: true                     # cert-manager issues the cell's certificates
cell:
  name: cell-a                      # its ComputeCell in central
  server: https://<node IP>:30443   # what every cell client dials
  hostLabelKeys: [zone]             # labels a host may set besides the migration labels
  hostLeaseDuration: {min: 20s, max: 60s}   # must contain computelet.flags.lease-duration
  service: {type: NodePort, nodePort: 30443}
  tlsSecret: ectobase-cell-tls      # tls.crt, tls.key: serving; ca.crt: the cell CA
  brokerSecret: ectobase-cell-broker
  schedulerSecret: ectobase-cell-scheduler
  controllerManagerSecret: ectobase-cell-controller-manager
  hosts:
    - name: host-1                  # the Host's name: a DNS-1123 label
      node: worker-1                # the node its computelet runs on
      storageAddresses: [10.0.0.11] # the host's storage-network addresses
computelet:
  enabled: true
  flags: {cpu: "32", memory: 128Gi, ...}
```

The cell-apiserver is reached through its Service, a NodePort (30443 by
default) so that clients outside the pod network (the computelets run on
the host network) reach it at `cell.server`. Its readiness (`/readyz`) and
liveness (`/livez`) probes are anonymous; every other request needs a
client certificate of the cell's CA.

[Installing a cell](#installing-a-cell) has every step from an empty cluster.

**Certificates.** Every cell has a CA of its own; a certificate of another cell's
CA never authenticates, even for a host of the same name. The processes read
Secrets, whoever fills them. Each holds `tls.crt`, `tls.key` and the cell CA as
`ca.crt`:

| Secret | Certificate | CN | O |
|---|---|---|---|
| `cell.tlsSecret` (`ectobase-cell-tls`) | serving: a SAN for `cell.server`'s host | any | — |
| `cell.brokerSecret` (`ectobase-cell-broker`) | the broker | `ectobase:cell-broker` | exactly `ectobase:cell-broker` |
| `cell.schedulerSecret` (`ectobase-cell-scheduler`) | the cell scheduler | `ectobase:cell-scheduler` | exactly `ectobase:cell-scheduler` |
| `cell.controllerManagerSecret` (`ectobase-cell-controller-manager`) | the cell controller manager | `ectobase:cell-controller-manager` | exactly `ectobase:cell-controller-manager` |
| `ectobase-hypervisor-<host>`, per `cell.hosts` entry | the host's computelet; one IP SAN per storage address | `system:hypervisor:<host>` | exactly `ectobase:hypervisors` |
| the volume plugin's on the host, per host whose storage provider needs [release statements](certificates.md#release-statements) | the host's volume plugin; extended key usage code signing, **not** client authentication | `system:volumeplugin:<host>` | exactly `ectobase:volume-plugins` |
| `ectobase-migration-<host>`, per host that migrates live | the host's machine runtime, for live migration; both server and client authentication, one IP SAN per address at which other hosts reach it (`migrationAddresses`, else the storage addresses). The cell-apiserver refuses it | `system:migration:<host>` | exactly `ectobase:migration` |
| the provider's, in central ([below](providers.md#a-provider-that-serves-cells-directly)) | a provider that serves the cell's own executions: `<enforcer>` is its name on a Fence, `volumepool/<pool>` or the network plugin's | `system:provider:<enforcer>` | exactly `ectobase:cell-providers` |
| (kept by the operator) | a cell admin | any | `ectobase:cell-admins` |
| (yours) | monitoring or support, which only reads: `/metrics`, and every object but VolumeAttachments, as those hold the volumes' credentials | any | `ectobase:cell-viewers` |

All are of the cell's CA but one: a provider's is of the [providers' CA](certificates.md#the-providers-ca).
The cell takes nobody else from that CA, and no provider from its own.

**With cert-manager** (`certManager.enabled`; it has to be installed in the
cell's Kubernetes before the chart) the chart makes the CA, an `Issuer` for it in
the release's namespace, and a `Certificate` for every Secret of the table down
to those for live migration. An admin's or a viewer's you
[request yourself](certificates.md#a-certificate-that-the-chart-does-not-make). The CA lives ten
years and is renewed after two thirds of them, with the key it has. All others live
90 days, and get a new key every 60. Watch for a `Certificate` that is not Ready:
when a renewal first fails, 30 days are left. A name in a certificate has at most
64 characters, so a host's has at most 44; the render fails for a longer one.
`helm uninstall` leaves the Secrets, and a new installation takes the same CA.

**With a PKI of your own** leave `certManager.enabled` off (the default). The chart
then makes no certificate and changes no Secret: fill the same ones, by the same
rules, and replace them in time. Nothing else is different. For the volume
plugin the Ceph chart mounts `ectobase-volumeplugin-<host>` (`tls.crt`,
`tls.key`), and for live migration the cloud-hypervisor chart mounts
`ectobase-migration-<host>`. Both charts go into the namespace of the cell's release.

A host's certificate names its storage addresses as IP SANs, and the cell
admits on its Host only addresses its certificate names (spec §4.2: a lost
host is fenced at them, so a host must not report another's). The chart
runs each computelet with exactly its entry's `storageAddresses` as
`--storage-address`, at most 16; a certificate of your own PKI has to name the
same. `hack/cellpki` issues a cell's certificates for tests, by the rules in
`internal/cellpki` (`go run ./hack/cellpki --out DIR --server URL --san IP --host
NAME=IP,...`; each `--host` also gets its volume plugin's, and the one for live
migration).

A provider serves a cell only if the CellIdentity behind the address that the cell
publishes has the UID of its ComputeCell. For any other it logs whose API it is, sets
`ectobase_provider_cell_misconfigured{cell}` to 1, writes nothing there and tries
again; its other cells are not affected. It never follows a redirect of a cell's
API, so `cell.server` must name the API itself.

A controller identity's CN is its one group (cell-controllers spec §5.2):
authentication refuses a certificate with two controller groups, a
controller group together with `ectobase:hypervisors` or
`ectobase:cell-admins`, a CN that is not its group, and the retired group
`ectobase:cell-controllers`.

Nothing restarts for a new certificate: replace the Secret. The kubelet updates
the mounted files within 1 to 1.5 minutes. The
cell-apiserver takes up its serving certificate and the cell CA bundle
(`--client-ca-file`) as soon as the kubelet has updated the mounted files, and
the providers' CA (`--provider-client-ca-file`) too.
Open connections go on; every request on them is verified against the
present bundle. The broker, the cell scheduler and the cell controller
manager name their certificates and the CA as files in the cell kubeconfig.
client-go uses a new certificate for the next connection and closes the open
ones within five minutes; it reads the CA file every five minutes.

A CA that is renewed with its old key can replace the old one at once: what
either of the two issued verifies against both. A CA with a new key has to be
in the bundle beside the old one, on both sides, before it issues anything:
[A new key for the cell's CA](certificates.md#a-new-key-for-the-cells-ca).

**The computelets.** One Deployment per `cell.hosts` entry,
`<release>-computelet-<host>`: one replica, `strategy: Recreate`, pinned to
the entry's `node` (and `computelet.nodeSelector`), mounting only its own
host's Secret. A replacement pod started while its predecessor still
terminates (a pod deleted directly) waits for the host lock, an `flock` on
`--host-lock-file` (`/run/ectobase/computelet.lock`, on the host path the
providers' sockets share), before it reconciles anything.

**The cell's configuration** is the cluster-scoped `CellConfiguration`
`local` in the cell-apiserver (cell-controllers spec §5.5). The chart
cannot create objects in the cell-apiserver: the installer creates it, as
a cell admin, once the cell-apiserver is ready. A cell admin is its only
writer; the broker, the cell scheduler and the cell controller manager
read it. Without it each fails its readiness check `cell-configuration`
and logs that it is missing once a minute; the cell scheduler binds
nothing and the cell controller manager declares no host Lost. The broker
reports zero capacity for the cell, and its health report says `SchedulingReady=False` and
`ExecutionHealthy=Unknown`, both with reason `CellConfigurationMissing`,
with no host schedulable, so central places nothing in the cell.
Registration, the heartbeat (`Connected`), delivery and reflection go on,
and so does everything of the hostwatch that is not a loss decision: a
deleted Host's copies ask for recovery and their computelet holds are
released (a network grant's once it was cut off), copies bound to a Host already Lost ask for recovery, and
draining goes on.

```yaml
apiVersion: runtime.ectobase.dev/v1alpha1
kind: CellConfiguration
metadata: {name: local}
spec:
  hostGracePeriod: 2m      # > maxClockSkew; a host's Lease stays expired this long before it is Lost
  maxClockSkew: 2s         # > 0 and at most 1m
```

A host that was declared Lost takes no new instance while it is Lost, and takes them
again as soon as it has returned. No waiting time is needed: a backend that cut a
host's run off keeps it cut off until there is evidence, and a host that returns
works under a new generation, which nothing blocks.

The host scheduler and the capacity report watch the configuration: once it is
created, every instance waiting for a host is looked
at again and the capacity is reported anew. The hostwatch reads the grace
period at its next look at each host; for a host whose Lease already
expired that is when it would have been Lost under the grace period it
last read. The hostwatch times a Lease by its own clock from the moment
it first saw each renewal, never by the renewTime the host wrote, and
reads the Lease past its cache before it decides. It records the decision
on the Lease itself, the annotation `runtime.ectobase.dev/lost`
(`<hostUID>/<sessionUID>@<resourceVersion>`), by an update conditional on
the resourceVersion it read: a renewal and the decision are writes of the
same key, so exactly one of them wins. Once the marker is on the Lease the
cell-apiserver refuses every renewal of that incarnation until the host
has returned (below), and it admits the Host's Lost only while the Lease
carries the marker. A host whose clock runs fast or slow is therefore
declared Lost exactly when it stops renewing for the Lease duration plus
the grace period, a host whose renewal commits first is never declared
Lost, and a host that never renewed a Lease of its incarnation is never
declared Lost.

A host that comes back is put back in service by itself. Its computelet
finds its renewal refused and repeats the marker on its Host
(`status.returnedFrom`). The hostwatch then sets
Lost=False/`HostReturned`, takes the marker off the Lease and withdraws the
recovery requests it made for that loss. Do not remove the marker or clear
Lost by hand: the hostwatch clears Lost only while the marker is there, so
without it Lost stays until you clear that too. A drain and
a Lost with another reason than `LeaseExpired` stay until whoever set them
takes them back.

A returned host keeps its VMs, but for those that were recovered elsewhere
meanwhile: these it ends, one by one, and lets go of their volumes and
interfaces. Until it has, it takes no new instance, and a VM that it kept gets no
further interface. The message of the waiting instance names what the host still
lets go of. If a host stays Lost with `Ready=False/GenerationEnded`, see [what to
do](repair-host.md#a-host-whose-generation-has-ended).

A host takes new instances, and counts as capacity and as `schedulable`,
only while its Lease is live (as the reader observes it), it is not Lost,
not draining, and `Ready=True`: a stale `Ready`
never makes up for an expired Lease. A Lease counts as live only once the
reader saw it renewed: after a broker start, a host counts again at its
computelet's next renewal (`--probe-period`), never by a
renewTime written before the start, which a computelet that died while
the cell was down may have left.

**The broker** (`<release>-broker`, one per cell) reaches the cell with
`cell.brokerSecret` through the ConfigMap `<release>-cell-kubeconfig` and
central as the cell's principal ([The broker and its
credentials](central.md#the-broker-and-its-credentials)). It elects its leader on a
Lease in the cell's `ectobase-election`, creates no Namespaces (a cell has
none) and emits no Events.

## Installing a cell

From an empty Kubernetes to a cell that takes work. `C` is a kubectl context of
central, `A` one of the Kubernetes the cell runs in.

1. **Create the ComputeCell** in central. Its ranges are fixed from then on
   ([Cells](central.md#cells)).

   ```sh
   kubectl --context C apply -f - <<EOF
   apiVersion: compute.ectobase.dev/v1alpha1
   kind: ComputeCell
   metadata: {name: cell-a}
   spec: {hostRanges: [10.0.0.0/24]}
   EOF
   ```

2. **Install cert-manager** in the cell's Kubernetes, as its documentation says.
   With a PKI of your own, fill the Secrets of [the table](#a-cell) instead, and
   leave out `certManager` below.

3. **Let the cell join central** ([The broker and its
   credentials](central.md#the-broker-and-its-credentials)). `C.kubeconfig` is an
   administrator's kubeconfig of central; `--server` gives central's address if the
   cell reaches it by another one.

   ```sh
   kubectl --context A create namespace ectobase-system
   KUBECONFIG=C.kubeconfig hack/cell-join.sh cell-a | kubectl --context A apply -f -
   ```

   The join token in it is valid for one hour. If the broker does not start in that
   time, run the second command again.

4. **Install the chart**, with the values [above](#a-cell) in `cell-a.yaml`. The
   pods wait until cert-manager has filled their Secrets.

   ```sh
   helm --kube-context A install ectobase deploy/helm/ectobase -n ectobase-system -f cell-a.yaml
   kubectl --context A -n ectobase-system wait certificate --all --for=condition=Ready --timeout=2m
   kubectl --context A -n ectobase-system rollout status deployment/ectobase-apiserver
   ```

5. **Get a certificate as a cell admin** and [create the cell's
   configuration](#a-cell) with it. Without a configuration the cell takes no work.

   ```sh
   kubectl --context A apply -f - <<EOF
   apiVersion: cert-manager.io/v1
   kind: Certificate
   metadata: {name: ectobase-cell-admin, namespace: ectobase-system}
   spec:
     secretName: ectobase-cell-admin
     commonName: alice
     subject: {organizations: ["ectobase:cell-admins"]}
     usages: [digital signature, client auth]
     duration: 24h
     privateKey: {algorithm: ECDSA, size: 256, rotationPolicy: Always}
     issuerRef: {kind: Issuer, name: ectobase-cell-ca-a}
   EOF
   kubectl --context A -n ectobase-system wait certificate/ectobase-cell-admin --for=condition=Ready
   for f in ca.crt tls.crt tls.key; do
     (umask 077; kubectl --context A -n ectobase-system get secret ectobase-cell-admin -o go-template="{{index .data \"$f\" | base64decode}}" > admin-$f)
   done
   kubectl --server https://<node IP>:30443 --certificate-authority admin-ca.crt \
     --client-certificate admin-tls.crt --client-key admin-tls.key apply -f configuration.yaml
   ```

   When you are done, delete the `Certificate`, its Secret and the files. The
   certificate itself is valid until it runs out.

6. **See it take work**, once its hosts have their [plugins](hosts.md#a-hosts-plugins) and
   are Ready:

   ```sh
   kubectl --context C wait computecell/cell-a --for=condition=SchedulingReady --timeout=10m
   kubectl --context C wait computecell/cell-a --for=condition=Trusted --timeout=10m
   ```

   If it does not, its conditions say what is missing.

A **new host** is an entry in `cell.hosts` and an upgrade; its certificates come with
it. For providers that serve the cell directly go on with [Adding a cell that
providers serve directly](providers.md#adding-a-cell-that-providers-serve-directly).
