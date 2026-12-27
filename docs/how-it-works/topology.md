---
title: "Central, cells and hosts"
description: "What runs where, what can share a cluster, and where customers and tenants fit in"
---

# Central, cells and hosts

This page says which programs run in central, in a cell and on a host, how they reach each other, and
which of them can share a Kubernetes cluster. You need it before you plan an installation. It also
says where your customers fit in, as ectobase knows only namespaces.

```mermaid
flowchart TB
  client["your platform · operators"]:::neutral
  kube["kube-apiserver<br/>of the Kubernetes under central"]:::neutral
  api["central's API server · etcd<br/>controller manager"]:::central
  a["cell-a: cell-apiserver · etcd<br/>cell agent · scheduler · controller manager"]:::cell
  b["cell-b: cell-apiserver · etcd<br/>cell agent · scheduler · controller manager"]:::cell
  ah["hosts of cell-a<br/>computelet · plugins · VMs"]:::host
  bh["hosts of cell-b<br/>computelet · plugins · VMs"]:::host
  data["network and storage of the providers"]:::neutral
  client --> kube
  kube -->|"aggregation"| api
  api ---|"its agent calls central"| a
  api ---|"its agent calls central"| b
  a ---|"computelets call the cell"| ah
  b ---|"computelets call the cell"| bh
  ah -.->|"VM traffic"| data
  bh -.->|"VM traffic"| data
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
```

*Calls go upwards: central calls no cell, and a cell calls no host, with [one exception](#the-console). A cell
agent reaches central through the kube-apiserver as well. Traffic of the VMs never passes central or a cell's control plane.*

## What runs in central

Central lives in a Kubernetes cluster, the Kubernetes under central:

- **central's API server** (`ectobase-apiserver`) serves the groups `compute`, `storage`, `networking`
  and `runtime` of `ectobase.dev`. The kube-apiserver forwards requests for them to it, by
  [aggregation](https://kubernetes.io/docs/concepts/extend-kubernetes/api-extension/apiserver-aggregation/).
- **etcd** for these objects alone, apart from that of Kubernetes.
- **the controller manager** (`ectobase-controller-manager`) makes the assignments of Machines, picks
  their cells and volume pools, moves Machines between cells, and declares cells lost.
- **the controllers of the storage and network providers**, usually.

As requests come through the kube-apiserver, central's API needs that as well as its own processes. No
host depends on it: a computelet calls only its own cell.

### Customers are in front of ectobase

ectobase is an internal API without a user interface. Customers do not log in to it. A layer in front
of it knows them and their organizations, decides what each may see, do and use up, and calls central
for them. That can be an API gateway, the API of your product or a system like kcp. No customer
reaches a cell or a host.

**The boundary between tenants is the namespace**, and ectobase keeps it. A "tenant" in these pages is
whoever has a role for Machines, Volumes and networks in a namespace.

- **The layer in front maps** each customer to namespaces of their own, one or several. Two customers
  never share one, as a Machine may use every Volume and network of its namespace.
- **No reference of a Machine or Volume leaves its namespace.** A Machine names Volumes, networks and
  other provider objects of its own namespace, and a Volume the pull Secret of its own. The API has no
  field for another namespace. A provider must look a reference up in the namespace of the grant or
  Volume that has it.
- **A provider may join tenants if both agree.** A network can offer, for example, peering between two
  namespaces, once an object in each of them declares it. One side alone must never be enough. These
  are the provider's own objects and its own check, and core does not know of them.
- **Equal names do not meet.** At a backend or on a host, things are named after UIDs.
- **Access is by RBAC in central.** The layer in front can use one identity for each tenant, with a
  role in its namespaces alone. A mistake there then stays inside one tenant.
- **Not bounded by a namespace** is how much of the cells and pools a tenant uses up, and what all
  share, such as classes and hosts.

## What runs in a cell

A cell runs these as pods, in a Kubernetes of its own or in one that it shares:

- **the cell-apiserver**, the same program as central's API server in the mode `cell`. It serves the
  group `runtime` and the hosts' Leases on an endpoint of its own. It is not aggregated into the
  kube-apiserver of the cluster that it runs in, and authenticates by certificates of the cell's CA.
- **etcd** for the cell alone.
- **the cell agent, the cell scheduler and the cell controller manager**.
  [A cell and its processes](cell.md) says what each does.

With these a cell starts, moves and recovers its VMs without central. What it cannot do alone is
take a new Machine or give one to another cell.

**How large should a cell be?** That is not measured yet. We think of 100 to 500 hosts. Draw the
boundary where your infrastructure can fail on its own: hosts that share storage, a network fabric,
compatible hardware and a place, with enough room left to take the VMs of a lost host. A large
availability zone can have many cells.

### How a cell and central recognize each other

A name is not enough: a cell that was deleted and created again under its name is another cell.

1. An operator creates the `ComputeCell` in central, and lets the cell join with a token that is valid
   for one hour ([the steps](../operate/cell.md#installing-a-cell)).
2. The cell's agent checks central's endpoint against the CA that it was given, and gets a certificate
   that names the ComputeCell and its UID.
3. The cell keeps that name and UID in its own `CellIdentity`. Central records the UID of the
   `CellIdentity` on the ComputeCell, once.
4. The cell agent checks both directions before it exchanges anything, and again every minute.

If they do not match, for example after a restore or a copy of an etcd, the cell agent exchanges nothing
until an operator has solved it.

!!! warning

    A snapshot of a cell's etcd contains these UIDs, so a restored copy passes for the cell. Make sure
    that the old one does not run any more, and follow
    [Restoring a cell's etcd](../operate/restore.md#restoring-a-cells-etcd).

## What runs on a host

A host is Linux with KVM. It runs:

- **the computelet**, the agent that calls the cell-apiserver
- **the machine runtime**, a provider such as Cloud Hypervisor, and its VM processes
- **a plugin for each storage and network provider** whose disks or interfaces VMs on it use

The computelet can restart at any time. The VMs belong to the machine runtime, and the computelet
finds them there again. It keeps a [journal](computelet.md#what-the-journal-is-for) of its calls on
the host's disk, which must survive a reboot. The chart runs one computelet pod for each host, pinned
to its node.

## The one call downwards: the console { #the-console }

A user can open the [serial console](../get-started/ectoctl.md#open-its-console) of a VM. The bytes go from central's
API server to the cell-apiserver, from there to the computelet, and from there to the machine runtime. Each of
them opens the connection to the next one, for this session alone, passes the bytes on and keeps nothing.

- **Nothing else goes this way.** No decision about a VM needs a call downwards, so central and a cell work as
  before if such a call fails. The session then ends, and the VM runs on.
- **It is off until you [switch it on](../operate/hosts.md#consoles)**, in each cell.
- **It works without central** for an administrator of the cell, who asks the cell-apiserver.

## What can share a cluster

Every installation has at least one cell, also the smallest one, and every computelet calls a cell.
Central and each cell are releases of the same Helm chart, each with an etcd of its own. Where you
install them is your choice. It is no setting, and nothing else is different.

| | One cluster, one cell | One cluster, several cells | A cluster for each cell |
|---|---|---|---|
| Fits | a lab, a small private cloud | several groups of hosts, one team that runs all | several sites, high demands on availability |
| Work to run it | least | more | most |
| VMs run on if the shared cluster is out | yes | yes | yes |
| Cells recover and move VMs while central's **processes** are away | yes | yes | yes |
| Cells recover and move VMs while central's **cluster** is out | no, the cell is out as well | no | yes |
| A VM can move to another cell | there is none | yes | yes |

Several releases in one cluster need a namespace each. The end-to-end tests and
[the demo](../get-started/try-it.md) run central and two cells like that.

Look at what each cell needs in truth. A cell in a cluster of its own still depends on what it shares
with others: power, the network between its hosts and its API, and the providers. The evpn controller,
for example, keeps its state in the Kubernetes under central
[unless you say otherwise](../operate/providers.md#a-provider-that-serves-cells-directly). The number
of hosts matters less: five hosts can deserve a cluster of their own, and a hundred may do without.

An installation cannot be turned from one form into another in place. Add a cell where you want it, and
[move the VMs](../operate/machines.md#a-new-place-for-machines) there.
