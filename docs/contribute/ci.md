---
title: "Continuous integration"
description: "What runs on a pull request, on main and once a week, how to run it yourself, and what a red job means"
---

# Continuous integration

CI runs on GitHub's hosted runners, with 4 CPUs and 16 GB of memory. What it runs is in one script, `hack/ci.sh`, in groups. A group is one job there and one command here:

```sh
make ci                     # lists the groups
make ci GROUP=unit          # runs one, as CI does
```

The script enters the development shell by itself. It keeps the data of the tests in `/dev/shm`, because etcd stalls on a slow disk, and it names the directory of the logs when a group fails.

## When what runs

| When | What |
|---|---|
| A draft pull request | `lint` |
| A pull request that is ready, and each push to `main` | `lint`, all groups of the set `pr`, and the [models that the change touches](#models) |
| Once a week on `main` | the same, the groups of the set `weekly`, all models with their mutations, and the [end-to-end tests](#end-to-end-tests) |
| The label `models:full`, `models:mutations` or `e2e` on a pull request | that too |
| By hand: the workflow `ci`, with the names of groups or sets | those |

A group runs all it has, whatever the change touches. Only the models are chosen by the change, as they take hours.

Two checks are required for a merge. `result`, of the workflow `ci`, passes if every group passed. It fails on a draft, which is why a draft cannot be merged. `pull-request`, of the workflow `pr`, checks [what the pull request says](#the-pull-request). It is apart so that a new title does not run the tests again.

A branch does not have to be up to date with `main`. If two changes break only together, the run on `main` finds it. A failure on `main` opens an issue with the label `ci-failure`.

On `main`, a run that has started finishes. Of those that wait for a runner only the newest one stays, so a commit in between may have no run of its own.

## No test is left out

- `unit` runs every Go package that no other group names. A new package is in it without a change of the script.
- `sim-1` to `sim-4` run every scenario that `ectoctl-sim run --list` names, except those that need an environment of their own. A scenario that is skipped counts as failed.
- `test/cell` and `test/envtest` are split by files. The last part takes all files that the others do not name.
- `nix` builds all packages of the flake, and all checks but those named `vm-*`. These are [tests with several machines](vm-tests.md), with a group of their own.
- `models/tla/select.sh check`, in `lint`, fails for a configuration that is in no list, and for a module without an entry in `code-paths`.

A group that takes too long is split in `hack/ci.sh`. The workflow reads the groups from there and needs no change.

## Failures

A job that failed has its full logs as an artifact, `logs-<group>`.

A Go package that fails runs once more. If it passes then, the job is green, a warning names it, and on `main` an issue with the label `flaky` gets its failed tests. A flaky test is a bug. Please do not start a red job again until it passes.

A scenario that fails is not repeated. One that the simulator could not judge (`INCONCLUSIVE`, on a slow machine) is repeated up to twice, and reported like a flaky test.

## Models { #models }

The [protocol models](https://github.com/ectobase/ectobase/tree/main/models/tla) take more than eight hours of a runner, so a change runs only those it touches. `models/tla/select.sh changed` reads that from the commits:

| The change touches | What runs |
|---|---|
| a configuration (`.cfg`) | that configuration, and its mutations |
| a module (`.tla`) | all configurations and mutations of the module, and of those that extend it |
| code of a modelled protocol | the quick set and the mutations of its models |
| a line of the lists in `check.sh` | that line |
| how models are run: `check.sh`, `select.sh`, `flake.lock`, `hack/ci.sh`, the workflow | the quick set of all models |
| anything else | nothing |

`models/tla/code-paths` says which models describe which code. The longest path wins, so a new file belongs to the models of its directory. Change it in the pull request that moves or adds such code.

```sh
make ci GROUP=models-changed            # what your branch touches, compared with origin/main
BASE=HEAD^ make ci GROUP=models-changed # what the last commit touches
```

A pull request that needs more than 20 minutes of models gets several jobs. A change of the module `ReleaseRecord` takes the longest: one of its configurations runs for three hours.

Once a week all configurations run in 7 jobs and all mutations in 2. The parts come from the lists of `check.sh`, so a new configuration is in one of them. `models/tla/seconds` has the times of the long ones and only balances the parts. The configuration `ReleaseRecord` has a job of its own: it needs 3 hours and 2 minutes, and a job may take 6 hours.

## End-to-end tests { #end-to-end-tests }

The [end-to-end tests](https://e2e.ectobase.dev/tests/) start real VMs on Ceph and EVPN in a kind cluster. They run on a pull request with the label `e2e`, on the release pull request, and once a week. The job `e2e` checks that repository out beside this one and calls its `hack/ci.sh` with the directory of core.

They take one to two hours. A release needs them.

`ectobase-e2e` also runs all its tests each night with the newest `main` of core and the providers, if one of them has changed. If they fail, that repository has an [issue](https://github.com/ectobase/ectobase-e2e/issues?q=label%3Ae2e%3Anewest-main) with the list of the commits.

The job has no secrets and only reads the repository, so it is safe for a pull request from a fork. Do not move it to a self-hosted runner: code from a fork would run on that machine.

## Images of main { #images }

In core and in each provider, the workflow `images` builds all images on a push to `main` and pushes them to `ghcr.io/ectobase/<name>`. The tag is the short hash of the commit, as in the flake. The end-to-end tests pull them, and build only what is not there.

- It does not wait for `ci`. An image of a commit that fails can still be of use in a test.
- If several commits are pushed in a short time, only the last one gets images.
- They are not signed. Use [a release](releasing.md) for everything but a test.

Each Sunday the same workflow deletes those that are older than 30 days. The newest one stays, and so do releases and their signatures. `.github/scripts/old-images.sh` has the rule. By hand, with `list-old`, the workflow says what it would delete.

## Binary cache { #cache }

CI keeps what Nix builds in the cache of GitHub Actions, with [Hestia](https://github.com/Mic92/hestia). It needs no setup and no secret, and works alike in all repositories of ectobase:

- **Each group reads and writes it.** What `cache.nixos.org` has stays out of it.
- **A pull request reads what `main` built.** What it builds itself is only for that pull request, so it cannot change what `main` or a release gets.
- **Jobs that publish, or that hold a key, only read it.** They build what is not in it.
- **It has 10 GB for each repository**, together with the build cache of Go. `cache-gc.yml` deletes each day what no branch uses any more. GitHub deletes what nobody used for seven days. CI then builds it again.

The cache is for CI alone: your computer cannot read it.

## The pull request { #the-pull-request }

The workflow `pr` checks that

- the title is a [Conventional Commit](conventions.md#commits), because the squash merge makes it the subject of the commit on `main`,
- each commit has the sign-off of its author,
- a change of the ERI's protos that breaks a provider has a `!` in the title, such as `feat(eri)!: ...`,
- the release pull request is on the tip of `main` ([Release](releasing.md#release)).

## The version of eri { #eri }

`eri/` is a Go module of its own, and `go.mod` of core requires it by commit. A module that depends on core gets that version of `eri/`, so it must be the one of `main`. A pull request cannot name its own commit, because the squash merge makes another one.

So leave that line of `go.mod` alone when you change `eri/`. In this repository a `replace` points at `./eri` anyway. After the merge, the workflow `eri-version` opens a pull request that moves the line (`make eri-version`). `lint` checks that a pull request requires a commit that is on `main`, and no release is made while `main` requires an older `eri/`.

## Other workflows

| Workflow | What it does |
|---|---|
| `release` | [the release](releasing.md) |
| `images` | [the images of `main`](#images) |
| `cache-gc` | [keeps the cache small](#cache) |
| `renovate-fixup`, `update-flake` | [updates of dependencies](dependencies.md) |
| `labels` | creates the labels of `.github/labels.yml` |
| `scorecard` | [OpenSSF Scorecard](https://scorecard.dev), once a week and on `main` |

Every action is pinned by its commit. A workflow starts without permissions, and a job gets those it needs. The code of a pull request never runs with a secret or with the right to write.
