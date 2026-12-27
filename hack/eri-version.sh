#!/usr/bin/env bash
# Copyright ectobase contributors
# SPDX-License-Identifier: Apache-2.0
#
# hack/eri-version.sh set|check|known REF: the version of eri that go.mod
# requires. Inside this repository a replace points eri at ./eri. A module that
# depends on core does not see that replace and gets the version required here,
# so it must name a commit whose eri/ is the one in HEAD.
#   set        requires the last commit that changed eri/ (commit that first)
#   check      fails unless the required commit is in HEAD's history and has
#              HEAD's eri/ (needs the full history)
#   known REF  fails unless the required commit is in REF's history: a commit
#              of a branch is gone once a squash merge has made another of it
#
# A pull request that changes eri/ leaves go.mod alone (known). After its merge
# the workflow eri-version moves go.mod on main (set), and no release is made
# before that (check).
set -euo pipefail

module=github.com/ectobase/ectobase/eri
usage() {
  echo "usage: hack/eri-version.sh set|check|known REF" >&2
  exit 2
}
# required sets version and commit to what HEAD's go.mod requires.
required() {
  version=$(git show HEAD:go.mod | awk -v m="$module" '$1 == m && $2 ~ /^v/ { print $2 }')
  commit=${version##*-}
}
case ${1:-} in
set)
  if [ -n "$(git status --porcelain -- eri)" ]; then
    echo "eri/ has uncommitted changes: commit them first" >&2
    exit 1
  fi
  version=$(TZ=UTC git log -1 --abbrev=12 --date=format-local:%Y%m%d%H%M%S --format=v0.0.0-%cd-%h -- eri)
  go mod edit -require="$module@$version"
  echo "go.mod requires $module $version"
  ;;
check)
  required
  if ! git merge-base --is-ancestor "$commit" HEAD 2>/dev/null; then
    echo "go.mod requires $module $version, which is not in HEAD's history: run make eri-version" >&2
    exit 1
  fi
  if [ "$(git rev-parse "$commit:eri")" != "$(git rev-parse HEAD:eri)" ]; then
    echo "eri/ changed since $module $version, which go.mod requires: run make eri-version" >&2
    exit 1
  fi
  echo "go.mod requires HEAD's eri/ ($version)"
  ;;
known)
  ref=${2:-}
  [ -n "$ref" ] || usage
  required
  if ! git merge-base --is-ancestor "$commit" "$ref" 2>/dev/null; then
    echo "go.mod requires $module $version, which is not in the history of $ref: leave that line as it is on main, a workflow moves it after the merge" >&2
    exit 1
  fi
  echo "go.mod requires an eri/ of $ref ($version)"
  ;;
*) usage ;;
esac
