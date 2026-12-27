---
title: "Work across the repositories"
description: "One workspace for core and the providers, and the tests that core's chart and APIs have"
---

# Work across the repositories

## Tests

- `make test-chart`: `helm lint`, renders of the defaults and each
  `ci/*-values.yaml` (central, cert-manager, a cell) validated by
  kubeconform, and the golden files of the central and cell profiles
  (`make chart-golden` rewrites them); also the offline flake check
  `checks.chart`.
- `make test` includes the chart's Go tests (`internal/charttest`,
  `cmd/*/chart_test.go`): they render the chart with `helm template`.
- `make kind-smoke`: central (with the UID header, `hack/kind-central.yaml`)
  and a cell in kind. It checks etcd's TLS and NetworkPolicy; cell-a's
  objects bound to its UID; the cell's certificates from `hack/cellpki`
  and its anonymous health paths; the cell joined with `hack/cell-join.sh`, registered with its `CellIdentity`, renewing the heartbeat as it,
  `Connected` and `HealthReported`, and electing in the cell; the cell's
  certificate answered NotFound for another cell's grant and for an earlier cell-a's
  (another UID), and Forbidden for an unselected list; the computelet scheduled; certificates kept by `helm
  upgrade`; and the garbage collector deleting the cell's objects once
  its `ComputeCell` is gone.
- `make cert-manager-smoke`: a cell in kind with a real cert-manager. It
  issues the cell's certificates, renews all of them while nothing restarts,
  and gives the cell's CA a new key, upgrade by upgrade.
- `make test-nix-eri`: the Nix build compiles the working tree's `eri/`
  (the vendor directory holds no copy of it, so editing `eri/` does not
  change `nix/vendor-hash`; after core starts or stops importing an `eri`
  package, run `make vendor-hash`).
- `make check-eri-version`: `go.mod` requires the `eri` of this commit. CI
  runs it on every push to `main`.

## Working across the repositories

The providers require core and its `eri` module from the Go module proxy,
at the commit their `go.mod` pins. `make dev-workspace` (here or in any
provider) writes `../go.work`, which uses the sibling checkouts that exist
(core, `eri`, the three providers; add `apiserver-kit` through
`WORKSPACE_MODULES`), so `go build` and `go test` there use the local core.
No repository tracks it, `GOWORK=off` builds without it, and the Nix builds
(images, `checks.chart`) never see it. Delete `../go.work` to go back.

Core uses its own `eri/` through a `replace`, which other modules do not see:
they get the version that core's `go.mod` requires. After committing a change
of `eri/`, run `make eri-version` and commit the result, so that a module that
depends on core gets the matching `eri` without naming it.

After core's commit is pushed, `make bump-core REV=<core commit>` in each
provider moves its pin: `go.mod`, `go.sum` (tidied with `GOWORK=off`) and
`nix/vendor-hash`.
