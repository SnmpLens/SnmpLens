#!/usr/bin/env bash
#
#   .github/go-cache.sh mark    after the Go caches were restored
#   .github/go-cache.sh trim    before they are saved
#
# Leaves in the Go caches what this run used, and nothing of the runs before.
#
# A job restores the newest cache of its own and saves it again with what it
# compiled, so everything any commit ever needed was carried from one to the
# next: Go drops what was not used for five days, and a day of work on main is
# a lot of commits. The quality job's was 3.4 GB, a minute and a half to
# restore, and two of them were two thirds of the 10 GB GitHub keeps for a
# repository: those of the smaller jobs were evicted within the hour, and
# compiled everything again at each run.
#
# Go says itself what it uses: it moves the time of an entry it reads, unless
# that is less than an hour old. So each is made a day old first (not five, or
# Go would drop them itself), and those still a day old at the end were of no
# use.
#
# The zip files of the modules go too: Go reads the folders it made of them.
set -euo pipefail

here() { if command -v cygpath > /dev/null; then cygpath -u "$1"; else printf '%s\n' "$1"; fi; }
caches=("$(here "$(go env GOCACHE)")")
if [ -n "${STATICCHECK_CACHE:-}" ]; then caches+=("$(here "$STATICCHECK_CACHE")"); fi
modules=$(here "$(go env GOMODCACHE)")
marked="$(here "${RUNNER_TEMP:?}")/go-cache-marked"
size() { du -sh "${caches[@]}" "$modules" 2> /dev/null || true; }

case "${1:-}" in
  mark)
    # BSD's date, then GNU's.
    yesterday=$(date -v-1d +%Y%m%d%H%M 2> /dev/null || date -d '1 day ago' +%Y%m%d%H%M)
    for cache in "${caches[@]}"; do
      if [ -d "$cache" ]; then
        find "$cache" -mindepth 2 -maxdepth 2 -exec touch -t "$yesterday" {} +
      fi
    done
    touch "$marked"
    ;;
  trim)
    if [ ! -e "$marked" ]; then echo "go-cache: nothing was marked, so nothing is dropped"; exit 0; fi
    size
    for cache in "${caches[@]}"; do
      if [ -d "$cache" ]; then
        find "$cache" -mindepth 2 -maxdepth 2 ! -newer "$marked" -exec rm -rf {} +
      fi
    done
    if [ -d "$modules/cache/download" ]; then find "$modules/cache/download" -name '*.zip' -delete; fi
    echo "go-cache: with what this run used, and nothing else:"
    size
    ;;
  *) echo "usage: $0 mark|trim" >&2; exit 2 ;;
esac
