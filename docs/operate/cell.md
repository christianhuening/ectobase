---
title: "Install a cell"
description: "From an empty Kubernetes to a cell that has joined central, and what the cell consists of"
---

# Install a cell

A cell is a group of hosts with an API server and controllers of its own, so that it can go on without
central. This page takes you from an empty Kubernetes to a cell that has joined [central](central.md), and
then says what the parts are, for when you change something. At the end the cell takes no work yet: its
hosts and providers come on the next pages.

## Installing a cell

`central` and `cell-a` are the kubectl contexts of central's Kubernetes and of the one that the cell runs
in ([the names](install.md#what-you-need)).

1. **Choose the hosts and mark their nodes.** The cell's control plane should run on a node that is no
   host, so that it does not go down with one. A label and a taint keep it away from the hosts:

    ```sh
    kubectl --context cell-a label node worker-1 ectobase.dev/host=true
    kubectl --context cell-a taint node worker-1 ectobase.dev/host=true:NoSchedule
    ```

    What has to run on every node, such as the network plugin of this Kubernetes, has to tolerate the
    taint. [Prepare the nodes](hosts.md#prepare-the-nodes) says what a host needs.

2. **Create the ComputeCell** in central:

    ```sh
    kubectl --context central apply -f - <<EOF
    apiVersion: compute.ectobase.dev/v1alpha1
    kind: ComputeCell
    metadata:
      name: cell-a
    spec:
      hostRanges: [10.0.0.0/24]   # the storage addresses of the hosts, also of later ones
    EOF
    ```

    !!! warning "The ranges are fixed from now on"
        They have to contain the storage addresses of every host that the cell will ever have, and overlap
        no other cell's. Read [Which addresses belong to a cell](central.md#which-addresses-belong-to-a-cell)
        first.

3. **Install cert-manager** in the cell's Kubernetes, as
   [its documentation](https://cert-manager.io/docs/installation/) says. With a PKI of your own, fill the
   Secrets of [the table](#certificates) instead, and leave out `certManager` below.

4. **Let the cell join central.** `central.kubeconfig` is an administrator's kubeconfig of central. If the
   cell reaches central by another address than you do, add `--server <URL>`.

    ```sh
    kubectl --context cell-a create namespace ectobase-system
    KUBECONFIG=central.kubeconfig hack/cell-join.sh cell-a | kubectl --context cell-a apply -f -
    ```

    The token in it is valid for one hour. If the cell agent does not start in that time, run the second
    command again. [Join](central.md#join) has the options.

5. **Write the values**, `cell-a.yaml`:

    ```yaml
    apiserver:
      mode: cell
    controllerManager:
      enabled: false
    certManager:
      enabled: true
    cell:
      name: cell-a                      # the ComputeCell in central
      server: https://<node IP>:30443   # where every client reaches the cell's API server
      hosts:
        - name: host-1                  # the host's name in ectobase: a DNS label, at most 44 characters
          node: worker-1                # the Kubernetes node
          storageAddresses: [10.0.0.11] # its addresses in the storage network, at most 16
    computelet:
      enabled: true
      nodeSelector: {ectobase.dev/host: "true"}
      tolerations:
        - {key: ectobase.dev/host, operator: Exists, effect: NoSchedule}
      flags:
        cpu: "32"                       # what each host offers to VMs
        memory: 128Gi
        machine-runtime-endpoint: unix:///run/ectobase/eri/machine.sock
    ```

    - `cell.server` has to be reachable from the hosts, and from central, where the providers run. Use the
      address of a node, or of a load balancer in front of the NodePort.
    - `storageAddresses` are all addresses from which the host reaches the storage and the network fabric.
      A lost host is cut off at them.
    - `machine-runtime-endpoint` is the socket of the Cloud Hypervisor provider. **The chart's default is
      another path**, so set it.

6. **Install the chart.** With images that you built, add `--set image.tag=$TAG`
   ([Where the images and charts come from](install.md#where-the-images-and-charts-come-from)). The pods
   wait until cert-manager has filled their Secrets.

    ```sh
    helm --kube-context cell-a install ectobase deploy/helm/ectobase -n ectobase-system -f cell-a.yaml
    kubectl --context cell-a -n ectobase-system wait certificate --all --for=condition=Ready --timeout=2m
    kubectl --context cell-a -n ectobase-system rollout status deployment/ectobase-apiserver
    ```

7. **[Become a cell admin](#become-a-cell-admin)**, and give the cell its configuration. The chart cannot do
   that, as it has no rights in the cell's API server.

    ```sh
    kubectl --kubeconfig cell-a-admin.kubeconfig apply -f - <<EOF
    apiVersion: runtime.ectobase.dev/v1alpha1
    kind: CellConfiguration
    metadata:
      name: local
    spec:
      hostGracePeriod: 2m
      maxClockSkew: 2s
    EOF
    ```

8. **See that the cell has joined**:

    ```sh
    for c in Registered Connected Trusted; do
      kubectl --context central wait computecell/cell-a --for=condition=$c --timeout=5m
    done
    kubectl --kubeconfig cell-a-admin.kubeconfig get hosts
    ```

    The hosts are listed once their computelets run. Until they have their machine runtime, they are not
    Ready, and the ComputeCell says `SchedulingReady=False` with the reason `NoEligibleHosts`.

    | What you see | What to do |
    |---|---|
    | `Registered` does not turn `True` | read the cell agent's log: `kubectl --context cell-a -n ectobase-system logs deployment/ectobase-cell-agent`. It has not joined, or cannot reach central |
    | `Trusted` is `False` | its message says which cell it waits for ([Trusted](certificates.md#trusted)) |
    | `SchedulingReady` is `False` with `CellConfigurationMissing` | do step 7 |

Go on with [the hosts](hosts.md). If you use a PKI of your own, read [Certificates](certificates.md) first.

**To add a host later**, mark its node, add an entry to `cell.hosts` and upgrade the release. cert-manager
issues its certificates. Then add it to the values of the providers' charts.

## Become a cell admin

The cell's API server has users of its own: whoever has a certificate of the cell's CA. An administrator is
in the group `ectobase:cell-admins`. With cert-manager you get such a certificate for a day, and put it into
a kubeconfig. The other pages call it `cell-a-admin.kubeconfig`.

1. **Request the certificate**:

    ```sh
    kubectl --context cell-a apply -f - <<EOF
    apiVersion: cert-manager.io/v1
    kind: Certificate
    metadata:
      name: ectobase-cell-admin
      namespace: ectobase-system
    spec:
      secretName: ectobase-cell-admin
      commonName: alice                 # your name
      subject:
        organizations: ["ectobase:cell-admins"]
      usages: [digital signature, client auth]
      duration: 24h
      privateKey: {algorithm: ECDSA, size: 256, rotationPolicy: Always}
      issuerRef: {kind: Issuer, name: ectobase-cell-ca-a}
    EOF
    kubectl --context cell-a -n ectobase-system wait certificate/ectobase-cell-admin --for=condition=Ready
    ```

    The last `a` in `ectobase-cell-ca-a` is the name of the CA (`cell.ca.names`), not of the cell.

2. **Write the kubeconfig**:

    ```sh
    for f in ca.crt tls.crt tls.key; do
      (umask 077; kubectl --context cell-a -n ectobase-system get secret ectobase-cell-admin \
        -o go-template="{{index .data \"$f\" | base64decode}}" > admin-$f)
    done
    export KUBECONFIG=cell-a-admin.kubeconfig
    kubectl config set-cluster cell-a --embed-certs \
      --server=https://<node IP>:30443 --certificate-authority=admin-ca.crt
    kubectl config set-credentials admin --embed-certs \
      --client-certificate=admin-tls.crt --client-key=admin-tls.key
    kubectl config set-context cell-a-admin --cluster=cell-a --user=admin
    kubectl config use-context cell-a-admin
    unset KUBECONFIG
    rm admin-ca.crt admin-tls.crt admin-tls.key
    ```

3. **Try it**. This prints the API's resources, `hosts` among them:

    ```sh
    kubectl --kubeconfig cell-a-admin.kubeconfig api-resources
    ```

When you are done, delete the `Certificate`, its Secret and the kubeconfig. The certificate itself is valid
until it runs out, and nothing takes it back, so keep it short.

## What a cell consists of { #a-cell }

| Part | What it is |
|---|---|
| the cell-apiserver, with its etcd | the cell's own API: instances, grants, hosts, the cell's Fences, and Leases. It is not part of the kube-apiserver of the Kubernetes that it runs in |
| the cell agent | [the connection to central](central.md#the-cell-agent-and-its-credentials) |
| the cell scheduler | chooses the host of each instance |
| the cell controller manager | finds lost hosts, recovers Machines, and drains hosts |
| a computelet for each host | [the agent on the host](hosts.md#the-computelet) |

[A cell and its processes](../how-it-works/cell.md) says what each of them decides, and has the settings of
the scheduler and the controller manager.

The Kubernetes underneath only runs the pods. Of all of them only the cell agent has rights there: it reads and
updates the Secret `ectobase-cell-central`, with the cell's certificate for central, and the ConfigMap
`ectobase-central-trust`, its copy of [the CAs that central hands out](certificates.md#the-providers-ca).

### How clients reach the cell's API

The Service is a NodePort (30443 by default), because the computelets run on the host network. Clients
reach it at `cell.server`. The probes `/readyz` and `/livez` need no identity. Every other request needs a
client certificate of the cell's CA, or a provider's.

`cell.server` has to name the API itself, as a provider follows no redirect. A provider also serves the
cell only if the `CellIdentity` behind that address belongs to the ComputeCell. Otherwise it writes nothing
there, logs whose API it found, sets `ectobase_provider_cell_misconfigured{cell}` to 1, and tries again.
Its other cells are not affected.

### Certificates

Each cell has a CA of its own. A certificate of another cell's CA is worth nothing here, even for a host of
the same name. Each Secret has `tls.crt`, `tls.key`, and the cell's CA as `ca.crt`:

| Secret | Whose certificate | CN | O |
|---|---|---|---|
| `ectobase-cell-tls` (`cell.tlsSecret`) | the cell-apiserver's, with the host of `cell.server` as a SAN: server and client authentication | `ectobase-cell-apiserver`, for the [consoles](hosts.md#consoles) | – |
| `ectobase-cell-agent` (`cell.agentSecret`) | the cell agent's | `ectobase:cell-agent` | exactly `ectobase:cell-agent` |
| `ectobase-cell-scheduler` (`cell.schedulerSecret`) | the cell scheduler's | `ectobase:cell-scheduler` | exactly `ectobase:cell-scheduler` |
| `ectobase-cell-controller-manager` (`cell.controllerManagerSecret`) | the cell controller manager's | `ectobase:cell-controller-manager` | exactly `ectobase:cell-controller-manager` |
| `ectobase-hypervisor-<host>` | the host's computelet, with an IP SAN for each storage address: client and server authentication | `system:hypervisor:<host>` | exactly `ectobase:hypervisors` |
| `ectobase-volumeplugin-<host>` | the host's volume plugin, for [release statements](certificates.md#release-statements). Its extended key usage is code signing, **not** client authentication | `system:volumeplugin:<host>` | exactly `ectobase:volume-plugins` |
| `ectobase-migration-<host>` | the host's machine runtime, for live migration: server and client authentication, with an IP SAN for each address at which other hosts reach it (`migrationAddresses`, else the storage addresses). The cell-apiserver refuses it | `system:migration:<host>` | exactly `ectobase:migration` |
| kept by you | an administrator of the cell | any | `ectobase:cell-admins` |
| kept by you | monitoring or support, which only reads: `/metrics`, and every object but VolumeAttachments, as those have the volumes' credentials | any | `ectobase:cell-viewers` |

A provider has a certificate too, `system:provider:<enforcer>` in exactly `ectobase:cell-providers`. It is
of the [providers' CA](certificates.md#the-providers-ca) in central. From that
CA the cell takes nobody else but [central, for consoles](certificates.md#centrals-certificate-for-consoles),
and it takes neither of the two from its own.

A certificate is refused if it has two of the controllers' groups, a controller's group together with
`ectobase:hypervisors` or `ectobase:cell-admins`, or a controller's group and another CN.

**With cert-manager** the chart makes the CA, an `Issuer` for it, and a `Certificate` for every Secret of
the table except those that you keep.

- The CA lives ten years. It is renewed after two thirds of them, with the key that it has.
- Everything else lives 90 days, and gets a new key every 60. Watch for a `Certificate` that is not Ready:
  when a renewal first fails, 30 days are left.
- A name in a certificate has at most 64 characters, so a host's has at most 44. The chart refuses a longer
  one.
- `helm uninstall` leaves the Secrets, and a new installation takes the same CA.

**With a PKI of your own** leave `certManager.enabled` off, which is the default. Fill the same Secrets by
the same rules, and replace them in time.

**Nothing restarts for a new certificate.** The kubelet shows it to the processes within 1 to 1.5 minutes.
Clients use it for their next connection, and close the open ones within five minutes. A CA that is renewed
with its old key can replace the old one at once. One with a new key needs
[a few steps](certificates.md#a-new-key-for-the-cells-ca).

### Hosts in the values

Each entry of `cell.hosts` becomes one Deployment, `<release>-computelet-<host>`, pinned to its node, with
one pod that mounts only the certificate of its own host. The cell takes from a host only the storage
addresses that its certificate names, so a host cannot report those of another.

Two computelets never work on one host at the same time: a new pod waits for the lock
`/run/ectobase/computelet.lock` (`--host-lock-file`) until the old one has ended.

`cell.hostLabelKeys` are the labels that a host may set on its Host with `computelet.flags.host-labels`,
besides those for live migration. `cell.hostLeaseDuration` (20 to 60 seconds) has to contain
`computelet.flags.lease-duration`. [Chart values](../reference/chart.md#cell) has every value of a cell.

### The cell's configuration

The `CellConfiguration` named `local` in the cell's API says when a host counts as lost. Only a cell admin
writes it.

| Field | Meaning |
|---|---|
| `hostGracePeriod` | a host is lost once its Lease has stayed expired for this long. More than `maxClockSkew` |
| `maxClockSkew` | how far the clocks in the cell may differ. More than 0 and at most 1 minute |

**Without it the cell takes no work.** The cell agent, the scheduler and the controller manager are not ready
(check `cell-configuration`), the scheduler binds nothing, no host is declared lost, and the cell reports no
room to central: `SchedulingReady=False` and `ExecutionHealthy=Unknown`, both with the reason
`CellConfigurationMissing`. The cell stays connected, and what runs goes on. A change needs no restart.

## When a host is lost, and when it is back

A host is **lost** when it has not renewed its Lease for the Lease's duration and then `hostGracePeriod`.
The cell counts by its own clock, from when it saw the last renewal, so a host whose clock is wrong is not
lost too early or too late. The mark `runtime.ectobase.dev/lost` on the Lease records the loss. From then on
the host cannot renew the Lease until it has returned.

A host that **comes back** is put into service by itself:

1. The computelet finds its renewal refused, and says on its Host that it has returned
   (`status.returnedFrom`).
2. The cell sets `Lost=False/HostReturned`, takes the mark off the Lease, and withdraws the recoveries that
   it asked for because of this loss.
3. The host keeps its VMs, except those that were recovered elsewhere meanwhile. It ends these one by one,
   and lets go of their volumes and interfaces.
4. Until that is done it takes no new instance, and a VM that it kept gets no further interface. A waiting
   instance says in its message what the host still lets go of.

!!! warning "Do not take the mark off the Lease, and do not clear `Lost` by hand"
    The cell clears `Lost` only while the mark is there. Without it `Lost` stays, until you clear that too.

A drain, and a `Lost` with another reason than `LeaseExpired`, stay until whoever set them takes them back.
If a host stays `Lost` with `Ready=False/GenerationEnded`, see
[A host whose generation has ended](repair-host.md#a-host-whose-generation-has-ended).

A host takes new instances only while it is `Ready`, renews its Lease, and is neither lost nor drained.
After a start of the cell agent, each host counts again from its computelet's next renewal.
