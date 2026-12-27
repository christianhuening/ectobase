---
icon: lucide/orbit
title: "Home"
description: "Provider-agnostic infrastructure for virtual machines: autonomous cells, replaceable providers and model-checked protocols"
hide:
  - navigation
  - toc
---

<div class="ectobase-hero" markdown="1">
<div class="ectobase-hero__content" markdown="1">

# ectobase

Provider-agnostic infrastructure for virtual machines. One Kubernetes-style API in front, cells that
run on their own behind it, and protocols that are model-checked before they are trusted with a disk.

[Get started :material-arrow-right:](get-started/index.md){ .md-button .md-button--primary }
[Try it](get-started/try-it.md){ .md-button }

</div>
<div class="ectobase-hero__logo" markdown="1">

![An octopus in an astronaut's helmet, holding three connected cells](assets/logo.svg)

</div>
</div>

<div class="ectobase-feature" markdown="1">
<div markdown="1">

## Bring your own hypervisor, storage and network

ectobase runs no VM, stores no disk and routes no packet itself. Providers do, as separate programs
behind one gRPC contract, **ERI**. Central, the cells and your manifests stay the same when you
replace one.

Four providers exist: Cloud Hypervisor, Ceph, disks on the hosts, and EVPN. A conformance suite holds
each to the answers that ectobase relies on, and it is there for yours too.

[Build a provider :material-arrow-right:](providers/index.md)

</div>
<div markdown="1">

```mermaid
flowchart TB
  api["Machine · Volume · Network"]:::central
  eri["ERI"]:::cell
  vm["hypervisor<br/>Cloud Hypervisor, or yours"]:::host
  disk["storage<br/>Ceph, local disks, or yours"]:::host
  net["network<br/>EVPN, or yours"]:::host
  api --> eri
  eri --> vm
  eri --> disk
  eri --> net
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
```

</div>
</div>

<div class="ectobase-feature ectobase-feature--turned" markdown="1">
<div markdown="1">

## Cells that work alone

A cell is a group of hosts with its own API server, database and controllers. Central gives it a VM;
from then on the cell starts it, moves it off a drained host and recovers it from a lost one.

Lose central, and every VM keeps running and every cell keeps healing. Lose a cell, and the others do
not notice. To grow, add a cell.

[Central, cells and hosts :material-arrow-right:](how-it-works/topology.md)

</div>
<div markdown="1">

```mermaid
flowchart TB
  c["central, away"]:::gone
  a["cell-a<br/>own API, database, controllers"]:::cell
  b["cell-b<br/>own API, database, controllers"]:::cell
  h1["host, lost"]:::gone
  h2["host<br/>the VM starts here again"]:::host
  h3["hosts<br/>VMs run on"]:::host
  c -.- a
  c -.- b
  a -.- h1
  a --> h2
  b --> h3
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef gone fill:#EEF3F3,stroke:#647F84,color:#647F84,stroke-dasharray:4 4
```

</div>
</div>

## Checked before it is trusted

The hard part of running VMs is the moment when a host goes silent: start the VM elsewhere too early,
and two hosts write to one disk. ectobase rules that out by design, and checks the design at four
levels.

<div class="grid cards ectobase-two" markdown>

-   :lucide-sigma: __Protocols as TLA+ models__

    ---

    Fencing, moves, delegation and recovery each have a model. The checker walks through every order
    of messages, losses and restarts within its bounds. Mutations remove a safeguard on purpose, and
    must be caught.

    [:octicons-arrow-right-24: The models](https://github.com/ectobase/ectobase/tree/main/models/tla)

-   :lucide-flask-conical: __The real code in a simulator__

    ---

    `ectobase-sim` runs the real central and the real cells on one machine, without KVM. More than 60
    scenarios lose hosts, cells and answers at the worst moment. It is a command and a Go library, so
    you can run your own provider in it.

    [:octicons-arrow-right-24: The simulator](providers/simulator.md)

-   :lucide-list-checks: __One suite for every provider__

    ---

    The conformance suite asks a provider the awkward questions: late calls, repeated calls, calls for
    a host that is long gone.

    [:octicons-arrow-right-24: Build a provider](providers/index.md)

-   :lucide-server: __Real VMs, end to end__

    ---

    Two cells, Ceph, EVPN and VMs on KVM. The tests pull the plug on hosts, central and whole cells.
    You can start the same environment on your computer.

    [:octicons-arrow-right-24: Try it](get-started/try-it.md)

</div>

## Day to day

<div class="grid cards" markdown>

-   :lucide-wrench: __Maintenance without a call sheet__

    ---

    Drain a host, and its cell moves the VMs away. To empty a cell, ask for a
    new place for its VMs, and central finds them one in another cell. Moving a VM while it runs is
    there as an experiment.

    [:octicons-arrow-right-24: Moving a Machine](how-it-works/migration.md)

-   :lucide-hard-drive: __Disks with a life of their own__

    ---

    A disk is an object that outlives its VM. Fill it from an image in any OCI registry, and grow
    it later. Or take one on the host that you can afford to lose.

    [:octicons-arrow-right-24: OCI disk artifacts](providers/disk-artifact.md)

-   :lucide-message-circle-question: __It says what it waits for__

    ---

    A VM that does not start names the reason in its conditions, down to the provider and the host.
    ectobase goes on by itself once the cause is gone.

    [:octicons-arrow-right-24: Machines that wait](operate/machines.md)

-   :lucide-recycle: __It cleans up after itself__

    ---

    Hosts that come back are let in again, and blocks on lost ones are lifted once nothing can come of
    them. One page says who removes what, and what is left for you.

    [:octicons-arrow-right-24: Who cleans up what](operate/cleanup.md)

-   :lucide-users: __Tenants are namespaces__

    ---

    A VM uses only disks and networks of its own namespace, and Kubernetes RBAC says who may do what.
    Put your own portal or API gateway in front.

    [:octicons-arrow-right-24: Customers and tenants](how-it-works/topology.md#customers-are-in-front-of-ectobase)

-   :lucide-key-round: __Rights that end at the cell__

    ---

    Every cell, host and provider has a certificate of its own. A cell reads only what is assigned to
    it, and the credential of a disk never reaches central.

    [:octicons-arrow-right-24: Trust and security](how-it-works/security.md)

</div>

## A virtual machine is an object

```yaml
apiVersion: compute.ectobase.dev/v1alpha1
kind: Machine
metadata:
  name: web
spec:
  power: "On"
  machineClassRef: {name: small}
  interfaces:
    - name: net0
      attachment:
        className: evpn
        ref: {apiGroup: evpn.ectobase.dev, kind: Network, name: my-network}
  volumes:
    - name: root
      volumeRef: {name: web-root}
```

Use it with kubectl, GitOps or a client of your own. ectobase is an internal API for platform teams: it
has no user interface, and a namespace is the boundary between tenants.

!!! warning "A prototype"

    ectobase runs end to end, and its tests pass. Nobody runs it in production yet, and its APIs change
    without a migration path. [Status and limits](get-started/status.md) says what works and what does
    not.
