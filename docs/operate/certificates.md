---
title: "Certificates"
description: "Every CA and certificate, who issues it, and how to rotate or take it back"
---

# Certificates

## The apiserver's serving certificate

Central's APIServices need the CA of the apiserver's certificate (a
cell's is issued by its own CA, see [A cell](cell.md#a-cell)). One of:
- by default the chart generates a CA and a certificate once, keeps them in
  the Secret `<release>-apiserver-tls`, and reuses them on upgrades;
- `apiserver.tls.existingSecret` (a `kubernetes.io/tls` Secret) with
  `apiserver.tls.caBundle` (base64 PEM of its CA);
- `certManager.enabled: true`: a self-signed cert-manager Issuer issues it
  and cert-manager's CA injector fills in the APIServices. It excludes
  `apiserver.tls.existingSecret` (the render fails with both).

The apiserver always gets the certificate as files: it cannot write its
own as non-root.

## Rotating the generated certificates

The generated certificates are valid for ten years and kept by every
upgrade. To replace them, delete their Secrets and upgrade; the upgrade
generates new ones (and the APIServices' new CA), then restart the pods so
that they load them:

```
kubectl -n ectobase-system delete secret ectobase-apiserver-tls   # the serving certificate
kubectl -n ectobase-system delete secret ectobase-etcd-tls ectobase-etcd-client-tls   # etcd's (both together)
helm upgrade ectobase deploy/helm/ectobase -n ectobase-system --reuse-values
kubectl -n ectobase-system rollout restart statefulset/ectobase-etcd deployment/ectobase-apiserver
```

etcd's two Secrets share their CA: delete both or neither (with only one
deleted the upgrade keeps neither, since it cannot sign a new certificate
with the kept CA, and generates both).

## A certificate that the chart does not make

For a cell admin use the `Certificate` of step 5 above. For monitoring or support, who
only read, use the same one with the group `ectobase:cell-viewers`, a name and a
`secretName` of your choice, and no `duration`: cert-manager then renews it. A
provider's comes [from central](#the-providers-ca).

Whoever may create a `Certificate` in this namespace can make itself a cell admin.
Give that right to the cell's operators only.

## A new key for the cell's CA

A routine renewal keeps the key and needs nothing. To change the key, give the cell
a second CA. Each step is a change of the values and an upgrade:

| | `cell.ca` | What happens |
|---|---|---|
| 1 | `names: [a, b]`, `signer: a` | cert-manager makes the second CA. Wait until `Certificate` `ectobase-cell-ca-b` is Ready, then **upgrade again** with the same values: the chart now writes both CAs into the ConfigMap `ectobase-cell-ca`, and every process of the cell restarts and trusts both |
| 2 | `names: [a, b]`, `signer: b` | once all of step 1 runs, and every other cell and provider has both: cert-manager issues every certificate anew, from b |
| 3 | `names: [b]`, `signer: b` | the next day, when every `Certificate` is Ready: a goes, and every process restarts once more. Delete the Secret `ectobase-cell-ca-a` |

The broker tells central of both CAs, and the cell stays `Trusted` through all steps. The
render fails for step 2 before the ConfigMap has both CAs, and until every connected
cell has b: then `everywhere` in the ConfigMap `ectobase-central-trust` has reached the
number that b has in its `cas.json`, mostly within a minute. It fails for step 3 while a
Secret of the chart still has a certificate of a. The providers take both CAs from the
ComputeCell. The chart cannot see certificates that you requested yourself: they need
`ectobase-cell-ca-b` as their issuer before step 3. The chart reads the cluster for all
this, so these upgrades need `helm upgrade`; the output of `helm template` never has the
ConfigMap.

If a CA's key was stolen, go to `names: [b]`, `signer: b` at once. The cell's
processes do not reach the cell-apiserver until all have restarted with a certificate
of b. The VMs run on.

## The providers' CA

A provider that [serves cells directly](providers.md#a-provider-that-serves-cells-directly) has
one certificate for all of them, from a CA in central. Every cell gets that CA by
itself: the controller manager puts it, with the CAs of all cells, into the ConfigMap
`ectobase-trust` in `ectobase-cells`, and the broker of each cell copies that into the
ConfigMap `ectobase-central-trust` beside the cell-apiserver, within ten seconds. The
kubelet then takes 1 to 1.5 minutes to show it to the cell-apiserver, the first time
too; nothing restarts. So a new cell refuses every provider for up to two minutes after
it has joined, and so does every cell with a provider of a CA that is new. A cell that
does not reach central goes on with the copy it has.

**With cert-manager** (`certManager.enabled` of central's release) the chart makes the
CA in `ectobase-providers`, and the `Issuer` `ectobase-provider-ca`. A provider's
certificate is then:

```yaml
apiVersion: cert-manager.io/v1
kind: Certificate
metadata: {name: ceph-a-cells, namespace: ectobase-providers}
spec:
  secretName: ceph-a-cells
  commonName: system:provider:volumepool/ceph-a   # or system:provider:<plugin>
  subject: {organizations: ["ectobase:cell-providers"]}
  usages: [digital signature, client auth]
  privateKey: {algorithm: ECDSA, size: 256, rotationPolicy: Always}
  revisionHistoryLimit: 2   # keeps the one before, to take it back
  issuerRef: {kind: Issuer, name: ectobase-provider-ca}
```

A name has at most 64 characters, so a pool's has at most 37.

**With a PKI of your own** put the CA's certificate as `tls.crt` into the Secret
`ectobase-provider-ca-a` in `ectobase-providers`, or `-<name>` for each of
`providerCA.names`. The key can stay out. It is the only kind of Secret that a
component of ectobase reads through the API: the controller manager may get exactly
these.

Whoever may read the CA's Secret, or create a `Certificate` in `ectobase-providers`, can
be any provider in every cell. Give that to operators only.

## Taking back a provider's certificate

If a provider's key was stolen, or the provider is gone for good. Its certificate is
good in every cell, so each cell has to refuse it:

1. Keep the certificate from the provider's Secret (`tls.crt`). With cert-manager keep also
   each that the `CertificateRequest`s of its `Certificate` have in `status.certificate`
   and that has not expired.
2. See to it that no new one is of use to anybody else. A provider that goes on gets a new
   key: `cmctl renew <certificate> -n ectobase-providers`, or a new Secret with a PKI of
   your own. Bring it to the provider and wait ten minutes, until it uses the new one.
   For a provider that is gone, delete the `Certificate` and then its Secret, or
   cert-manager issues the next one.
3. In each cell, as a cell admin, for each certificate that you kept:
   `hack/cell-retire-credential.sh <old-cert.pem> "<reason>"`. It creates the
   `RevokedHostCredential` and waits until every ready replica of the cell-apiserver
   refuses the certificate.
4. If the key was stolen, restart the cell-apiserver: `kubectl -n ectobase-system rollout
   restart deployment ectobase-apiserver`. A watch that was open goes on otherwise,
   for as long as its holder asked for, and shows the grants of that provider, those of
   a pool with the volumes' credentials.

A cell that you cannot reach admits the certificate until you have done step 3 there.
If the CA's own key was stolen, change [the CA](#a-new-key-for-the-providers-ca).

## A new key for the providers' CA

A renewal keeps the key and needs nothing. For a new key, each step is a change of
the values of central's release and an upgrade:

| | `providerCA` | What happens |
|---|---|---|
| 1 | `names: [a, b]`, `signer: a` | cert-manager makes the second CA, and every cell gets both |
| 2 | `names: [a, b]`, `signer: b` | once every cell has b: new certificates are of b. Have all issued anew: `cmctl renew --all -n ectobase-providers` |
| 3 | `names: [b]`, `signer: b` | when every `Certificate` there is Ready: every cell drops a. Delete the Secret `ectobase-provider-ca-a` |

The render fails for step 2 until each ComputeCell's `status.trustConfirmed` has
reached the number b came with. That waits for a cell that is cut off too, because a
provider reaches that cell without central. A cell that is revoked, or Retired and
empty, does not count. It fails for step 3 while a Secret in `ectobase-providers` has a
certificate of a. With a PKI of your own look at `trustConfirmed` yourself: the number
is in `cas.json` of `ectobase-trust`.

If a's key was stolen, go to `names: [b]`, `signer: b` in two upgrades: first both
names with signer a, then only b. A cell that is cut off admits a until it is back.

## Trusted

A cell takes no new Machine before its ComputeCell is `Trusted`. The broker publishes the
address and the CAs from the kubeconfig that it uses itself (`status.endpoint`; the
address is `cell.server`), and central adds the CAs to the bundle. Once every connected
cell has confirmed that bundle (`status.trustConfirmed`), the cell is `Trusted`, mostly
within a minute after it has joined. The message says what it waits for:

| Message | What to do |
|---|---|
| `cell-b has published no CA` | the broker's log says why: `cell.server` is not `https://<host>:<port>`, or the cell's CAs cannot be read |
| `waiting for cell-b to confirm trust bundle N` in cell-b itself | the broker's log: it cannot read central's ConfigMap `ectobase-trust`, or the cell's `ectobase-central-trust` is missing |
| `waiting for cell-c to confirm trust bundle N` | the same in cell-c. A cell that central takes for disconnected is not waited for, nor one that is revoked, or Retired and empty |

A new cell makes no other cell wait, nor does one that changes its CA by the
[steps above](#a-new-key-for-the-cells-ca). A cell that comes back after it was cut off
is `Trusted` again when it has the CAs that came meanwhile. VMs that run are not
touched by any of this.

## Release statements

A storage backend that cannot end a client by itself (Ceph) moves a volume to
another host only once the host before let go of it: its volume plugin says so
in a statement, signed with [its certificate](cell.md#a-cell). Mount that certificate and
its key into the plugin alone, never into the computelet, which only
carries the statement. Whoever has the key can say of any volume on that
host that it is flushed and gone.

The backend takes a statement only from the cell that its own record binds the
volume to, by the CA that this cell publishes on its ComputeCell. A provider
[finds it there](providers.md#a-provider-that-serves-cells-directly), also for a cell that it
does not serve directly, and a new one counts at once. While a cell changes its
CA's key it publishes both, until every plugin has its new certificate. Of a cell
without a CA of its own, or a revoked one, no statement counts: no volume on its hosts
is released, and each move waits for a Fence.

A plugin that signs statements keeps on its host what it staged since the host
started. In a new boot it begins empty, so a new host needs no step for it, and a
volume from before a restart is never called clean. If its state is lost while the
host runs, it serves nothing until the host restarts
([operations.md](volumes.md#a-plugin-that-lost-its-state)).

A live migration does not wait without end: its guest is paused. If the source's
host has not let go of a volume within `--handover-deadline` of
`ectobase-volumeprovider` (5s), or says that acknowledged writes may be missing,
the provider fences the source's epochs and then connects the target. The guest's memory
is dropped then, and the VM starts from its volumes at the target. The
deadline only sets how long the guest may stay paused; the target is never
connected before the source is released or fenced. A provider that restarts in
that time starts the deadline again, so the pause can then exceed it. An offline move,
which has no paused guest, waits for a source that says nothing ([A Machine that waits for
its last host to let go](machines.md#a-machine-that-waits-for-its-last-host-to-let-go)).
If the source says that acknowledged writes may be missing, its epoch is fenced as well,
and the VM starts from its volumes ([A host that is not sure of the last
writes](machines.md#a-host-that-is-not-sure-of-the-last-writes)).
