---
title: "Trust and security"
description: "Who is trusted with what, and what each identity can do"
---

# Trust and security

This page says what each part of an installation may do, what limits it, and how much harm it can do if
somebody takes it over. Read it before you give out roles or certificates, and before you decide where a
cell's keys are kept. How to make and renew certificates is in [Certificates](../operate/certificates.md).

## How the parts prove who they are

| From | To | By |
|---|---|---|
| people and your platform | central's API server, through the kube-apiserver | the authentication of that Kubernetes, and its RBAC |
| a provider's controller | central's API server | the ServiceAccount that an operator registered for it, by name and UID |
| a cell's agent | central's API server | a certificate for this cell and this registration of it |
| computelets, a cell's controllers, administrators | the cell-apiserver | certificates of the cell's own CA |
| a provider's controller | each cell-apiserver | a certificate of the providers' CA |
| central's API server, for the [console](topology.md#the-console) alone | each cell-apiserver | a certificate of the providers' CA |
| the cell-apiserver, for the console alone | the computelet of a host | its own serving certificate, of the cell's CA. The host proves its name with its certificate |
| a host's volume plugin | the storage provider, by a signed statement that it let go of a volume | a key that the cell's CA certified for that host |

All of these connections use TLS. Each cell has a CA of its own, so a
certificate of one cell is worth nothing in another. The cell-apiserver decides by itself what a certificate
may do, and asks no Kubernetes.

## Who is trusted with what

Each part has its own identity and can do no more than its row says. What it is trusted with, it can also do
wrong: a part that somebody has taken over can do everything in its second column.

| Part | It is trusted with | What limits it |
|---|---|---|
| **Operator** of central or of a cell | everything there. When an operator confirms that a lost host or cell cannot write any more, that is believed: if it is wrong and the provider cannot cut off by itself, two VMs can write to one disk. The same goes for an operator who [forces the end of a Fence](../operate/fences.md#forcing-the-end-of-a-fence) | In central, Kubernetes' RBAC. Only an operator may order `recover`, or force the end of a Fence: each takes the verb `recover`, on `machines` or on `fences`, which a tenant's role must not have. `verbs: ["*"]` contains it ([RBAC](../operate/rbac.md)). In a cell nothing limits an administrator. The word that a whole cell is out, and its readmission, take the verb `confirm-exclusion` on `computecells` |
| **Key of a cell's CA** | everything in that cell. Whoever holds it can issue the certificate of any host, controller or administrator there, and one with which to state that a host let go of a volume, so that two VMs can write to one disk | only where it is kept. A stolen key means a new CA for the cell. It issues no provider: the cell takes those from the providers' CA alone |
| **Key of the providers' CA**, in central | everything a provider can do in any cell, and every console. Whoever holds it can say there that an old run was cut off when it was not | only where it is kept. A cell takes nothing but providers, and central for consoles, from this CA. A stolen key means a [new CA](../operate/certificates.md#a-new-key-for-the-providers-ca), which central hands to every cell |
| **Join token of a cell** | as much as the cell in central: whoever holds it can get a certificate of the cell there | it can request that certificate and nothing else, for one hour. `revoked` or a higher `credentialGeneration` on the ComputeCell takes the rights of every certificate that was got with it |
| **Central** | what should exist, and where. It alone decides that a cell is lost, by the cell's heartbeat, and only an operator can take that back. It opens the consoles of all VMs, in each cell that has them switched on | the provider: it refuses an epoch that has ended, whoever asks. In a cell, central's identity can open consoles and nothing else |
| **Cell**, with its agent | its own hosts and VMs with their consoles, and what it reports of them | it sees only what central assigned to it. It writes only the status fields that are its own, its hold on central's grants, what its hosts stated when they let go of a volume, and the renewals of its heartbeat Lease. An admission policy of the chart keeps it from the marks that central makes on that Lease. None of its writes may make an object of central's larger than 512 KiB, so that central always has room for what it writes there itself. Providers accept its calls only within the range of epochs that central lent it |
| **Host**, with its computelet, plugins and VM processes | the VMs that run on it: their memory, their disks, their traffic, and the credentials for these. It also reports its own size and state, so it can attract more VMs | it sees only the instances and grants bound to it, and writes only its own reports. No other host's binding can be used with its identity |
| **Provider** | its backend, and the answer whether something may be used again | in central it writes only the status of its own registration, Volumes and grants, its part of the reports and Fences, and the labels of its VolumePool, never a spec. Within the status of its own objects it can write any field ([Provider identities](../operate/providers.md#provider-identities)). It can read every grant of its kind there, but none of them has a credential: those are in the cells, where it reads only its own grants. Its certificate for the cells is [taken back](../operate/certificates.md#taking-back-a-providers-certificate) in each cell |
| **Tenant**, for whom the layer in front acts | the Machines, Volumes and networks of its namespaces | no reference of a Machine or Volume leaves its namespace, and RBAC and admission in central. Its role must not contain `runtime.ectobase.dev`: what is there is the platform's own record. It must also leave out `machines/status` and `volumes/status`: the controllers trust what is there, such as the epoch of a Machine. A status that is sent with a create is dropped. It reaches no cell and no host |
| **Layer in front** | what every tenant that it acts for can do | the roles that it has in central ([Customers](topology.md#customers-are-in-front-of-ectobase)) |
| **Guest** | nothing | the machine runtime and the network of its host |

## What follows from that

- **A host is trusted with the VMs on it, and its word counts.** When it says that a VM has stopped and its writes
  are done, the volume goes to the next host. Every platform that runs VMs trusts its hosts in this way, and root on
  a host can read the VMs' memory in any case. A host that is taken over can therefore harm its own VMs. How far it
  can disturb others on the network is up to the network provider, whose guide has to say so ([evpn](https://evpn.ectobase.dev/how-it-works/security/#compromised-host)).
- **A lost host is not asked.** Its VMs start elsewhere only once each storage provider has cut the old run off for
  good. A provider that cannot do that says so, and an operator has to confirm that the host is out. At the network
  there is no such way out: a network provider that cannot cut off a lost host is refused. When a whole cell is
  lost, the operator's word stands in for the cut at the network.
- **Only the certificates of hosts and providers can be [retired in a cell](../operate/hosts.md#retire-a-certificate).** One of an
  administrator, the cell agent or a controller that was stolen works until it expires, or until the cell gets a new CA. So
  issue them for a short time.
- **A provider can stop work on a host by refusing it.** If it reports a host as not ready, no VM that needs this
  provider is placed there. If its plugin refuses, none starts there. VMs that run are not touched. This is wanted,
  as the provider alone knows whether its backend is safe to use, but it means that a faulty provider can bring all
  new work to a halt ([Provider readiness and placement](../operate/providers.md#provider-readiness-and-placement)).
- **The name of a host's generation is no secret, but nobody should be able to guess it.** Whoever may order a Fence
  and knows the name of a generation can have it ended, and that host then gets nothing done under it any more. The
  name has a random part, and whoever may order a Fence can do worse. This risk is accepted.
- **The target cell of a live move is believed once the guest was ordered there.** Before that, and after the guest
  stayed where it was, its word that it has the Machine changes nothing. Once the order is out, a cell that lies can
  have the Machine without its memory, so that it starts anew from its disks there. It still gets no disk that
  another cell writes to, as the provider decides that.
- **Time gives nobody the right to write.** That a host was silent for too long only starts its recovery. Who gets
  the disk next is the provider's answer, never a clock's.

## Who can open a console

A console shows what the VM prints, which can be a secret, and takes input as a keyboard does. If somebody is
logged in there, whoever opens it next has that login.

| Who | Which consoles |
|---|---|
| a user in central with `get` and `create` on `machines/console` | those of the namespaces that the role is for. The right to read Machines is not enough |
| an administrator of a cell | all in that cell, also while central is away |
| whoever takes over central's API server or its controller manager | all, in every cell that has them switched on |
| whoever may read Secrets in `ectobase-providers` | the same, as the certificate and its key are there |
| a cell's controllers, a host, a provider | none, by the cell's API. A host has the VMs that run on it in any case |

Each opening is one line in the log of the API server: who, which VM, when, and how it ended. What was typed or
shown is in no log. A session lasts one hour at most, and then the rights are looked at again.

## What to look after

- **Keep the keys of the CAs**, above all the providers' CA, where few can read Secrets.
- **Give nobody the right to read Secrets in `ectobase-providers`**, no provider either. Whoever has it can be every
  provider in every cell, and open every console. If a provider has to read Secrets of customers, give it that right in
  single namespaces of theirs.
- **Treat the etcd of a cell and its backups as secrets.** They hold the credentials of the volumes that are in use.
  Central's has none of these.
- **Keep the token that joins a cell** as you would keep the cell's certificate, for the hour that it is valid.
- **Give tenants roles by name**, never with `verbs: ["*"]` or on the group `runtime.ectobase.dev`.
