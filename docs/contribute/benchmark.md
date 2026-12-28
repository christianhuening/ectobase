---
title: "Benchmark of disks"
description: "Measure what the disks cost that running Machines get and lose, how long they take, and compare two versions"
---

# Benchmark of disks

A Machine that runs a node of a Kubernetes cluster gets and loses disks as its pods come and go. `make sim-bench` measures what that costs and how long it takes, on [the simulator](../providers/simulator.md), without root and without VMs. `make sim-bench-report` shows two versions side by side.

```sh
make sim-bench SIM_BENCH_RUN=DiskCost          # one run, a few minutes
make sim-bench                                 # every run, with their own sizes
make sim-bench SIM_BENCH_RUN=DiskMoves SIM_BENCH_FLAGS="-load.sizes=2x4x32 -load.disks=4 -load.moves=60"
make sim-bench-report SIM_BENCH_DIR=NEW BASELINE=OLD
```

| `SIM_BENCH_RUN` | What happens |
|---|---|
| `DiskMoves` | Disks go back and forth between Machines at a fixed rate, in one cell or between cells. [Testing](testing.md#measure-disk-moves) describes it and its flags. |
| `DiskCost` | One Machine gets 20 disks and loses them, one after the other. Nothing else happens. |
| `DisksAtOnce` | One Machine gets 20 disks at the same moment, and loses them at the same moment. |
| `DiskBurst` | Ten Machines of one host lose 20 disks each, and ten others get them. Meanwhile ten Machines start, and another host is lost. The same without the disks comes first. |
| `DisksAfterCentral` | Central is away for a minute. The disks that should move meanwhile are asked for again and again, and all move when it is back. |

`SIM_BENCH_RUN` takes several with `|` between them. `SIM_BENCH_FLAGS` takes flags of `test/load`: `-load.sizes` (cells x hosts per cell x Machines), `-load.disks` (disks for each Machine), `-load.move-every` (between two moves), `-load.idle` (how long central is away), `-load.qps` and `-load.host-qps` (limits of the clients), `-load.callers` (which controller of central asks what). The results go to `SIM_BENCH_DIR`, or to `artifacts/bench/<time>` without it.

## Read the results

`results.txt` is for a person, and `results.jsonl` has the same with one line for each phase. The table at the end has the most important numbers.

- **Requests** are those for one attach or detach, or for one move, at central and at the cells. They hardly depend on the machine, so they compare anywhere. Those that repeat while nothing changes are in them. `Counts` in `results.jsonl` has them by kind.
- **Times** go from the request until the host and the storage backend have the disk, or have let go of it. [Testing](testing.md#measure-disk-moves) says what is not in them.
- **New Machine runs after** is how long a Machine that was created meanwhile took to run. **Machine of lost host runs after** counts from when the cell knows that the host is lost. The disks and the new Machines begin then too.
- **Client at its limit** is a client that waited for its own limit of requests for a second or longer.

Times compare only on the same machine, with little else running. Each result names the machine and its load. Run what matters more than once. The API servers, etcd and all controllers are real. Hosts, guests and the storage backend answer at once, and etcd does not sync to disk, so a real installation takes longer.

## The bound in CI

`TestDiskRequestsBound` attaches and detaches a few disks, and fails if one takes more requests than a bound, which has some room. It checks no times. If you add a request on purpose, change the bound in `test/load/diskbound_linux_test.go`, and say in the pull request what the request is for.
