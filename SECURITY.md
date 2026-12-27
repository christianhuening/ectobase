# Security policy

**ectobase is a prototype and not ready for production.** Do not run it where a vulnerability would hurt you: with data that you cannot lose, or with users that you do not trust. Its APIs and its security model can still change with any release.

## Supported versions

Only the latest release and `main` get fixes.

## Report a vulnerability

Report it privately, with [GitHub's form](https://github.com/ectobase/ectobase/security/advisories/new). Only the maintainers see it. Never use a public issue, pull request or discussion.

A useful report names the release or commit, the component, the steps to reproduce it, and what an attacker gains and from where: as a user of the API, from a VM, from the network, or from a host.

The project has one maintainer, who answers within 7 days as a rule and says within 14 days whether it is a vulnerability in ectobase. A fix comes in a new release with a public advisory, which names you unless you do not want that. There is no bounty.

## What counts

- The code, the chart and the images of this repository are in scope. The providers have repositories of their own: report there.
- Hosts and central are trusted. That someone who controls a host or central can harm it is known, and no vulnerability by itself. A way from a VM or from a user of the API to a host, to central or to another tenant is one.
- A vulnerability in Kubernetes, etcd or a Go module belongs to that project. Tell us too if ectobase makes it worse or can avoid it.

## Verify a release

The images and the chart are signed, and GitHub has attestations of how they were built. The notes of each release have the commands. [Release](https://ectobase.dev/contribute/releasing/) says what is signed.
