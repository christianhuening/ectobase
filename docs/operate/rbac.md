---
title: "Access rights"
description: "The roles that the chart installs, and who needs which"
---

# Access rights

In central, the controller manager gets the four ectobase API groups (all
verbs but an operator's: `confirm-exclusion` on Fences and ComputeCells,
`recover` on Fences and Machines), Leases, events (create, patch) and namespaces (get, list, watch);
it creates no namespaces. In `ectobase-cells`
it gets the rights to make each cell's objects ([Cells](central.md#cells)). It approves
requests for certificates of `kubernetes.io/kube-apiserver-client`, for the cells only.
The cells share the ClusterRole `<release>-cell`, bound once to
the group `ectobase:cells`
([Central requirements](central.md#central-requirements)): it holds the coarse
rights kube-apiserver checks before it proxies a request to the ectobase
apiserver, which then decides each request by cell and object. Its
rules equal `centralcell.ClusterRoleRules()`. `<release>-cell-certificates` lets
the cells and the bootstrap tokens of `cell-join.sh` make and read requests for
certificates.

Six annotations are an operator's word and take a verb of their own, beside the
right to edit the object. The chart gives the verbs to nobody; a cluster admin has
both:

| Verb | On | For |
|---|---|---|
| `confirm-exclusion` | `fences` in `runtime.ectobase.dev` | `runtime.ectobase.dev/host-exclusion-confirmed` ([Cells](central.md#cells)) |
| `confirm-exclusion` | `computecells` in `compute.ectobase.dev` | `compute.ectobase.dev/exclusion-confirmed` and `compute.ectobase.dev/readmit`, set, changed or removed: nothing runs in this [lost cell](lost-cell.md#a-lost-cell-confirming-exclusion-and-readmitting) any more, or it takes Machines again |
| `recover` | `fences` in `runtime.ectobase.dev` | `runtime.ectobase.dev/force-lift`, set, changed or removed: with it the deletion of a Fence lifts what stands, whatever the host does |
| `recover` | `machines` in `compute.ectobase.dev` | `compute.ectobase.dev/recover`, set or changed: it cuts a Machine's epoch off and starts the next one, whatever holds the recovery back |
| `recover` | `machines` in `compute.ectobase.dev` | `compute.ectobase.dev/reschedule`, set or changed: it gives a Machine [a new place](machines.md#a-new-place-for-machines), and cuts its host off if [too many hosts are lost](remove-host.md#many-hosts-lost-at-once) |

A tenant's role must list its verbs: `verbs: ["*"]` contains `recover` too. A
tenant may leave the annotations as they are, or remove them. Give a tenant nothing in
`runtime.ectobase.dev`: it is the platform's own record of where a Machine runs.

In a cell the chart grants two things, both to the broker: it reads and updates the
Secret `ectobase-cell-central` and the ConfigMap `ectobase-central-trust`. The
cell-apiserver authorizes its clients by their certificates (the broker as a cell controller, each
computelet as its host, restricted to what its bindings give it), and the
other components' ServiceAccounts mount no token. No component reads
any other Secret, but central's controller manager the certificate of the [providers'
CA](certificates.md#the-providers-ca): the kubeconfigs and certificates are mounted, not read
through the API. Narrower rules for the controller manager on the ectobase
groups are a follow-up.
