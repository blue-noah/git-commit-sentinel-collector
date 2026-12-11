#!/usr/bin/env bash
# Runs every Fuzz target for FUZZTIME (default 30s), one at a time (ADR 0015).
# DEBUG=1 traces every command.
set -euo pipefail
[[ "${DEBUG:-0}" == 0 ]] || set -x

fuzztime="${FUZZTIME:-30s}"
found=0
while read -r pkg; do
  while read -r target; do
    [[ "$target" == Fuzz* ]] || continue
    found=1
    echo "fuzzing $pkg $target for $fuzztime" >&2
    go test -run '^$' -fuzz "^${target}\$" -fuzztime "$fuzztime" "$pkg" \
      || { echo "ERROR: $target in $pkg found a failing input (see testdata/fuzz)" >&2; exit 1; }
  done < <(go test -list '^Fuzz' "$pkg")
done < <(go list ./...)

[[ "$found" == 1 ]] || { echo "ERROR: no fuzz targets found" >&2; exit 1; }
