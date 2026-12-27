---
title: "Dependencies"
description: "How the Go modules, the GitHub Actions and the tools are pinned and updated"
---

# Dependencies

| What | Pinned in | Updated by |
|---|---|---|
| Go modules | `go.mod`, `eri/go.mod` and their `go.sum` | Renovate |
| The hash of the modules for the Nix build | `nix/vendor-hash` | `make vendor-hash`, on Renovate's branches the workflow `renovate-fixup`, which makes the generated files of the chart too |
| `eri/` as a module of core | `go.mod` | the workflow [`eri-version`](ci.md#eri) |
| GitHub Actions | the workflows, by commit | Renovate |
| The etcd of the chart | `deploy/helm/ectobase/values.yaml`, by digest | Renovate, a new minor version by hand |
| The cert-manager of the tests, `ectobase-e2e`'s too | `nix/cert-manager.json` | Renovate, its hashes `renovate-fixup` or `make cert-manager-hashes` |
| Go, the linters, TLC, the etcd of the tests, the tools of CI | `flake.lock` (nixpkgs) | the workflow `update-flake` |
| The Kubernetes version of the tests | `ENVTEST_K8S_VERSION` in the `Makefile`, `nix/k8s-schemas.nix` | by hand |
| The fork of the API server kit | `replace` in `go.mod` | by hand |
| Core, in the providers and in `ectobase-e2e` | `go.mod`, `flake.nix` or `flake.lock` | their workflows [`bump-core`](repositories.md#move-a-provider) and [`bump-inputs`](https://e2e.ectobase.dev/contribute/#follow) |

## Renovate

Renovate opens its pull requests on Monday morning, one for each group: the Kubernetes modules, the other Go modules, the GitHub Actions, the actions of the release jobs, the etcd of the chart, and cert-manager. It waits seven days with a new release, so that a compromised one can be found. A fix of a known vulnerability comes at once, with the label `security`.

Only the pull request of the GitHub Actions merges by itself, once CI has passed. The actions in jobs that sign a release or hold the key of the release App are in a group of their own, which a maintainer merges after reading the diff.

A major version of a Go module waits on the Dependency Dashboard, because it needs changes in the code.

## The flake

Each Monday the workflow `update-flake` opens a pull request that moves `flake.lock`. It brings a new Go too. Renovate leaves the `go` line of `go.mod` alone, because a version that nixpkgs does not have yet would stop the build.

## Known vulnerabilities

The group `govulncheck` fails if the code calls something with a known vulnerability, in the modules or in Go itself. It can turn red without a change. For Go's own library, start the workflow `update-flake`. For a module, update it:

```sh
go get golang.org/x/net@latest   # in eri/ too, if it has the module
make tidy vendor-hash
```

## A new dependency

Say in the pull request why the standard library or a module that is there does not do. `go.sum` and `nix/vendor-hash` belong to the same commit. `eri/` is what every provider depends on: it has gRPC and protobuf and should stay as small as that.
