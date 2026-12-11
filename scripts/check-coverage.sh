#!/usr/bin/env bash
# Enforces ADR 0016 coverage gates on a Go cover profile:
#   entity and usecase at 100%, total (without adapter/postgres, cmd/ and the web/devserver dev tool) at least 95%.
# DEBUG=1 traces every command.
set -euo pipefail
[[ "${DEBUG:-0}" == 0 ]] || set -x

profile="${1:?usage: check-coverage.sh <coverprofile>}"
module="github.com/blue-noah/git-commit-sentinel-collector"

awk -v module="$module" '
  NR == 1 { next }
  {
    file = $1; sub(/:.*/, "", file)
    pkg = file; sub(/\/[^\/]*$/, "", pkg); sub("^" module "/", "", pkg)
    key = $1
    stmts[key] = $2
    if ($3 > 0) hit[key] = 1
    pkgof[key] = pkg
  }
  END {
    for (k in stmts) {
      p = pkgof[k]
      if (p ~ /^cmd\// || p ~ /^internal\/adapter\/postgres/ || p ~ /^web\/devserver/) continue
      total += stmts[k]; if (k in hit) covered += stmts[k]
      if (p ~ /^internal\/(entity|usecase)$/) {
        strict[p] += stmts[k]; if (k in hit) strictHit[p] += stmts[k]
      }
    }
    failed = 0
    for (p in strict) {
      pct = 100 * strictHit[p] / strict[p]
      printf "%s: %.1f%% (required 100%%)\n", p, pct
      if (strictHit[p] < strict[p]) failed = 1
    }
    pct = total ? 100 * covered / total : 100
    printf "total: %.1f%% (required 95%%)\n", pct
    if (pct < 95) failed = 1
    exit failed
  }
' "$profile" || { echo "ERROR: coverage below the ADR 0016 gates" >&2; exit 1; }
