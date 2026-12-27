#!/usr/bin/env bash
# Tests the scripts that CI and the workflows depend on, with commits, titles and stand-ins made for
# it: dco.sh, pr-title.sh, release-notes.sh, old-images.sh, hack/eri-version.sh, hack/ci.sh and
# models/tla/select.sh. The CI group lint runs it.
set -euo pipefail

scripts=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$scripts/../.." && pwd)
failures=0

# expect pass|fail DESCRIPTION COMMAND... runs the command and counts a failure when the outcome is
# not the expected one.
expect() {
  local want=$1 what=$2 got
  shift 2
  if "$@" >/dev/null 2>&1; then got=pass; else got=fail; fi
  if [ "$got" = "$want" ]; then
    echo "ok: $what"
  else
    echo "FAIL: $what: wanted $want, got $got" >&2
    failures=$((failures + 1))
  fi
}

repo=$(mktemp -d)
trap 'rm -rf "$repo"' EXIT
cd "$repo"
git init -q -b main
git config user.name "Ada Lovelace"
git config user.email "ada@example.com"
git config commit.gpgsign false
git commit -q --allow-empty -m "chore: start"
base=$(git rev-parse HEAD)

# commit AUTHOR MESSAGE makes an empty commit. AUTHOR is "Name <email>".
commit() {
  git commit -q --allow-empty --author="$1" -m "$2"
  git rev-parse HEAD
}
# dco BASE HEAD runs dco.sh on the commits of BASE..HEAD.
dco() {
  bash "$scripts/dco.sh" "$1" "$2"
}

ada="Ada Lovelace <ada@example.com>"
renovate="renovate[bot] <29139614+renovate[bot]@users.noreply.github.com>"
bot="ectobase-releaser[bot] <12345+ectobase-releaser[bot]@users.noreply.github.com>"

signed=$(commit "$ada" "$(printf 'feat: a\n\nSigned-off-by: %s' "$ada")")
expect pass "a commit signed off by its author" dco "$base" "$signed"
expect pass "an empty range" dco "$signed" "$signed"

git reset -q --hard "$base"
unsigned=$(commit "$ada" "fix: b")
expect fail "a commit without a sign-off" dco "$base" "$unsigned"

git reset -q --hard "$base"
other=$(commit "$ada" "$(printf 'fix: c\n\nSigned-off-by: Charles Babbage <charles@example.com>')")
expect fail "a commit signed off by someone else" dco "$base" "$other"

git reset -q --hard "$base"
email=$(commit "$ada" "$(printf 'fix: d\n\nSigned-off-by: Ada Lovelace <ada@example.org>')")
expect fail "a sign-off with another email" dco "$base" "$email"

git reset -q --hard "$base"
name=$(commit "$ada" "$(printf 'fix: e\n\nSigned-off-by: A. Lovelace <ada@example.com>')")
expect fail "a sign-off with another name" dco "$base" "$name"

git reset -q --hard "$base"
body=$(commit "$ada" "$(printf 'fix: f\n\nSigned-off-by: %s\n\nA paragraph after it.' "$ada")")
expect fail "a sign-off in the body, not among the trailers" dco "$base" "$body"

git reset -q --hard "$base"
several=$(commit "$ada" "$(printf 'fix: g\n\nSigned-off-by: Charles Babbage <charles@example.com>\nSigned-off-by: %s' "$ada")")
expect pass "the author's sign-off among others" dco "$base" "$several"

git reset -q --hard "$base"
commit "$renovate" "build(deps): update a module" >/dev/null
fixup=$(commit "$bot" "build(deps): update the vendor hash")
expect pass "Renovate's and the App bot's commits without a sign-off" dco "$base" "$fixup"

git reset -q --hard "$base"
first=$(commit "$ada" "$(printf 'fix: h\n\nSigned-off-by: %s' "$ada")")
mixed=$(commit "$ada" "fix: i")
commit "$ada" "$(printf 'fix: j\n\nSigned-off-by: %s' "$ada")" >/dev/null
expect fail "one unsigned commit among signed ones" dco "$base" HEAD
expect pass "the signed commits before it" dco "$base" "$first"
expect fail "the unsigned commit alone" dco "$first" "$mixed"

git reset -q --hard "$base"
main=$(commit "$ada" "$(printf 'fix: k\n\nSigned-off-by: %s' "$ada")")
git switch -q -c topic "$base"
commit "$ada" "$(printf 'fix: l\n\nSigned-off-by: %s' "$ada")" >/dev/null
git merge -q --no-ff -m "Merge branch 'main' into topic" "$main"
expect pass "a merge commit without a sign-off" dco "$base" HEAD

git rebase -q --signoff --onto "$base" "$base" "$unsigned"
expect pass "a commit after git rebase --signoff" dco "$base" HEAD

for title in \
  "feat: add a kind" \
  "fix(computelet): check every node" \
  "chore(main): release 0.2.2" \
  "build(deps): update the flake inputs" \
  "refactor(cell-agent,computelet)!: rename the flag" \
  "feat!: drop the old API" \
  "ci(release): rebuild the release pull request" \
  "style(cell-agent): wrap a doc comment" \
  "deps: update module golang.org/x/net to v0.62.0" \
  "revert: feat: add a kind"; do
  expect pass "the title '$title'" bash "$scripts/pr-title.sh" "$title"
done
for title in \
  "Add a kind" \
  "feature: add a kind" \
  "wip: add a kind" \
  "feat:add a kind" \
  "feat: " \
  "feat(): add a kind" \
  "feat(a b): add a kind" \
  "Feat: add a kind" \
  " feat: add a kind" \
  "feat!(computelet): add a kind"; do
  expect fail "the title '$title'" bash "$scripts/pr-title.sh" "$title"
done

# has FILE TEXT, lacks FILE TEXT: a line of the file is the text.
has() { grep -qxF -- "$2" "$1"; }
lacks() { ! has "$@"; }

# The notes: each image with its tag and digest, the chart, and a mark on the first line.
mkdir "$repo/published"
echo '{"kind": "image", "reference": "ghcr.io/x/b:v1.0.0", "subject": "ghcr.io/x/b@sha256:bb"}' >"$repo/published/b.json"
echo '{"kind": "image", "reference": "ghcr.io/x/a:v1.0.0", "subject": "ghcr.io/x/a@sha256:aa"}' >"$repo/published/a.json"
bash "$scripts/release-notes.sh" "$repo/published" https://example.com/release.yml x/y >"$repo/notes"
expect pass "the notes name an image" has "$repo/notes" ghcr.io/x/a:v1.0.0@sha256:aa
expect pass "the notes start with their mark" test "$(head -n 1 "$repo/notes")" = "<!-- what this release published -->"
expect pass "a dry run has no chart" lacks "$repo/notes" "## Chart"
echo '{"kind": "chart", "reference": "oci://ghcr.io/x/charts/c --version 1.0.0", "subject": "ghcr.io/x/charts/c@sha256:cc"}' >"$repo/published/chart.json"
bash "$scripts/release-notes.sh" "$repo/published" https://example.com/release.yml x/y >"$repo/notes"
expect pass "the notes name the chart" has "$repo/notes" ghcr.io/x/charts/c@sha256:cc

# hack/eri-version.sh: main requires the commit of its last change of eri/.
eri=$repo/eri-version
git init -q -b main "$eri"
cd "$eri"
git config user.name "Ada Lovelace"
git config user.email "ada@example.com"
git config commit.gpgsign false
# require COMMIT writes and commits a go.mod that requires eri at COMMIT.
require() {
  printf 'module m\nrequire (\n\tgithub.com/ectobase/ectobase/eri v0.0.0-20260101000000-%s\n)\n' "$(git rev-parse --short=12 "$1")" >go.mod
  git add go.mod
  git commit -q -m require
}
change() { mkdir -p eri; echo "$1" >eri/file; git add eri; git commit -q -m "$1"; }
change one
require HEAD
eri_version() { bash "$root/hack/eri-version.sh" "$@"; }
expect pass "go.mod requires the eri/ of main" eri_version check
git switch -q -c topic
change two
expect fail "eri/ changed since" eri_version check
expect pass "a pull request that changes eri/ and leaves go.mod alone" eri_version known main
require HEAD
expect pass "a branch that requires its own commit" eri_version check
expect fail "that commit is not on main" eri_version known main
expect fail "known without a ref" eri_version known

# hack/ci.sh: the result of a group is that of go test, and a package that passes when run again is
# reported. go is a stand-in that fails as often as the file fail says.
fake=$repo/fake
mkdir "$fake"
cat >"$fake/go" <<'GO'
#!/usr/bin/env bash
dir=$(dirname "$0")
[ "$1" = test ] || exit 0
left=$(cat "$dir/fail")
if [ "$left" = 0 ]; then echo "ok  	example.com/p	1s"; exit 0; fi
echo $((left - 1)) >"$dir/fail"
echo "FAIL	example.com/p	1s"
exit 1
GO
chmod +x "$fake/go"
# group FAILURES runs the group lifecycle with a go test that fails so often.
group() {
  echo "$1" >"$fake/fail"
  rm -rf "$fake/logs"
  GITHUB_ACTIONS='' ECTOBASE_CI_SHELL=$root TMPDIR_ROOT=$repo CI_LOGS=$fake/logs PATH=$fake:$PATH "$root/hack/ci.sh" run lifecycle
}
expect pass "a group whose tests pass" group 0
expect pass "nothing is flaky then" test ! -e "$fake/logs/flaky.md"
expect pass "a group whose tests pass when run again" group 1
expect pass "that is reported" has "$fake/logs/flaky.md" "### lifecycle passed only when run again"
expect fail "a group whose tests fail twice" group 2
expect fail "a group that does not exist" "$root/hack/ci.sh" run nothing

# release-pull-request.sh, with a stand-in for gh: main is at tip, and the head is one commit on it.
cat >"$fake/gh" <<'GH'
#!/usr/bin/env bash
case $2 in
*/pulls/*) echo "- [$BOX] main has settled: x" ;;
*/commits/*) echo "{\"author\": \"$AUTHOR\", \"parents\": $PARENTS}" ;;
*/ref/heads/main) echo tip ;;
*/runs*) echo "$STATUS" ;;
esac
GH
chmod +x "$fake/gh"
# release WANT DESCRIPTION [NAME=VALUE...] checks the pull request in the repository $eri, where main requires its eri/.
cd "$eri"
git switch -q main
release() {
  local want=$1 what=$2
  shift 2
  expect "$want" "$what" env PATH="$fake:$PATH" GITHUB_REPOSITORY=x/y BOX=x AUTHOR="12345+ectobase-releaser[bot]@users.noreply.github.com" PARENTS='["tip"]' STATUS=completed "$@" bash "$scripts/release-pull-request.sh" 1 head
}
mkdir hack
cp "$root/hack/eri-version.sh" hack
release pass "a release pull request on the tip of main"
release fail "its box is not ticked" BOX=" "
release fail "someone else's commit" AUTHOR=ada@example.com
release fail "a merge commit" PARENTS='["tip", "other"]'
release fail "an older main" PARENTS='["other"]'
release fail "the release workflow still runs" STATUS=in_progress
change three
release fail "go.mod requires an older eri/"

# models/tla/select.sh, with two models: B extends A, and the code of A is in a/.
tla=$repo/models/models/tla
mkdir -p "$tla" "$repo/models/a"
cd "$repo/models"
git init -q -b main
git config user.name "Ada Lovelace"
git config user.email "ada@example.com"
git config commit.gpgsign false
cp "$root/models/tla/select.sh" "$tla"
printf 'quick=(\n  "A Small pass"\n  "B Other pass"\n)\nfull=(\n  "A Long pass"\n)\nmutations=(\n  "A Small Inv drop"\n)\n' >"$tla/check.sh"
printf -- '---- MODULE A ----\nEXTENDS Naturals\n====\n' >"$tla/A.tla"
printf -- '---- MODULE B ----\nEXTENDS Naturals,\n  A\n====\n' >"$tla/B.tla"
touch "$tla"/{Small,Other,Long}.cfg a/{code,other}.go
printf 'a A\na/other.go -\n' >"$tla/code-paths"
printf 'Long 600\n' >"$tla/seconds"
git add -A
git commit -q -m start
# touched FILE WANT: a change of the file selects these, joined by commas.
touched() {
  git reset -q --hard main
  git switch -q --detach
  mkdir -p "$(dirname "$1")"
  echo "# x" >>"$1"
  git add -A
  git commit -q -m change
  expect pass "a change of $1 selects '$2'" test "$(models/tla/select.sh changed main | paste -sd ,)" = "$2"
  git switch -q main
}
touched README ""
touched a/other.go ""
touched a/code_test.go ""
touched a/new.go "A Small pass,B Other pass,A Small Inv drop"
touched models/tla/A.tla "A Small pass,B Other pass,A Long pass,A Small Inv drop"
touched models/tla/B.tla "B Other pass"
touched models/tla/Long.cfg "A Long pass"
touched hack/ci.sh "A Small pass,B Other pass"
expect pass "the list of the paths is right" models/tla/select.sh check
expect pass "the parts have everything once" test "$(for i in 1 2; do models/tla/select.sh list full | models/tla/select.sh shard $i/2; done | sort | paste -sd ,)" = "A Long pass,A Small pass,B Other pass"
expect pass "a long configuration has a part of its own" test "$(models/tla/select.sh list full | models/tla/select.sh shard 1/2)" = "A Long pass"
rm a/other.go
expect fail "a path that is gone" models/tla/select.sh check
git reset -q --hard main
touch models/tla/New.cfg
expect fail "a configuration without a list" models/tla/select.sh check
git clean -qfd
printf -- '---- MODULE C ----\n====\n' >models/tla/C.tla
expect fail "a module without code" models/tla/select.sh check

# old-images.sh deletes the old images of main and nothing else. gh is a stand-in that has the versions
# of a package in two pages, and writes down what it is told to delete.
registry=$repo/registry
mkdir "$registry"
# version ID DAYS TAG... prints a version that is so many days old.
version() {
  local id=$1 days=$2
  shift 2
  jq -nc --argjson id "$id" --argjson days "$days" '{id: $id, created_at: (now - $days * 86400 | floor | todate), metadata: {container: {tags: $ARGS.positional}}}' --args "$@"
}
{
  version 1 1 abcdef1
  version 2 29 abcdef2
  version 3 31 abcdef3
  version 4 400 1234567
  version 5 90 v0.1.0
  version 6 90 sha256-0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef.sig
} | jq -s . >"$registry/cell-agent"
{
  version 7 90
  version 8 90 abcdef8 v0.2.0
  version 9 90 main
  version 10 90 abcdef10
  version 11 90 abcdef1-dirty
} | jq -s . >>"$registry/cell-agent"
{ version 21 90 abcdef1; version 22 60 abcdef2; version 23 50 v0.1.0; } | jq -s . >"$registry/quiet"
version 31 90 v0.1.0 | jq -s . >"$registry/released"
{ version 22 90 abcdef2; version 24 80 abcdef4; version 25 1 abcdef5; } | jq -s . >"$registry/stuck"
echo '[]' >"$registry/empty"
cat >"$registry/gh" <<'GH'
#!/usr/bin/env bash
dir=$(dirname "$0")
case "$*" in
  "api --paginate orgs/ectobase/packages/container/"*"/versions?per_page=100") name=${3#*container/}; cat "$dir/${name%%/*}" ;;
  "api -X DELETE orgs/ectobase/packages/container/"*) [ "${4##*/}" != 22 ] && echo "${4#*container/}" >>"$dir/deleted" ;;
  *) exit 1 ;;
esac
GH
chmod +x "$registry/gh"
# old COMMAND... runs the script with this registry, and deleted WANT compares what it deleted.
old() { rm -f "$registry/deleted"; env PATH="$registry:$PATH" GITHUB_REPOSITORY_OWNER=ectobase "$@" >"$registry/log" 2>&1; }
deleted() { [ "$(cat "$registry/deleted" 2>/dev/null | tr '\n' ' ')" = "$1" ]; }
expect pass "old images of main are deleted" old "$scripts/old-images.sh" delete cell-agent released empty
expect pass "but no other version" deleted "cell-agent/versions/4 cell-agent/versions/3 "
expect pass "with another limit" old DAYS=20 "$scripts/old-images.sh" delete cell-agent
expect pass "it deletes those older than that" deleted "cell-agent/versions/4 cell-agent/versions/3 cell-agent/versions/2 "
expect pass "the newest image of main stays, however old" old "$scripts/old-images.sh" delete quiet
expect pass "and the one before it goes" deleted "quiet/versions/21 "
expect pass "list deletes nothing" old "$scripts/old-images.sh" list cell-agent quiet
expect pass "it deleted nothing" deleted ""
expect fail "a package whose versions GitHub does not list" old "$scripts/old-images.sh" delete missing cell-agent
expect pass "the others are done all the same" deleted "cell-agent/versions/4 cell-agent/versions/3 "
expect fail "a version that GitHub does not delete" old "$scripts/old-images.sh" delete stuck
expect pass "the next one is deleted all the same" deleted "stuck/versions/24 "

if [ "$failures" != 0 ]; then
  echo "$failures cases failed" >&2
  exit 1
fi
