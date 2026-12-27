# Contributing to ectobase

ectobase is a prototype, and its design is still open to argument. Bug reports, questions and pull requests are welcome. For a larger change, open an issue first.

The [Contribute](https://ectobase.dev/contribute/) pages have the details. This is the short version.

## Set up

You need Linux on x86-64 and [Nix](https://nixos.org/download/) with flakes. The development shell has every tool:

```sh
git clone https://github.com/ectobase/ectobase
cd ectobase
nix develop
make build lint
```

## Test

```sh
go test ./internal/fence/...    # one package
make ci                         # lists what CI runs
make ci GROUP=unit              # runs one group of it
```

[Testing](https://ectobase.dev/contribute/testing/) says which test a change needs. A change has its tests, the docs it affects and the files that are generated from it. A change of a protocol that `models/tla` describes changes the model too.

## Commit

The title of a pull request is a [Conventional Commit](https://www.conventionalcommits.org/), such as `fix(computelet): keep the journal of a stopped VM`. The squash merge makes it the subject of the one commit on `main`, and the changelog comes from it.

Sign off every commit with `git commit -s`. With it you certify the [Developer Certificate of Origin](https://developercertificate.org/): you wrote the change or may submit it under the project's licence. The sign-off names the author of the commit and is its only trailer, so leave out `Co-Authored-By` and the like. `git rebase --signoff origin/main` signs off a whole branch.

Sign every commit with a GPG or SSH key that your GitHub account has as a signing key. `main` takes only commits that GitHub shows as verified. [Conventions](https://ectobase.dev/contribute/conventions/#signed-commits) has the settings.

You may write a change with the help of an AI tool. The person who signs it off answers for it: they have read and understood it, and they certify its origin like that of any other change.

## Open a pull request

Every change reaches `main` through a pull request. A draft runs only the linters. Mark it ready for review to run everything, which takes about half an hour. [Continuous integration](https://ectobase.dev/contribute/ci/) explains the jobs and the labels.

Report a vulnerability [privately](SECURITY.md), not in an issue.

## Licence

ectobase is licensed under the [Apache License 2.0](LICENSE), and so is every contribution.
