---
title: "Roadmap"
description: "What comes next, and what is still undecided"
---

# Roadmap

Ectobase is a proof of concept. [The cell PoC](../get-started/status.md) says what works, how to run it
and what its limitations are. This page says what is built, in one line for each
milestone, and what comes next.

## Built

| Milestone | Outcome |
|---|---|
| M1: the cell PoC | One central control plane and two cells, with the real Ceph, evpn and Cloud Hypervisor providers |
| M1.5: direct cell placement | Central places a Machine on a `ComputeCell`, committed by name and UID, and the cell selects the host |
| M2: disconnected operation | VMs run on while central is away. Central declares a silent cell lost, and only an operator confirms that and readmits it |
| M3: cell assignment and delivery boundary | The committed `spec.cellRef` is the assignment, and central enforces what a cell can read and write ([Section 4.2](../how-it-works/lifecycle.md#delivery-boundary)) |
| M4: provider modularity | A provider is installed by its chart, without a change in core. It reports its readiness per host, and its outage blocks only the Machines that need it |
| M5: cell autonomy | The only way a Machine runs: central gives it to a cell with a range of epochs, and the cell starts it, drains its host and recovers it from a lost host, without central. A cell without room gives it back. Central moves Machines between cells, offline or live |

## The next network provider

It is planned on OVN. evpn is the only one today.

## M6: engineering preview

High-availability qualification of central and the cells, operational
tooling, benchmarks (placement throughput, failover, etcd), and failure
testing across the matrix in the architecture's Section 7.8 and the
required failure-injection tests of Section 10.

Controlled recovery of a central restored from an older backup: an
operator can preserve workloads created after it before normal
reconciliation resumes, central decides on adopting or retiring each, and
what the backends still hold for Machines central does not know is
released after a verified teardown or a fence. Volumes without an owner
stay as orphaned until someone decides
([Operating a cell](../operate/restore.md#restoring-centrals-database)).

## Live-migration qualification, in parallel

Live migration within a cell and between cells is part of the product, but experimental:
it works as an opt-in, the end-to-end suite shows both, and it is not stable. It stays off
by default until a provider combination is qualified. Left for that: the Cloud Hypervisor device_tree deadlock fixed
upstream or patched, a migration watchdog, and a failure and a cancellation during a move
with real VMs.

## Open decisions

- Target fleet size, architecture mix, VM density and expected churn; management API latency/availability and workload continuity targets. Supported installation profiles and their minimum infrastructure prerequisites.
- How long a cell has to work without central, and what must still be possible then.
- Availability classes, protected HA and migration headroom, recovery-time and recovery-point objectives, and migration downtime.
- Cell boundaries relative to racks, zones, network fabrics, storage ownership and failure-budget targets.
- GPU modes and device catalog; custom shapes versus fixed flavors; MIG/vGPU layout management.
- Which provider combination is qualified for live migration first, and what that takes.
- The topology of a cell's etcd in production, and who backs it up and restores it.
- Public API compatibility requirements for cross-shard LIST/WATCH and future re-sharding.
