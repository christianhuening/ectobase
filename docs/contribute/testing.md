---
title: "Testing"
description: "The kinds of tests, which one a change needs, and how to run them"
---

# Testing

Test a change at the cheapest level that can show it.

| Kind | Where | What it shows | Time |
|---|---|---|---|
| Unit test | beside the code | logic, errors, formats | seconds |
| Controller test | `internal/controllers`, `internal/cellagent`, `internal/hostscheduler`, `pkg/computelet` and others | a component against a real API server and etcd (envtest) | minutes |
| Control plane test | `test/envtest`, `test/cell`, `test/centralcell`, `test/cellprovider`, `test/autonomy` | the APIs, admission and several components together | 5 to 15 minutes each |
| Scenario | `pkg/sim/scenarios`, run by [the simulator](https://ectobase.dev/providers/simulator/) | the whole of ectobase with simulated hosts, through crashes, lost answers and lost hosts | seconds to minutes each |
| Model | `models/tla` | that a protocol is right in every order of events, for small numbers of hosts and faults | seconds to hours |
| Conformance test | `eri/conformance` | that a provider keeps the contract | minutes |
| [Test with several machines](vm-tests.md) | `nix/vmtest` of the providers | a provider on real hosts, with real VMs | minutes |
| End-to-end test | [ectobase-e2e](https://github.com/ectobase/ectobase-e2e) | real VMs on Ceph and EVPN | about an hour |

## Run them

In the [development shell](index.md), `nix develop`:

```sh
make test                                                  # every Go test, more than an hour
go test ./internal/fence/...                               # one package without a control plane
make test testargs='-run TestX'                            # with the API server and etcd for envtest
make ci GROUP=controllers                                  # a group of CI
ectoctl sim run host-loss                                  # one scenario
ectoctl sim run --list                                     # all scenarios
```

A test that needs an API server reads `KUBEBUILDER_ASSETS`. `make test` and `make ci` set it. To run one package by itself, set it once:

```sh
export KUBEBUILDER_ASSETS=$(go run sigs.k8s.io/controller-runtime/tools/setup-envtest use 1.33.0 --bin-dir $PWD/bin -p path)
go test ./internal/controllers/instance -ginkgo.focus='a part of the name'
```

Several test suites at once are heavy on the disk. Put their data in memory, with `TMPDIR=/dev/shm`.

## What a change needs

- A fix has a test that fails without it.
- A new step of a lifecycle has a scenario, which also runs through a crash or a lost answer in that step. Providers run the same scenarios, so a scenario only uses what each provider can do.
- A change of the ERI has a conformance test.
- A change of the chart has new golden files: `make chart-golden`. Read their diff before you commit it.

## Models { #models }

A model in `models/tla` describes one protocol, such as the allocation of a host or the handoff of a volume, and TLC tries every order of its steps. Change the model with the protocol, in the same pull request. If a change of such code leaves the protocol as it is, say so in the pull request.

```sh
make ci GROUP=models-changed     # the models that your branch touches
make models-quick                # the quick set, about an hour on 4 CPUs
make models-mutations            # each mutation drops one check, and its property must fail
make models                      # everything, more than eight hours on 4 CPUs
```

A new configuration goes into a list of `models/tla/check.sh`: `quick` if it takes less than some two minutes, otherwise `full`. A new safety check gets a mutation. A new module gets the code that it describes in `models/tla/code-paths`. [Continuous integration](ci.md#models) says what runs when.

Add the label `models:full` to a pull request that changes how a protocol works.

## End-to-end tests { #end-to-end-tests }

They need Linux with `/dev/kvm`, Docker, 9 GB of free memory and about 37 GB of free disk. They load kernel modules, so read [what they change on your computer](https://e2e.ectobase.dev/try/your-machine/) first.

```sh
git clone https://github.com/ectobase/ectobase-e2e ../ectobase-e2e
cd ../ectobase-e2e
nix develop --command make e2e CORE_DIR=$OLDPWD
```

Run them for a change of the chart, of how components find or trust each other, or of what the hosts and the providers do to a VM. The label `e2e` is for the same changes.
