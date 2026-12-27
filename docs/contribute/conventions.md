---
title: "Conventions"
description: "The rules for code, comments, generated files and commits"
---

# Conventions

## Code

- ectobase is a prototype before its first stable release. A change replaces the old behaviour. It leaves no fallback and no migration beside it.
- An invariant is enforced where it is decided, by the store or by the component that owns it. A short time window or a check afterwards is no replacement.
- A controller lists with a selector or an index, never everything. [Read objects in a controller](controllers.md) has the rules.
- An object that waits says so in its status, with a reason and a message that name what it waits for.
- Core knows no provider by name. What a provider can do is in its registration.
- `gofmt` and `golangci-lint` decide about style: `make fmt lint`.
- A new file starts with the two lines of `hack/boilerplate.go.txt`.

## Words

- `central` is the control plane that customers use, and a `cell` is a control plane with its hosts. There is no "region".
- Comments and docs are short and in the present tense. A comment says why, not what the next line does.
- Nothing in the repository names a plan, a task or a milestone.

## Generated files

They are in the repository, and the group `generated` fails when they are old.

| Source | Command | Generated |
|---|---|---|
| `api/`, `eri/proto/` | `make generate` | deep copies, conversions, defaults, clients, OpenAPI, the Go code of the protos |
| `go.mod`, `eri/go.mod` | `make tidy` | `go.sum` |
| `go.mod`, `go.sum` | `make vendor-hash` | `nix/vendor-hash` |
| `api/`, `eri/proto/`, the chart's `values.yaml` | `make docs-reference` | the pages of `docs/reference` (checked by the group `nix`) |
| the chart | `make chart-golden` | `deploy/helm/testdata` (checked by the group `nix`) |

## Commits { #commits }

A pull request becomes one commit on `main` (squash merge), and its title is the subject. The title is a [Conventional Commit](https://www.conventionalcommits.org/):

```text
fix(computelet): keep the journal of a stopped VM
feat(eri)!: a volume names its holder
```

| Type | For | In the changelog |
|---|---|---|
| `feat`, `fix`, `perf`, `revert`, `deps` | what a user of a release notices | yes |
| `docs`, `test`, `refactor`, `build`, `ci`, `style`, `chore` | everything else | no |

The scope is the component, such as `computelet`, `cell-agent`, `eri` or `chart`. `!` marks a breaking change. For more than one entry in the changelog, add this to the description of the pull request:

```text
BEGIN_COMMIT_OVERRIDE
fix(cell-agent): retry a refused report
feat(chart): set the resources of etcd
END_COMMIT_OVERRIDE
```

### Sign-off { #sign-off }

Sign off each commit with `git commit -s`. With it you certify the [Developer Certificate of Origin](https://developercertificate.org/): you wrote the change or may submit it under the Apache License 2.0. It has to name the author of the commit, and it is the only trailer: no `Co-Authored-By` and the like. To sign off the commits of a branch later:

```sh
git rebase --signoff origin/main
git push --force-with-lease
```

You may use an AI tool. You sign off the change, so you have read and understood it and answer for it, like for any other.

### Signed commits { #signed-commits }

`main` only takes commits whose signature GitHub can verify. With an SSH key that your GitHub account has as a signing key:

```sh
git config --global gpg.format ssh
git config --global user.signingkey ~/.ssh/id_ed25519.pub
git config --global commit.gpgsign true
```
