---
title: "Work across the repositories"
description: "One workspace for core and the providers, a change of ERI, and the tests of the chart"
---

# Work across the repositories

Core, its ERI module and each provider are Go modules of their own, and a provider pins one commit of core.
This page shows how to work on several of them at once, and how a change gets from core to the providers. The
last section lists core's tests that check more than one part together.

## Build against your local core { #working-across-the-repositories }

1. Clone the repositories side by side, into one directory.
2. In one of them, run

    ```sh
    make dev-workspace
    ```

    It writes `../go.work` with the checkouts that it finds: core, `eri`, and the providers for Ceph, evpn and
    Cloud Hypervisor. To choose others, give their directories, for example the local-ephemeral provider's, or `apiserver-kit`:

    ```sh
    make dev-workspace WORKSPACE_MODULES="ectobase ectobase/eri ectobase-provider-local-ephemeral"
    ```

`go build` and `go test` now use your local core. No repository tracks the file. `GOWORK=off` builds without
it, and the Nix builds never see it. Delete `../go.work` to go back.

## Change ERI

ERI, the contract with the providers, is in `eri/`. Core uses its own copy through a `replace` in `go.mod`.
Other modules do not see that: they get the version that core's `go.mod` requires. So after a change:

1. Commit the change of `eri/`.
2. Run `make eri-version`, which enters that commit into `go.mod`, and commit the result.

`make check-eri-version` checks this, and CI runs it on every push to `main`. If core starts or stops importing
a package of `eri`, or any other module changes, also run `make vendor-hash`.

## Move a provider to a new core { #move-a-provider }

Each provider has the workflow `bump-core`. It opens a pull request when core is released, and each Monday for the newest commit of core's `main`. To move a provider by hand, push core's commit and run this in the provider:

```sh
make bump-core REV=<core commit>
```

It changes `go.mod`, `go.sum` and `nix/vendor-hash`, and the flake input that brings the theme of the site.

`go.mod` names the commit, also for a release: `eri/` is a module of its own and has no tags, and both have to come from the same commit.

`ectobase-e2e` follows core and the providers [by itself](https://e2e.ectobase.dev/contribute/#follow), as long as its tests pass.

## Tests of the parts together { #tests }

`make test` runs the tests of every module, those of the chart included (`internal/charttest`,
`cmd/*/chart_test.go`), which render it with `helm template`. Beside that:

| Command | What it checks | Needs |
|---|---|---|
| `make test-chart` | `helm lint`, and the renders of the defaults and of each `ci/*-values.yaml` against the Kubernetes schemas and the golden files. `make chart-golden` rewrites these. The flake check `checks.chart` does the same offline | – |
| `make kind-smoke` | the chart in real clusters, central and a cell | Docker |
| `make cert-manager-smoke` | a cell with a real cert-manager: it issues the certificates, renews all of them while nothing restarts, and gives the cell's CA a new key, upgrade by upgrade | Docker |
| `make test-nix-eri` | that the Nix build compiles the `eri/` of your checkout. No copy of it is vendored, so a change of `eri/` does not change `nix/vendor-hash` | Nix |

??? note "What `make kind-smoke` looks at"
    - etcd's TLS and its NetworkPolicy
    - the cell's certificates from `hack/cellpki`, and the probes of the cell-apiserver, which need no identity
    - the cell joins with `hack/cell-join.sh`, registers with its `CellIdentity`, renews the heartbeat, is
      `Connected` and `HealthReported`, and elects its leaders in the cell
    - the cell's certificate gets NotFound for a grant of another cell, and of an earlier cell of the same name,
      and Forbidden for a list without a selector
    - the computelet's pod is scheduled
    - `helm upgrade` keeps the certificates
    - the cell's objects in central are gone once its `ComputeCell` is
