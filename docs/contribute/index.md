---
title: "Contribute"
description: "How the code is laid out, how to build and test it, and what comes next"
---

# Contribute

ectobase is a prototype, and its design is still open to argument. Bug reports, questions and
pull requests are welcome.

## The repositories

| Repository | What is in it |
|---|---|
| [ectobase](https://github.com/ectobase/ectobase) | central, the cells, the computelet, ERI, the simulator and the chart |
| [ectobase-provider-ceph](https://github.com/ectobase/ectobase-provider-ceph) | persistent disks |
| [ectobase-provider-local-ephemeral](https://github.com/ectobase/ectobase-provider-local-ephemeral) | disks on the hosts |
| [ectobase-provider-evpn](https://github.com/ectobase/ectobase-provider-evpn) | networks |
| [ectobase-provider-ovn](https://github.com/ectobase/ectobase-provider-ovn) | networks with full VPCs. It is only beginning |
| [ectobase-provider-cloud-hypervisor](https://github.com/ectobase/ectobase-provider-cloud-hypervisor) | virtual machines |
| [ectobase-e2e](https://github.com/ectobase/ectobase-e2e) | the end-to-end tests and the demo |

## In this repository

| Path | What is in it |
|---|---|
| `api/` | the Kubernetes APIs: compute, storage, networking and runtime |
| `eri/` | the contract with the providers and its conformance suite, a Go module of its own |
| `cmd/`, `internal/` | central's and the cells' programs |
| `pkg/` | the libraries for providers: `volumeprovider`, `networkprovider`, `simtest` |
| `deploy/helm/ectobase/` | the chart for central and for a cell |
| `models/tla/` | the protocols as TLA+ models |
| `docs/`, `zensical.toml` | this site |

## Build it

[Nix](https://nixos.org/download/) brings every tool:

```sh
nix develop
make build test lint
```

`nix run .#docs-serve` serves this site while you edit it.

| To know | Read |
|---|---|
| how code, comments and commits look | [Conventions](conventions.md) |
| which test a change needs | [Testing](testing.md) |
| how many disks a second ectobase keeps up with | [Benchmark of disks](benchmark.md) |
| what CI runs, and why a job is red | [Continuous integration](ci.md) |
| how a dependency is updated | [Dependencies](dependencies.md) |
| how a release is made | [Release](releasing.md) |

[Work across the repositories](repositories.md) sets up one workspace for core and the providers,
[Read objects in a controller](controllers.md) has the rules for lists and watches, and the
[Roadmap](roadmap.md) says what comes next.
