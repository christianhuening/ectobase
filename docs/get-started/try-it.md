---
title: "Try it"
description: "A small ectobase with two cells on your own computer, and a guide through it"
---

# Try it

The repository [ectobase-e2e](https://github.com/ectobase/ectobase-e2e) starts a whole ectobase on one
computer: central, two cells with three hosts, a small Ceph, an EVPN network and real VMs. It is the
environment of the end-to-end tests, so what you see is what they check. It loads kernel modules:
[what it changes on your computer](https://e2e.ectobase.dev/try/your-machine/).

## What you need

- Linux on x86_64 with KVM. Your user can read and write `/dev/kvm`.
- Docker as root (not rootless) on cgroup v2, and your user in the group `docker`. The environment
  uses privileged containers, so it has the rights of root on your computer.
- [Nix](https://nixos.org/download/) with flakes. It brings every other tool.
- About 40 GiB of free disk space and 9 GiB of free memory.

## Start it

```sh
git clone https://github.com/ectobase/ectobase-e2e
cd ectobase-e2e
nix develop
make demo-up
```

This takes about 10 minutes, and much longer the first time, as it also builds every image. It adds the
contexts `ectobase-demo` (central, now the current one), `ectobase-demo-cell-a` and `ectobase-demo-cell-b` to
your kubeconfig. Create a network and a VM:

```sh
kubectl apply -f examples/network.yaml
kubectl apply -f examples/web.yaml
ectoctl start web     # it is on already, so this waits until it runs
ectoctl status web
```

## Follow the guide

The guide is on the site of ectobase-e2e. It takes about an hour, and after the first VM you can take its
pages in any order:

- [Your first VM](https://e2e.ectobase.dev/try/first-vm/), its console and its power switch
- [Disks](https://e2e.ectobase.dev/try/disks/): keep, add, grow and lose one
- [Move a VM](https://e2e.ectobase.dev/try/move/), off and running, inside a cell and to another one
- [Maintenance](https://e2e.ectobase.dev/try/maintenance/): empty a host or a cell
- [Lose a host](https://e2e.ectobase.dev/try/lose-a-host/), and [lose a cell](https://e2e.ectobase.dev/try/lose-a-cell/)
- [Look inside](https://e2e.ectobase.dev/try/inside/): what is stored where, and why a VM waits

[Use ectoctl](ectoctl.md) has the commands of `ectoctl` by task. `make demo-down` removes everything again,
the contexts too.

## Without virtual machines

[The simulator](../providers/simulator.md) runs the real central and the real cells against simulated
hosts, disks and networks. It needs no KVM and no root, and is made for testing providers and
failures.
