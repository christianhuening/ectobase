---
title: "Goals and alternatives"
description: "What the design aims for, what it leaves out, and the alternatives it was chosen over"
---

# Goals and alternatives

This page says what ectobase is meant to do, what it leaves out, and why it has cells instead of one
large control plane or many Kubernetes clusters. Read it to judge whether ectobase fits you. The goals
are aims, not promises: [Status and limits](../get-started/status.md) says how far each has come.

## What it aims for

- VMs and their network and disk connections survive the loss of the control plane.
- An installation grows by adding cells, not by making one database larger.
- A disk that takes one writer never has two.
- The API is one that Kubernetes users know: declarative objects, authentication, RBAC and
  controllers.
- Hypervisor, storage and network can be replaced behind a gRPC contract.
- Small and large installations work alike: the same cell and the same agent on the hosts.
- A VM can move between cells and keeps its identity.
- Each cell can be upgraded, maintained and repaired on its own.
- Hosts may differ. The design leaves room for GPUs, NUMA, hugepages and PCI devices, which are
  [not built yet](../get-started/status.md#what-is-not-built).

## What it leaves out

- One VM that runs on two hosts at once.
- One API over several independent installations, with placement, moves or disaster recovery between
  them.
- One strongly consistent list of all hardware of all cells.
- Containers. It does not replace Kubernetes.
- A tool that turns a small installation into a distributed one in place. VMs move between cells; a
  control plane does not.

## What it assumes

- Most workloads are VMs that live long, not pods.
- The hosts have KVM.
- The storage and network keep existing connections up while their control planes are away.
- A cell follows the lines along which your infrastructure fails. That need not be an availability
  zone.

## Which alternatives there were

| | A: a broker in front of Kubernetes clusters | B: one central API, and agents on the hosts | C: autonomous cells |
|---|---|---|---|
| **Effort to get there** | least, as the ecosystem exists | a runtime and a scheduler of its own | most |
| **What one failure takes along** | a cluster | all control, as it is central | a cell |
| **Growth** | more clusters | connections and writes at the center grow with every host | more cells |
| **Meaning of a VM** | that of the backend, perhaps the life of a pod | its own | its own |
| **Recovery on site** | with operators in the cluster | hardly, without another coordinator | in the cell |
| **Work to run it** | many Kubernetes clusters | an agent and a scheduler for the whole fleet | a distributed control plane |

```mermaid
flowchart TB
  a["A · broker API"]:::central
  b["B · one API"]:::central
  c["C · central API"]:::central
  a1["Kubernetes<br/>clusters"]:::cell
  b1["one scheduler"]:::central
  c1["autonomous cells"]:::cell
  av["kubelet and VM backend"]:::host
  bv["agents"]:::host
  cv["computelets"]:::host
  a --> a1
  a1 --> av
  b --> b1
  b1 --> bv
  c --> c1
  c1 --> cv
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
```

*C divides scheduling and execution among cells.*

**ectobase is C.** B removes the kubelet, but keeps one place on which every host depends, and nothing
near the hosts could recover a VM. In C that is the cell. A small installation runs central and one
cell in the same cluster, and a large one gives each cell infrastructure of its own.
[Central, cells and hosts](topology.md) compares these.

Kubernetes still has a part: it runs the pods of central and of the cells. A cell's API server and
controllers need nothing from it once their pods run.

## Where the ideas come from

These systems and documents shaped the design. They are no evidence for how ectobase itself scales or
fails.

- Kubernetes: the [API aggregation layer](https://kubernetes.io/docs/concepts/extend-kubernetes/api-extension/apiserver-aggregation/),
  the [sample-apiserver](https://github.com/kubernetes/kubernetes/blob/master/staging/src/k8s.io/sample-apiserver/README.md),
  [node authorization](https://kubernetes.io/docs/reference/access-authn-authz/node/) and
  [Leases](https://kubernetes.io/docs/concepts/architecture/leases/)
- OpenStack Nova: [Cells v2](https://docs.openstack.org/nova/latest/admin/cells.html) and
  [evacuation](https://docs.openstack.org/nova/2026.1/admin/evacuate.html)
- OpenStack Neutron: [ML2 drivers](https://docs.openstack.org/neutron/latest/admin/config-ml2.html)
- The [Container Storage Interface](https://github.com/container-storage-interface/spec/blob/master/spec.md),
  which separates the controller of a storage from its part on the host
- [KubeVirt](https://kubevirt.io/user-guide/architecture/), with its virtualization controllers and its
  agent on each node
- [MultiKueue](https://kueue.sigs.k8s.io/docs/concepts/multikueue/), which dispatches centrally and
  admits on site
