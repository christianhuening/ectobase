---
title: "Access rights"
description: "The roles that the chart installs, and which rights you give to operators and tenants"
---

# Access rights

In central, Kubernetes' RBAC decides who may do what with ectobase's objects. In a cell, the certificates
decide. This page says what to give to tenants and operators, and what the chart gives to its own parts.
Read the first two sections before you let anybody else into central.

## What a tenant may have

Give a tenant a Role in its own namespaces, for `machines`, `volumes` and the networks of your provider. The
rest of the rules:

- **List the verbs.** `verbs: ["*"]` contains `recover` too, with which somebody can cut a VM off.
- **Give nothing in `runtime.ectobase.dev`.** That is the platform's own record of where a Machine runs.
- **Leave out `machines/status` and `volumes/status`.** The controllers trust what is there.
- **Give the console on its own.** Whoever may read or change a Machine cannot open its
  [console](../how-it-works/security.md#who-can-open-a-console). That takes `get` and `create` on `machines/console`:

    ```yaml
    apiVersion: rbac.authorization.k8s.io/v1
    kind: Role
    metadata:
      name: vm-console
      namespace: shop
    rules:
      - apiGroups: ["compute.ectobase.dev"]
        resources: ["machines/console"]
        verbs: ["get", "create"]
    ```


[Customers are in front of ectobase](../how-it-works/topology.md#customers-are-in-front-of-ectobase) says
where tenants come from.

## What only an operator may say

Some annotations are an operator's word: that a host is off, or that a VM is to be cut off. To set one takes a
verb of its own, beside the right to edit the object. The chart gives these verbs to nobody. A cluster admin
has them.

| Verb | On | For the annotation |
|---|---|---|
| `confirm-exclusion` | `fences` in `runtime.ectobase.dev` | `runtime.ectobase.dev/host-exclusion-confirmed`, set, changed or removed: a lost host [is off](remove-host.md#confirming-that-a-lost-host-is-off) |
| `confirm-exclusion` | `computecells` in `compute.ectobase.dev` | `compute.ectobase.dev/exclusion-confirmed` and `compute.ectobase.dev/readmit`, set, changed or removed: nothing runs in this [lost cell](lost-cell.md#a-lost-cell-confirming-exclusion-and-readmitting) any more, or it takes Machines again |
| `recover` | `fences` in `runtime.ectobase.dev` | `runtime.ectobase.dev/force-lift`, set, changed or removed: the deletion of a Fence [lifts what stands](fences.md#forcing-the-end-of-a-fence), whatever the host does |
| `recover` | `machines` in `compute.ectobase.dev` | `compute.ectobase.dev/recover`, set or changed: it cuts a Machine's epoch off and starts the next one, whatever holds the recovery back |
| `recover` | `machines` in `compute.ectobase.dev` | `compute.ectobase.dev/reschedule`, set or changed: it gives a Machine [a new place](machines.md#a-new-place-for-machines), and cuts its host off if [too many hosts are lost](remove-host.md#many-hosts-lost-at-once) |

A tenant may leave the two annotations of a Machine as they are, or remove them.

On a cell's own Fence, `host-exclusion-confirmed` takes an administrator of the cell.

## What the parts of central have

| Who | What |
|---|---|
| controller manager | the four API groups of ectobase with every verb except those of an operator, Leases, events (create, patch) and namespaces (get, list, watch). In `ectobase-cells` what it needs to make [each cell's objects](central.md#what-central-makes-for-each-cell). It approves requests for certificates of `kubernetes.io/kube-apiserver-client`, for cells only, and reads the certificate of the [providers' CA](certificates.md#the-providers-ca) |
| API server | what an aggregated API server needs of Kubernetes, and the Secret with its [certificate for consoles](certificates.md#centrals-certificate-for-consoles) |
| cells | the ClusterRole `<release>-cell`, bound once to the group `ectobase:cells`. It only lets their requests through to the ectobase apiserver, which then decides each one by cell and object. `<release>-cell-certificates` lets them, and the tokens of `cell-join.sh`, make and read requests for certificates |
| providers | the ClusterRoles `ectobase-volume-provider` and `ectobase-network-provider`. Each writes only what is [its own](providers.md#provider-identities) |

No component reads another Secret through the API, except a volume provider the pull Secrets in the
namespaces that you list for it. Kubeconfigs and certificates are mounted.

## What the parts of a cell have

In the Kubernetes that the cell runs in, only the cell agent has rights: it reads and updates the Secret
`ectobase-cell-central` and the ConfigMap `ectobase-central-trust`. The other components mount no token.

In the cell's own API each client is what its certificate says ([Certificates](cell.md#certificates)). The
cell agent, the scheduler and the controller manager each write only their part, and a computelet sees only
what is bound to its host. An administrator of the cell can do everything there, and nothing limits that.
