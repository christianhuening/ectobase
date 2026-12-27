#!/usr/bin/env bash
# Chooses configurations from the lists of check.sh, for a part of a run. It prints them as
# check.sh reads them, one a line: MODULE CONFIGURATION EXPECTED [MUTATION].
#
#   select.sh list quick|full|mutations  a set of check.sh
#   select.sh changed BASE               what the commits since BASE touch (rules below)
#   select.sh shard I/N                  part I of N of the configurations on stdin, balanced by
#                                        the file seconds
#   select.sh shards MINUTES             how many parts of MINUTES the configurations on stdin need
#   select.sh minutes                    the minutes that the configurations on stdin take
#   select.sh check                      fails if code-paths lacks a module, or names one or a
#                                        path that does not exist
#
#   select.sh changed main | select.sh shard 2/3 | check.sh -
#
# What a change touches:
# - a .cfg: its configurations;
# - a module: all configurations of the modules that are or extend it, the long ones too;
# - code that models describe, by code-paths: their quick set and their mutations;
# - a line of check.sh's lists: that configuration;
# - how the models are run (check.sh, this script, the pin of TLC, the CI workflow): the quick set.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
cd "$here"

# lists MODE prints a set of the check.sh on stdin.
lists() {
  local quick=() full=() mutations=()
  # shellcheck disable=SC1090 # the arrays of check.sh
  source <(sed -n '/^quick=(/,/^)/p;/^full=(/,/^)/p;/^mutations=(/,/^)/p')
  case $1 in
    quick) printf '%s\n' "${quick[@]}" ;;
    full) printf '%s\n' "${quick[@]}" "${full[@]}" ;;
    mutations) printf '%s\n' "${mutations[@]}" ;;
    *) echo "select.sh: $1 is no set" >&2; return 2 ;;
  esac
}

# closure MODULE prints the module and those of this directory that it extends or instantiates.
closure() {
  local seen=" " todo=("$1") m name
  while [ ${#todo[@]} -gt 0 ]; do
    m=${todo[0]}; todo=("${todo[@]:1}")
    [[ $seen == *" $m "* ]] && continue
    seen+="$m "; echo "$m"
    while read -r name; do
      if [ -e "$name.tla" ]; then todo+=("$name"); fi
    done < <(awk '/^EXTENDS/ { on = 1 } on || /INSTANCE/ { print } on && !/,[ \t]*$/ { on = 0 }' "$m.tla" | grep -oE '[A-Za-z][A-Za-z0-9_]*')
  done
}

# paths prints code-paths without its comments.
paths() { sed -E 's/#.*//; /^[[:space:]]*$/d' code-paths; }

# modules_of prints the modules of the code paths on stdin, each by its longest entry.
modules_of() {
  awk 'NR == FNR { p = $1; $1 = ""; modules[p] = $0; next }
    /_test\.go$/ { next }
    { for (p = $0; p != ""; p = (p ~ /\//) ? substr(p, 1, match(p, /\/[^\/]*$/) - 1) : "")
        if (p in modules) { n = split(modules[p], m, " "); for (i = 1; i <= n; i++) if (m[i] != "-") print m[i]; break } }' \
    <(paths) - | sort -u
}

changed() {
  local base files whole=" " code=" " cfgs=" " how=false m c lines
  base=$(git merge-base "$1" HEAD)
  files=$(git diff --no-renames --name-only "$base" HEAD)
  for m in *.tla; do
    m=${m%.tla}
    for c in $(closure "$m"); do
      if grep -qxF "models/tla/$c.tla" <<<"$files"; then whole+="$m "; fi
    done
    if grep -qxFf <(closure "$m") <(modules_of <<<"$files"); then code+="$m "; fi
  done
  while read -r c; do cfgs+="$c "; done < <(sed -n 's#^models/tla/\(.*\)\.cfg$#\1#p' <<<"$files")
  if grep -qE '^(models/tla/(check|select)\.sh|flake\.(nix|lock)|hack/ci\.sh|\.github/workflows/ci\.yml)$' <<<"$files"; then how=true; fi
  lines=$(comm -13 <(all < <(git show "$base:models/tla/check.sh") | sort -u) <(all < check.sh | sort -u))

  # In the order of check.sh, each once.
  {
    lists quick < check.sh | sed 's/^/quick /'
    lists full < check.sh | sed 's/^/full /'
    lists mutations < check.sh | sed 's/^/mutations /'
  } | awk -v whole="$whole" -v code="$code" -v cfgs="$cfgs" -v how="$how" -v lines="$lines" '
    BEGIN { n = split(lines, l, "\n"); for (i = 1; i <= n; i++) isnew[l[i]] = 1 }
    { set = $1; sub(/^[^ ]+ /, "") }
    !seen[$0] && (index(whole, " " $1 " ") || index(cfgs, " " $2 " ") || ($0 in isnew) ||
      (set != "full" && index(code, " " $1 " ")) || (set == "quick" && how == "true")) { seen[$0] = 1; print }'
}
all() { local text; text=$(cat); lists full <<<"$text"; lists mutations <<<"$text"; }

# timed puts the seconds of each configuration before it.
timed() {
  awk 'NR == FNR { if ($1 !~ /^#/ && NF == 2) s[$1] = $2; next }
    NF { k = $2 ($4 ? "/" $4 : ""); print ((k in s) ? s[k] : 8), $0 }' seconds -
}

# shard gives the longest first, each to the part that has the least so far.
shard() {
  local i=${1%/*} n=${1#*/}
  if ! [[ $1 =~ ^[1-9][0-9]*/[1-9][0-9]*$ ]] || [ "$i" -gt "$n" ]; then echo "select.sh: $1 is no part, such as 2/3" >&2; exit 2; fi
  timed | cat -n | sort -k2,2nr -k1,1n | awk -v i="$i" -v n="$n" '
    { best = 1; for (k = 2; k <= n; k++) if (load[k] < load[best]) best = k
      load[best] += $2; if (best == i) { $2 = ""; print } }' | sort -n | sed -E 's/^[0-9]+ +//'
}

check() {
  local failed=0 named listed m p
  named=$(paths | awk '{ for (i = 2; i <= NF; i++) if ($i != "-") print $i }' | sort -u)
  for m in $named; do
    [ -e "$m.tla" ] || { echo "code-paths names $m, which is no module of models/tla" >&2; failed=1; }
  done
  for m in *.tla; do
    if ! grep -qxFf <(closure "${m%.tla}") <<<"$named"; then echo "code-paths does not say which code ${m%.tla} models" >&2; failed=1; fi
  done
  for p in $(paths | awk '$1 != "-" { print $1 }'); do
    [ -e "../../$p" ] || { echo "code-paths names $p, which does not exist" >&2; failed=1; }
  done
  for p in $(paths | awk '$1 != "-" { print $1 }' | sort | uniq -d); do echo "code-paths names $p twice" >&2; failed=1; done
  # A configuration without a list never runs.
  listed=$(all < check.sh | awk '{ print $2 }')
  for m in *.cfg; do
    grep -qxF "${m%.cfg}" <<<"$listed" || { echo "$m is in no list of check.sh" >&2; failed=1; }
  done
  [ "$failed" = 0 ] && echo "code-paths names every module, and only paths that exist"
}

case ${1:-} in
  list) lists "${2:?a set: quick, full or mutations}" < check.sh ;;
  changed) changed "${2:?the commit to compare with}" ;;
  shard) shard "${2:?a part, such as 2/3}" ;;
  minutes) timed | awk '{ s += $1 } END { print int(s / 60) + 1 }' ;;
  shards) timed | awk -v m="${2:?the minutes of a part}" '{ s += $1 } END { n = int(s / 60 / m); if (n * m * 60 < s) n++; print n }' ;;
  check) check ;;
  *) sed -n '2,/^set /{/^set /d;s/^# \{0,1\}//;p}' "$0" >&2; exit 2 ;;
esac
