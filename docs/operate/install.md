---
title: "Install overview"
description: "The images, the chart, its profiles and the etcd behind each API server"
---

# Install overview

Core ships as container images and one Helm chart, `deploy/helm/ectobase`.
The images are built with Nix and tagged with the repository's revision
(a dirty tree's ends in `-dirty`):

```
make images        # build and docker load ghcr.io/ectobase/<binary>:<rev>
make test-images   # run each image's binary with --help
```

A dirty tree's tag stays the same however the tree changes (`<rev>-dirty`
until the next commit), so a rebuilt image does not reach running pods by
itself: with `imagePullPolicy: IfNotPresent` a node keeps the image it has.
Load the new image (`kind load docker-image`, or push it) and restart the
pods (`kubectl -n ectobase-system rollout restart deployment,statefulset`).
Commit before building images meant to last.

## Profiles

One chart serves both kinds of cluster; install it into `ectobase-system`,
the namespace of the hosts' Leases.

- **Central** (the defaults): etcd, the aggregated apiserver serving
  `compute`, `storage`, `networking` and `runtime` (`apiserver.mode:
  central`), the controller manager, and the cells' namespace and
  rights ([Cells](central.md#cells)). Central's kube-apiserver must forward the user
  UID ([Central requirements](central.md#central-requirements)).
- **A cell** (`ci/cell-values.yaml`, which also supplies etcd's certificate
  Secrets for the golden file: leave those out to have them generated): the
  cell's execution API, `apiserver.mode: cell`, `controllerManager.enabled:
  false`, `computelet.enabled: true` with `--cpu`, `--memory` and the
  machine runtime's endpoint, the hosts in `cell.hosts`, and the cell's
  broker. See [A cell](cell.md#a-cell).

`apiserver.mode: pool` (an aggregated runtime API, before cells) is gone and
fails the render: a cluster that ran it runs a cell. Recreate labs that ran
it; nothing migrates.

```
helm install ectobase deploy/helm/ectobase -n ectobase-system --create-namespace \
  --set image.tag=<rev> [-f my-values.yaml]
```

Every component's `flags` value holds its binary's flags by name, at the
binary's defaults (a test renders the chart and holds them to the binary,
and requires a value for every flag); each is rendered as one quoted arg.
`extraArgs` adds others (the zap logging flags, the generic apiserver's
flags).

Every pod runs with `seccompProfile: RuntimeDefault`; each component has a
`resources` value (requests and a memory limit; size them for your load).
The controller manager and the brokers are probed on their
`--health-probe-bind-address` port (liveness `/healthz`, readiness
`/readyz`).

## etcd

`etcd.enabled` (default) runs a single-member etcd (StatefulSet, a 4 GiB
PVC of the default StorageClass). `--quota-backend-bytes` is
`etcd.quotaBackendBytes` (2 GiB): at the quota etcd raises an alarm and
refuses writes instead of filling its volume; raise it together with
`etcd.persistence.size`, and keep it below. `etcd.persistence.enabled:
false` uses an emptyDir and is for tests only: a new pod starts empty.

etcd serves only TLS (`https://…:2379`) and only to clients with a
certificate its CA signed (`--client-cert-auth`); the apiserver presents
its client certificate (`--etcd-certfile`, `--etcd-keyfile`) and checks
etcd's against the same CA (`--etcd-cafile`). The chart generates the CA,
etcd's serving certificate (`<release>-etcd-tls`) and the apiserver's
client certificate (`<release>-etcd-client-tls`) once and keeps them on
upgrades; or supply both: `etcd.tls.existingSecret` and
`apiserver.etcdTLS.existingSecret` (Secrets with `ca.crt`, `tls.crt`,
`tls.key`; each `ca.crt` the CA of the other side's certificate). A
NetworkPolicy admits only the apiserver's pods to port 2379 (the probes'
port 2381 serves health and metrics); it takes a CNI that enforces
NetworkPolicies (kind's kindnet does).

Otherwise set `apiserver.etcdServers` to an etcd of your own, and
`apiserver.etcdTLS.existingSecret` for its client certificate (without it
the apiserver uses no TLS for etcd).
