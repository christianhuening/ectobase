<p align="center"><img src="docs/assets/logo.svg" alt="ectobase" width="320"></p>

# ectobase

Provider-agnostic infrastructure for virtual machines: one Kubernetes-style API in front, cells that
run on their own behind it, and protocols that are model-checked before they are trusted with a disk.

**Documentation: [ectobase.dev](https://ectobase.dev)**

- **Bring your own hypervisor, storage and network.** Providers are separate programs behind one gRPC
  contract, ERI. Cloud Hypervisor, Ceph, disks on the hosts and EVPN are there already.
- **Cells work alone.** Each has its own API server, database and controllers, and starts, moves and
  recovers its VMs while central is away.
- **Checked before it is trusted.** TLA+ models of the protocols, a simulator that runs the real
  control planes through failures, a conformance suite for providers, and end-to-end tests with real
  VMs.

ectobase is a prototype. It runs end to end, but nobody runs it in production yet, and its APIs change
without a migration path. [What works and what does not](https://ectobase.dev/get-started/status/).

## Start here

| You want to | Read |
|---|---|
| see it run on your own computer | [Try it](https://ectobase.dev/get-started/try-it/) |
| understand it | [How ectobase works](https://ectobase.dev/how-it-works/) |
| install and run it | [Operate ectobase](https://ectobase.dev/operate/) |
| connect storage, a network or a hypervisor | [Build a provider](https://ectobase.dev/providers/) |
| change it | [Contribute](https://ectobase.dev/contribute/) |

## Build it

[Nix](https://nixos.org/download/) brings every tool:

```sh
nix develop
make build test lint
nix run .#docs-serve   # the documentation, while you edit it
```

## License

[Apache-2.0](LICENSE)
