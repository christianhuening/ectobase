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

A test that needs an API server finds it through `KUBEBUILDER_ASSETS`, which the shell of `nix develop` sets. So one package can also run by itself:

```sh
go test ./internal/controllers/instance -ginkgo.focus='a part of the name'
```

Several test suites at once are heavy on the disk. Put their data in memory, with `TMPDIR=/dev/shm`.

## Measure disk moves

On Linux, use the [simulator binaries](../providers/simulator.md) from the development shell.
The benchmark starts its own API servers, etcd and controllers. It simulates the hosts, disks and
guests. Its unit tests run with the other Go tests. The measurements run only with `-load.out`.

```sh
go test ./test/load -run '^TestDiskMoves$' -count=1 -v -timeout 2h \
  -load.out moves.jsonl -load.sizes=1x2x4,2x2x4 -load.disks=20 \
  -load.moves=10 -load.move-every=1s
```

Each size gives the cells, hosts per cell and total Machines. One cell measures moves within
that cell. With several cells the two Machines of each pair run in different cells. The test
needs at least one such pair. Each Machine keeps twenty disks here, besides the one disk of
its pair that goes back and forth. With ten Machines on one host (`1x1x10`) there are 200
fixed disks. To compare computelet rate limits, repeat with `-load.host-qps=100` for 100
requests a second and a burst of 200 per kind. `-load.qps` changes the controllers instead.

`Busiest` names the central controller with the most time in reconciliation. `Busy` is the
average number of workers reconciling during the phase, including time waiting for the API.
The instance controller has four workers and the lifecycle controller has one.

The file gets one line of JSON per phase. Start, the first attach and the last detach are
measured separately from the moves. A move is due every second here, even if its pair still
has work. For a longer run at five a second use `-load.moves=18000 -load.move-every=200ms`
and enough pairs, for example `-load.sizes=2x4x32`. Allow time to catch up after the last move.

| In `Moves` | What it measures |
|---|---|
| `Wait` | Time from due until the pair asks to detach. A growing wait can mean too few pairs. |
| `Detach` | Until the old holder and execution grant are gone and neither the backend nor the host has the attachment. |
| `Attach` | From release until the next Machine holds the Volume, the grant is Ready and both the backend and the new host have the attachment. |
| `Total` | From due to the end of attach, including the wait. |
| `Pending` | Moves unfinished one interval after the last was due. The test waits for all of them. |

Times are in seconds. `Central.PerMove` and `Cell.PerMove` give the requests per move at
central and in the busiest cell. `PerVM` counts them per affected Machine, as in other rows.
Use `Counts` for API requests of all clients during the phase, including
background work. The observers watch the APIs and ask the simulated providers directly. They
check for competing writers at each handoff. This measures staging on a host. It cannot say
how soon a guest can use the disk, or what a real storage backend will cost.

## Start a VM while a host drains

On Linux with the same simulator binaries, compare two fresh cells of two hosts each, one
at a time. In each, ten Machines with twenty disks each start on one host. The measurement
checks the placement and counts the disks at both hosts.

```sh
go test ./test/load -run '^TestStartDuringDrain$' -count=1 -v -timeout 1h \
  -load.out starts.jsonl -load.sizes=1x2x10 -load.disks=20
```

In `idle` the host stays in service. In `draining` it drains. Once a disk has left the
source or reached the other host, a new Machine asks to start. The test fails if the
source has emptied by the time the request returns. The new Machine has one disk of
its own, provisioned in advance in both runs. For a smaller trial use `1x2x4` and three
disks. Use one size per run, with 2 to 31 background Machines.

Each phase after setup measures **one start**. Repeat the command for more samples.
`Runs` is the time from the creation request until the host runs the VM, checked every
250 ms. `Shown` ends when central first shows it Running. Check `Drain.ProbeHost` against
`Drain.Source`. The scheduler usually packs VMs on the busy host at rest. During the
drain only the other host can take the new VM. This comparison includes that difference.

`Drain.Disks` and `Drain.Remaining` count disks on the source at the start and just before
the request. A live move can already be at work on the target while all disks are still
on the source. `Drain.Asked` and `Drain.Drained` give seconds from the drain request to the
probe's creation request and to the first observation of the host's `Drained` condition.
Phase time and request counts include the whole drain and the wait until central shows
every Machine running where the host reports it. These two phases leave `Stopped` and
`Peak` at zero. They do not measure other stops or scrape metrics during the start.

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
