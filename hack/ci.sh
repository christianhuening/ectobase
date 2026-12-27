#!/usr/bin/env bash
# Copyright ectobase contributors
# SPDX-License-Identifier: Apache-2.0
#
# What CI runs, in groups. A group is one job of .github/workflows/ci.yml, and the same command
# runs it here:
#
#   hack/ci.sh list             the groups
#   hack/ci.sh run GROUP [I/N]  runs one; I/N is a part of the models
#   hack/ci.sh matrix SET...    the jobs of the sets, as JSON for the workflow
#
# It enters the dev shell by itself. A change is compared with BASE (origin/main). Logs go to
# CI_LOGS, or to a new temporary directory that a failed run names. The tests keep their data in
# memory, as etcd stalls on a slow disk: TMPDIR_ROOT (/dev/shm) needs some 2 GB.
set -euo pipefail
root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
BASE=${BASE:-origin/main}

# NAME SET MINUTES DESCRIPTION. The set says when CI runs it: lint also on a draft, pr on every
# ready pull request and on main, weekly once a week, models as models/tla/select.sh chooses. After
# the minutes the job is stopped.
groups='
lint             lint   30  linters, workflows, scripts, the list of the models
generated        pr     40  generated files, go.mod, go.sum and the vendor hash are current
nix              pr     60  the checks of the flake, all packages, each image starts
govulncheck      pr     20  known vulnerabilities that the Go code calls
unit             pr     45  every Go package that no other group names, and the module eri
lifecycle        pr     60  the lifecycle controllers
controllers      pr     60  the other controllers
hosts            pr     60  the host scheduler, and what watches the hosts
node             pr     60  the computelet, and a cell without central
cells            pr     60  central with a cell, the providers in a cell
simulator        pr     60  the simulator itself, without its scenarios
cell-1           pr     60  a cell: lifecycle, high availability, gates
cell-2           pr     60  a cell: live migration and drain
cell-3           pr     60  a cell: the rest
envtest-1        pr     60  the API: hosts, moves, migrations
envtest-2        pr     60  the API: the rest
sim-1            pr     60  scenarios in the usual environment, first quarter
sim-2            pr     60  second quarter
sim-3            pr     60  third quarter
sim-4            pr     60  last quarter
sim-address      pr     60  scenarios that fence by address, and those with four hosts
sim-default      pr     60  scenarios with the deployed timings, and those with three cells
vmtest           pr     30  the library for tests with several machines: VMs, and containers
nix-eri          weekly 40  the Nix build compiles the eri/ of the tree
kind-smoke       weekly 40  the chart in real clusters, central and a cell
cert-manager-smoke weekly 40  a real cert-manager issues, renews and re-keys the certificates of a cell
models-changed   models 20  the models that the change since BASE touches
models-full      models 75  all models
models-mutations models 45  models with one check dropped each: every property must fail
'
row() { awk -v g="$1" '$1 == g' <<<"$groups"; }

# Packages with a group of their own. All others, new ones too, are in unit.
lifecycle=(./internal/controllers/lifecycle)
controllers=(./internal/controllers/lifecycle/stale ./internal/controllers/instance ./internal/controllers/instance/stale ./internal/controllers/cell)
hosts=(./internal/hostscheduler ./internal/hostwatch)
node=(./pkg/computelet ./test/autonomy)
cells=(./test/centralcell ./test/cellprovider)
simulator=(./pkg/sim ./pkg/sim/scenarios ./cmd/ectoctl-sim ./test/ectoctl)
split=(./test/cell ./test/envtest ./pkg/simtest)
# The spec files of the first parts of ./test/cell and ./test/envtest. The last part has all others.
cell_1="lifecycle ha gate"
cell_2="lifecycle_live lifecycle_drain lifecycle_projection"
envtest_1="matrix hostfencing cellsplit handover contended release cellloss"
# Scenarios that run once more where the storage fences by address.
by_address="host-loss source-cell-lost new-host-lost cell-loss"

say() { echo ">> $*" >&2; }
warn() { if [ -n "${GITHUB_ACTIONS:-}" ]; then echo "::warning title=$1::$2"; else say "$1: $2"; fi; }

# matrix prints {"include": [{name, args, minutes}]}.
matrix() {
  local set name kind minutes n i time
  for set in "$@"; do
    [[ " $(awk '{ print $1, $2 }' <<<"$groups" | tr '\n' ' ') " == *" $set "* ]] || { say "$set is no group and no set of hack/ci.sh"; return 2; }
  done
  for set in "$@"; do
    while read -r name kind minutes _; do
      [ -n "$name" ] || continue
      if [ "$kind" = models ] && [ "$set" = "$name" ]; then
        # A long configuration has a part of its own, and the time it needs with a reserve.
        n=$(models "$name" | models/tla/select.sh shards "$minutes")
        for ((i = 1; i <= n; i++)); do
          time=$(models "$name" | models/tla/select.sh shard "$i/$n" | models/tla/select.sh minutes)
          echo "$name-$i $((time * 3 / 2 + 20 < 350 ? time * 3 / 2 + 20 : 350)) $name $i/$n"
        done
      elif [ "$kind" != models ] && [[ $set == "$kind" || $set == "$name" ]]; then
        echo "$name $minutes $name"
      fi
    done <<<"$groups"
  done | jq -Rnc '{include: [inputs | split(" ") | {name: .[0], minutes: (.[1] | tonumber), args: (.[2:] | join(" "))}]}'
}
models() {
  case $1 in
    models-changed) models/tla/select.sh changed "$BASE" ;;
    models-full) models/tla/select.sh list full ;;
    models-mutations) models/tla/select.sh list mutations ;;
  esac
}

# suite FLAGS... -- PACKAGES... [-- TEST FLAGS...] runs go test. A package that fails runs once
# more, and one that passes then is reported as flaky: a warning here, an issue on main.
suites=0
suite() {
  local flags=() packages=() binary=() log again
  while [ "$1" != -- ]; do flags+=("$1"); shift; done; shift
  while [ $# -gt 0 ] && [ "$1" != -- ]; do packages+=("$1"); shift; done
  [ $# = 0 ] || { shift; binary=("$@"); }
  suites=$((suites + 1)); log=$logs/$group-$suites.log
  gotest "$log" && return
  mapfile -t again < <(grep -aE '^FAIL[[:space:]]+[^[:space:]]+' "$log" | grep -avE '\[(build|setup) failed\]' | awk '{print $2}' | sort -u)
  if [ ${#again[@]} = 0 ] || grep -aqE '^FAIL.*\[(build|setup) failed\]' "$log"; then return 1; fi
  say "failed, once more: ${again[*]}"
  packages=("${again[@]}")
  gotest "${log%.log}-again.log" || return 1
  { echo "### $group passed only when run again"; echo; grep -aE '^[[:space:]]*--- FAIL|^[[:space:]]*\[(FAILED|TIMEDOUT|PANICKED)\] in|^panic|^FAIL' "$log" | sort -u | head -40 | sed 's/^/    /'; echo; } >> "$logs/flaky.md"
  warn "Flaky" "$group: ${again[*]} passed only when run again"
}
gotest() {
  local rc
  say "go test ${flags[*]} ${packages[*]} ${binary[*]}"
  set +e # the result is that of go test, not of the filters
  go test -count=1 -v "${flags[@]}" "${packages[@]}" "${binary[@]}" 2>&1 | sed -u 's/\x1b\[[0-9;]*m//g' | tee "$1" |
    grep --line-buffered -aE '^(ok|FAIL|panic|Ran )|^[[:space:]]*--- (FAIL|SKIP)|\[(FAILED|TIMEDOUT|PANICKED)\]|DATA RACE|\.go:[0-9]+:[0-9]+:'
  rc=${PIPESTATUS[0]}
  set -e
  return "$rc"
}

# files DIRECTORY NAME... prints the names as one pattern for ginkgo, and fails for one that is gone.
files() {
  local dir=$1 f; shift
  for f in "$@"; do [ -e "$dir/${f}_test.go" ] || { say "$dir/${f}_test.go, named in hack/ci.sh, does not exist"; return 1; }; done
  echo "/($(tr ' ' '|' <<<"$*"))_test\.go"
}

# scenarios FLAGS... -- NAME... runs them in one environment. One that could not be judged
# (INCONCLUSIVE, as on a slow machine) is repeated up to twice. A FAIL never is.
scenarios() {
  local flags=() left i json failed=0
  while [ "$1" != -- ]; do flags+=("$1"); shift; done; shift
  left=("$@"); [ ${#left[@]} -gt 0 ] || { say "no scenario for ${flags[*]}"; return 1; }
  for i in 1 2 3; do
    suites=$((suites + 1)); json=$logs/$group-$suites.json
    say "ectoctl-sim run ${flags[*]} ${left[*]}"
    ECTOBASE_SIM_LOGS=$logs/$group-$suites "$sim" run --output=json "${flags[@]}" "${left[@]}" > "$json" || true
    jq -e '.results | length > 0' "$json" > /dev/null || { say "the simulator gave no result"; return 1; }
    jq -r '.results[] | [.outcome, .scenario, (.reason // "")[0:400]] | @tsv' "$json"
    # A scenario that was asked for and has no result, or was skipped, has failed.
    printf '%s\n' "${left[@]}" | jq -Rn --slurpfile r "$json" -e '[inputs] - [$r[0].results[] | select(.outcome == "PASS" or .outcome == "INCONCLUSIVE") | .scenario] == []' > /dev/null || failed=1
    mapfile -t left < <(jq -r '.results[] | select(.outcome == "INCONCLUSIVE") | .scenario' "$json")
    [ ${#left[@]} -gt 0 ] || break
    warn "Inconclusive" "$group: ${left[*]}"
    printf '### %s: INCONCLUSIVE at first: %s\n\n' "$group" "${left[*]}" >> "$logs/flaky.md"
  done
  return $((failed || ${#left[@]} > 0))
}
# needing NEED prints the scenarios with that need, usual the ones without a need of its own
# environment, a new kind of need too: they fail as skipped then.
own='default-timings|three-cells|four-hosts|block-by-address'
needs() { "$sim" run --list | awk '/^[a-z]/ { name = $1; next } $1 == "needs" { $1 = ""; gsub(/[ ,]+/, " "); print name $0 }'; }
needing() { needs | grep -E " $1( |\$)" | cut -d' ' -f1; }
usual() { needs | grep -vE " ($own)( |\$)" | cut -d' ' -f1 | awk -v i="$1" -v n="$2" 'NR % n == i % n'; }

run_lint() {
  local scripts
  make vet lint
  # On main the commits of the push itself are there to stay.
  if [ "${GITHUB_REF:-}" = refs/heads/main ]; then hack/eri-version.sh known HEAD; else hack/eri-version.sh known "$BASE"; fi
  models/tla/select.sh check
  mapfile -t scripts < <(git ls-files --cached --others --exclude-standard '*.sh')
  tool shellcheck shellcheck "${scripts[@]}"
  # actionlint runs shellcheck on the scripts in the workflows.
  tool "actionlint shellcheck" actionlint
  tool zizmor zizmor --offline --no-progress .github
  tool renovate renovate-config-validator --strict --no-global .github/renovate.json5
  .github/scripts/test.sh
}
# tool PACKAGES COMMAND... runs a command with packages of the flake's nixpkgs.
tool() {
  local packages=() p; for p in $1; do packages+=("nixpkgs#$p"); done; shift
  nix shell --inputs-from "$root" "${packages[@]}" --command "$@"
}

run_generated() {
  local before; before=$(git status --porcelain; git diff | sha256sum)
  make generate tidy vendor-hash
  [ "$before" = "$(git status --porcelain; git diff | sha256sum)" ] && return
  say "these files were not current: run make generate tidy vendor-hash and commit them"
  git status --porcelain
  git --no-pager diff --stat
  return 1
}

run_nix() {
  local targets images
  targets=$(nix eval --json .#checks.x86_64-linux --apply builtins.attrNames | jq -r '.[] | select(startswith("vm-") | not) | ".#checks.x86_64-linux." + .')
  targets+=" "$(nix eval --json .#packages.x86_64-linux --apply builtins.attrNames | jq -r '.[] | ".#" + .')
  # shellcheck disable=SC2086 # one argument each
  nix build --no-link --keep-going --print-build-logs $targets
  # The flake and the Makefile name the same images.
  images=$(nix eval --json .#packages.x86_64-linux --apply builtins.attrNames | jq -r '.[] | select(startswith("image-")) | ltrimstr("image-")')
  diff <(sort <<<"$images") <(sed -n 's/^IMAGES := //p' Makefile | tr ' ' '\n' | sort) || { say "IMAGES of the Makefile and the flake's images differ"; return 1; }
  make test-images
}

run_vmtest() {
  local machines failed=0
  for machines in vms containers; do VMTEST_MACHINES=$machines make test-vmtest || failed=1; done
  return $failed
}

run_govulncheck() {
  local failed=0 m
  for m in . eri; do
    say "govulncheck $m"
    (cd "$m" && tool "govulncheck" govulncheck ./...) || failed=1
  done
  return $failed
}

run_unit() {
  local all named rest failed=0
  all=$(go list -f '{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}' ./...)
  named=$(go list "${lifecycle[@]}" "${controllers[@]}" "${hosts[@]}" "${node[@]}" "${cells[@]}" "${simulator[@]}" "${split[@]}")
  mapfile -t rest < <(grep -vxFf <(echo "$named") <<<"$all")
  suite -p 4 -timeout 20m -- "${rest[@]}" || failed=1
  (cd eri && suite -timeout 10m -- ./...) || failed=1
  return $failed
}
run_lifecycle() { suite -timeout 50m -- "${lifecycle[@]}"; }
run_controllers() { suite -p 1 -timeout 40m -- "${controllers[@]}"; }
run_hosts() { suite -p 1 -timeout 40m -- "${hosts[@]}"; }
run_node() { suite -p 1 -timeout 40m -- "${node[@]}"; }
run_cells() { suite -p 1 -timeout 40m -- "${cells[@]}"; }
run_simulator() {
  local failed=0
  # They wait more than they compute.
  suite -p 2 -timeout 40m -- "${simulator[@]}" || failed=1
  # The scenarios of TestRun have groups of their own; its fixtures run here. TestRun fails when it
  # is filtered, so the subtest's own result counts.
  suite -run '^Test[^R]' -timeout 20m -- ./pkg/simtest || failed=1
  say "the fixtures of pkg/simtest"
  go test -count=1 -v -run '^TestRun$/^fixtures$' -timeout 20m ./pkg/simtest > "$logs/$group-fixtures.log" 2>&1 || true
  grep -aE -- '--- (PASS|FAIL): TestRun/fixtures' "$logs/$group-fixtures.log" || true
  grep -aq -- '--- PASS: TestRun/fixtures' "$logs/$group-fixtures.log" || failed=1
  return $failed
}
# shellcheck disable=SC2086 # the names of files are words
{
  run_cell_1() { local f; f=$(files test/cell $cell_1); suite -timeout 50m -- ./test/cell -- "-ginkgo.focus-file=$f"; }
  run_cell_2() { local f; f=$(files test/cell $cell_2); suite -timeout 50m -- ./test/cell -- "-ginkgo.focus-file=$f"; }
  run_cell_3() { local f; f=$(files test/cell $cell_1 $cell_2); suite -timeout 50m -- ./test/cell -- "-ginkgo.skip-file=$f"; }
  run_envtest_1() { local f; f=$(files test/envtest $envtest_1); suite -timeout 50m -- ./test/envtest -- "-ginkgo.focus-file=$f"; }
  run_envtest_2() { local f; f=$(files test/envtest $envtest_1); suite -timeout 50m -- ./test/envtest -- "-ginkgo.skip-file=$f"; }
}
run_sim() { mapfile -t names < <(usual "$1" 4); scenarios -- "${names[@]}"; }
run_sim_address() {
  local failed=0
  # shellcheck disable=SC2046,SC2086 # one argument each
  scenarios --block-by-address -- $(needing block-by-address) $by_address || failed=1
  # shellcheck disable=SC2046
  scenarios --cells=1 --hosts=4 -- $(needing four-hosts) || failed=1
  return $failed
}
run_sim_default() {
  local failed=0
  # shellcheck disable=SC2046
  scenarios --timings=default -- $(needing default-timings) || failed=1
  # shellcheck disable=SC2046
  scenarios --cells=3 --hosts=1 -- $(needing three-cells) || failed=1
  return $failed
}
run_models() {
  local chosen; chosen=$(models "$group")
  [ -n "$part" ] && chosen=$(models/tla/select.sh shard "$part" <<<"$chosen")
  [ -n "$chosen" ] || { say "no model is touched by the change since $BASE"; return 0; }
  models/tla/check.sh - <<<"$chosen"
}

run() {
  group=$1 part=${2:-}
  [ -n "$(row "$group")" ] || { say "$group is no group: hack/ci.sh list"; exit 2; }
  if [ "${ECTOBASE_CI_SHELL:-}" != "$root" ]; then
    local shell=.; [[ $group != models-* ]] || shell=.#models
    ECTOBASE_CI_SHELL=$root exec nix shell --inputs-from "$root" nixpkgs#jq --command nix develop "$shell" --command "$0" run "$@"
  fi
  export GOWORK=off
  tmp=$(mktemp -d -p "${TMPDIR_ROOT:-/dev/shm}" ci.XXXX)
  trap 'chmod -R u+w "$tmp" 2>/dev/null; rm -rf "$tmp"' EXIT
  logs=${CI_LOGS:-$(mktemp -d -t ectobase-ci.XXXX)}; mkdir -p "$logs"; logs=$(cd "$logs" && pwd)
  case $group in
    unit | lifecycle | controllers | hosts | node | cells | simulator | cell-* | envtest-*)
      KUBEBUILDER_ASSETS=$(go run sigs.k8s.io/controller-runtime/tools/setup-envtest use "$(sed -n 's/^ENVTEST_K8S_VERSION ?= //p' Makefile)" --bin-dir "$root/bin" -p path)
      export KUBEBUILDER_ASSETS
      ;;
    sim-*) sim=$tmp/ectoctl-sim; go build -o "$sim" ./cmd/ectoctl-sim ;;
  esac
  local rc=0
  # The function runs outside of a condition, so that set -e holds in it.
  set +e
  case $group in
    sim-[1-9]) (set -e; TMPDIR=$tmp run_sim "${group#sim-}") ;;
    models-*) (set -e; TMPDIR=$tmp run_models) ;;
    nix-eri) (set -e; make test-nix-eri) ;;
    *-smoke) (set -e; make "$group" 2>&1 | tee "$logs/$group.log") ;;
    nix | lint | generated | govulncheck | vmtest) (set -e; "run_$group") ;;
    *) (set -e; export TMPDIR=$tmp; "run_${group//-/_}") ;;
  esac
  rc=$?
  set -e
  if [ $rc = 0 ]; then say "$group passed"; else say "$group FAILED, logs in $logs"; fi
  exit $rc
}

case ${1:-} in
  list) awk 'NF { name = $1; sub(/^[^ ]+ +[^ ]+ +[0-9]+ +/, ""); printf "%-19s %s\n", name, $0 }' <<<"$groups" ;;
  matrix) shift; matrix "$@" ;;
  run) shift; [ $# -gt 0 ] || { say "which group? hack/ci.sh list"; exit 2; }; run "$@" ;;
  *) sed -n '5,/^set /{/^set /d;s/^# \{0,1\}//;p}' "$0" >&2; exit 2 ;;
esac
