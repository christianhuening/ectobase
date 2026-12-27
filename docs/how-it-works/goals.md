---
title: "Goals and alternatives"
description: "What the design aims for, what it leaves out, and the alternatives it was chosen over"
---

# Goals and alternatives

## Goals

- Running VMs and established data paths survive loss of upstream management connectivity.
- Scale by adding cells rather than expanding a single consensus group indefinitely.
- Support heterogeneous compute: CPU, memory, GPUs, NUMA, hugepages, SR-IOV and other PCI devices.
- Preserve Kubernetes-style declarative APIs, authentication, authorization and reconciliation for consumers.
- Guarantee exclusive resource allocation, particularly for physical devices and single-writer disks.
- Support existing gRPC abstractions for network and storage.
- Support small and large installations with one logical cell model and one computelet protocol.
- Support VM migration between cells, preserving stable public VM identity and coordinating ownership transfer. Support cold migration and cross-cell live migration for an explicitly eligible initial VM class (compatible hypervisors, migratable devices, shared storage/network); extend coverage only after validation.
- Enable independent upgrades, maintenance and failure recovery per cell.

## Non-goals

- Active-active execution of a single VM without a separate replication and fencing design.
- Federation, placement, migration or automatic disaster recovery across independent installations.
- A strongly consistent fleet-wide hardware inventory or unrestricted LIST/WATCH across independent stores.
- A full replacement for Kubernetes container orchestration or all hypervisor operations in the first phase.
- In-place migration or conversion between compact, consolidated and distributed control-plane installation profiles. This is separate from required VM mobility between cells.

## Assumptions requiring validation

- The target product is primarily long-lived VMs rather than Pods.
- Hypervisor hardware supports KVM and the chosen VMM; libvirt is a candidate, not a requirement.
- Storage/network plugins can preserve established data paths through management-plane outages.
- Cell boundaries follow operational and infrastructure failure domains. A cell need not correspond one-to-one with an availability zone.
- Initial sizing figures in this proposal are planning hypotheses, not verified platform limits or SLOs.

## Architectural alternatives

| Dimension | A: Broker to Kubernetes compute clusters | B: Central API + direct computelets | C: Autonomous compute cells |
|---|---|---|---|
| Time to production | Faster with mature ecosystem | Custom runtime and scheduling | More initial platform work |
| Failure isolation | Cluster-level | Host runtime only; central management | Cell-level, with independent execution |
| Scale | More clusters | Central connection and write load grows | Add independent cells |
| VM semantics | Backend dependent; may inherit Pod lifecycle | Native | Native |
| Local HA | Possible with local operators | Limited without additional coordinator | Delegated within cell |
| Operational burden | Many Kubernetes clusters | Custom agent and fleet scheduler | Custom distributed control plane |
| Device allocation | Existing K8s mechanisms, integration required | Custom | Local topology-aware allocation |

```mermaid
flowchart TB
  a["A · Broker API"]:::central
  b["B · Direct API"]:::central
  c["C · Central API"]:::central
  a1["K8s compute<br/>clusters A / B"]:::cell
  b1["Central scheduler"]:::central
  c1["Autonomous<br/>cells A / B"]:::cell
  av["kubelet + VM backend"]:::host
  bv["Computelets"]:::host
  cv["Computelets"]:::host
  a --> a1
  a1 --> av
  b --> b1
  b1 --> bv
  c --> c1
  c1 --> cv
  classDef central fill:#FFE4D0,stroke:#D95F0E,color:#042D31
  classDef cell fill:#CFF1EC,stroke:#0D8A88,color:#042D31
  classDef host fill:#DCE9F5,stroke:#3F6E9A,color:#042D31
  classDef warn fill:#FFF2C9,stroke:#A77A06,color:#042D31
  classDef neutral fill:#EEF3F3,stroke:#647F84,color:#042D31
  classDef danger fill:#FBDCDC,stroke:#C0373A,color:#042D31
```

*Figure 1. Three architectural alternatives. C partitions scheduling and execution into autonomous cells.*

**Decision:** choose C as the logical target architecture. Deploy it compactly for small installations, or physically distribute it for stronger failure isolation. A remains a useful first backend if using Kubernetes/KubeVirt accelerates delivery. Do not equate removing kubelet with eliminating the central blast radius: option B retains a centralized control dependency and lacks cell-level autonomy.

Kubernetes may still run management services and cell controllers on independent management infrastructure; it need not run on the hypervisors themselves.

## References and architecture precedents

The implementation baseline comes from the Ectobase repositories and the IronCore design proposal. The following documentation provides relevant precedents; it does not validate the proposed scale, failure guarantees or operational SLOs.

1. Kubernetes, [API aggregation layer](https://kubernetes.io/docs/concepts/extend-kubernetes/api-extension/apiserver-aggregation/) and [aggregation authentication and authorization](https://kubernetes.io/docs/tasks/extend-kubernetes/configure-aggregation-layer/).
2. Kubernetes, [Considerations for large clusters](https://kubernetes.io/docs/setup/best-practices/cluster-large/) and [node behavior](https://kubernetes.io/docs/concepts/architecture/nodes/).
3. etcd, [System limits](https://etcd.io/docs/v3.7/dev-guide/limit/) and [backend database size considerations](https://etcd.io/blog/2023/how_to_debug_large_db_size_issue/).
4. Kubernetes, [kube-apiserver command-line reference](https://kubernetes.io/docs/reference/command-line-tools-reference/kube-apiserver/) (per-resource etcd overrides).
5. Kubernetes, [API concepts](https://kubernetes.io/docs/reference/using-api/api-concepts/) (resourceVersion, LIST, WATCH and pagination).
6. OpenStack Nova, [Cells v2](https://docs.openstack.org/nova/latest/admin/cells.html) and [cell layout](https://docs.openstack.org/nova/victoria/user/cells-v2-layout.html).
7. OpenStack Placement, [Placement documentation](https://docs.openstack.org/placement/latest/doc-placement.pdf) (inventory, traits and nested providers).
8. Kubernetes, [Dynamic Resource Allocation](https://kubernetes.io/docs/concepts/resource-management/dynamic-resource-allocation/) (device classes, slices and claims).
9. KubeVirt, [Architecture](https://kubevirt.io/user-guide/architecture/) (virtualization controllers and node daemon).
10. Kueue, [MultiKueue](https://kueue.sigs.k8s.io/docs/concepts/multikueue/) (central dispatch and worker admission).
11. OpenStack Nova, [Cells v2 cross-cell move operations](https://docs.openstack.org/nova/2026.1/admin/cells.html), [evacuation](https://docs.openstack.org/nova/2026.1/admin/evacuate.html) and [live migration configuration](https://docs.openstack.org/nova/yoga/admin/configuring-migrations.html) (migration limits, recovery/fencing and storage modes).

12. Kubernetes, [sample-apiserver](https://github.com/kubernetes/kubernetes/blob/master/staging/src/k8s.io/sample-apiserver/README.md) (standalone/aggregated server machinery) and [kubelet reconciliation](https://kubernetes.io/docs/reference/node/kubelet-sync-loop/).
13. Kubernetes, [Node authorization](https://kubernetes.io/docs/reference/access-authn-authz/node/) and [Leases](https://kubernetes.io/docs/concepts/architecture/leases/) (host authorization and heartbeat design precedents).
14. QEMU, [Postcopy](https://www.qemu.org/docs/master/devel/migration/postcopy.html) (migration behavior and failure exposure).

**Conclusion:** Use Kubernetes to manage the cloud, not necessarily to run the cloud. Keep strongly consistent allocation local, upstream state compact and capacity summaries eventually consistent. Co-location is an installation optimization, not an architectural exception; independent physical cell infrastructure is required for autonomous coordination through a complete central outage. Prove autonomous runtime behavior through failure injection before increasing cell or fleet size.
