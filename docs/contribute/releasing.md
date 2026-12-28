---
title: "Release"
description: "How a release is made, what it publishes, and what the repository needs for it"
---

# Release

A release is a tag `v<version>` with a GitHub release, the images and the chart. ectobase is a prototype: a release is a version to try, not one for production.

| What | Where |
|---|---|
| The images of all components | `ghcr.io/ectobase/<name>:v<version>`, x86-64 |
| The chart | `oci://ghcr.io/ectobase/charts/ectobase`, version `<version>` |

Each is signed by its digest with [cosign](https://docs.sigstore.dev/cosign/), without a key: the signature names the workflow `release.yml` on `main`. GitHub has an attestation of where each was built, and for an image one of its SBOM (SPDX). The notes of a release list the digests and the commands that verify them.

The chart uses the images of its release, and the official image of etcd. `deploy/helm/ectobase/Chart.yaml` keeps `0.1.0` and `dev`: the release sets both versions when it packages the chart. The version of the last release is in `version.txt`.

## The release pull request

On every push to `main`, [release-please](https://github.com/googleapis/release-please) opens or updates one draft pull request, `chore(main): release <version>`. It sets `version.txt` and writes `CHANGELOG.md` from the titles of the merged pull requests. Before 1.0, a `feat` or a breaking change raises the minor version, and a `fix` or `deps` the patch version. Without any of these there is no pull request.

## Release { #release }

1. Wait until nothing is about to merge, the workflow `release` of the last push to `main` has finished, and no pull request of the workflow `eri-version` is open.
2. In the release pull request, tick "main has settled" and mark it ready for review. CI runs everything, with the [end-to-end tests](ci.md#end-to-end-tests).
3. Merge it when `result` and `pull-request` have passed. Never use "Update branch" on it.

Each push to `main` rebuilds the pull request, clears the box and makes it a draft again. Then start at step 1. `pull-request` fails while the box is not ticked, while the pull request is not on the tip of `main`, or while `go.mod` requires an older `eri/`. `result` fails if the end-to-end tests did not run.

After the merge, release-please makes the tag and the GitHub release, and the same run publishes:

| Job | What it does |
|---|---|
| `plan` | checks the version, that the commit is on `main`, and that `go.mod` requires its `eri/` |
| `image <name>` | builds the image and its SBOM with Nix, pushes it, signs and attests it |
| `chart` | packages the chart once all images are there, pushes it, signs and attests it |
| `notes` | adds the digests and the commands to the release notes |
| `dispatch` | tells the providers and `ectobase-e2e`, right after the tag |

## What follows in the other repositories { #dispatch }

`dispatch` sends the event `upstream-release` with the tag.

| Repository | Then |
|---|---|
| each provider | its workflow `bump-core` opens a pull request that moves it to the commit of the release. A maintainer merges it and releases the provider |
| `ectobase-e2e` | its workflow `bump-inputs` tests the newest `main` of all repositories at once, instead of in the next night, and [moves its pins](https://e2e.ectobase.dev/contribute/#follow) if that passes |

If `dispatch` fails, start those workflows by hand, `bump-core` with the tag. A release that is published again tells nobody.

## If publishing fails

The tag exists then. Start the workflow `release` on `main` with that tag and without `dry-run`. It builds the commit of the tag, publishes everything again and replaces its section of the notes.

## Dry run

The workflow `release` with `dry-run`, the default, builds everything from any branch and publishes nothing. The images' digests are in the summary, the SBOMs and the chart are artifacts. The same steps on your machine:

```sh
.github/scripts/release.sh image ectobase-computelet v0.0.0 out/computelet
.github/scripts/release.sh chart v0.0.0 out/chart
```

## What the repository needs { #settings }

The release pull request comes from a GitHub App, because CI does not start for what a workflow does with its own token. While its secrets are missing, the workflow `release` ends with a notice, and `eri-version`, `renovate-fixup` and `update-flake` say what to do by hand. So do `bump-core` in the providers and `bump-inputs` in `ectobase-e2e`.

Every repository needs these settings, `ectobase-e2e` without the packages.

| Setting | Value |
|---|---|
| GitHub App | `ectobase-releaser`, without a webhook, installed on core, the five providers and `ectobase-e2e`. Repository permissions: contents, issues and pull requests, each read and write. `dispatch` fails if the App is missing in one of them |
| Secret `RELEASE_APP_ID` | the client ID of the App. Both secrets can be secrets of the organisation, for these seven repositories |
| Secret `RELEASE_APP_PRIVATE_KEY` | a private key of the App |
| `.github/renovate.json5` | `gitIgnoredAuthors` has the user ID of the App's bot. Another App has another one: `gh api '/users/<app>[bot]' --jq .id` |
| Actions, workflow permissions | read only. Each job asks for what it needs |
| Pull requests | squash merge only, with the title of the pull request and the commit messages as the text, so that `Signed-off-by` stays. Allow auto-merge. Delete branches after a merge |
| Ruleset of `main` | a pull request with the review of a code owner, the checks `result` and `pull-request`, signed commits, linear history, no force push |
| `ectobase-e2e` | auto-merge has to be allowed, and `result` and `pull-request` have to be required, or the pins do not move by themselves. The ruleset asks for the review of a code owner, but for 0 approvals: `flake.lock`, `go.mod` and `go.sum` have no owner there |
| Security | private vulnerability reporting, Dependabot alerts (not its pull requests), secret scanning |
| Apps | [Renovate](https://github.com/apps/renovate) |
| Packages, after the first run of `images` | look at each package of the [organisation](https://github.com/orgs/ectobase/packages), and make it public if it is private: *Package settings*, *Danger Zone*, *Change visibility*. Once for each package, and it cannot be undone. Until then, `ectobase-e2e` builds the image. The package of the chart comes with the first release |
| Organisation, *Settings*, *Packages* | members may create public packages |

If the App gets another name, change it in `.github/scripts/dco.sh`, `.github/scripts/release-pull-request.sh` and `.github/renovate.json5`.
