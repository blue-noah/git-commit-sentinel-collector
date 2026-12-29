#!/usr/bin/env zsh
# Runs the PostgreSQL tests (ADR 0012) against a throwaway Podman container,
# removed at the end even on failure. Extra arguments go to `go test`.
# COLLECTOR_TEST_PG_IMAGE picks another image, e.g. postgres:15-alpine.
set -euo pipefail

image="${COLLECTOR_TEST_PG_IMAGE:-docker.io/library/postgres:17-alpine}"
name="collector-test-pg-$$"
password="test-$RANDOM$RANDOM"

cleanup() { podman rm -f "$name" >/dev/null 2>&1 || true }
trap cleanup EXIT INT TERM

echo "starting $image as $name" >&2
podman run -d --name "$name" -e POSTGRES_PASSWORD="$password" -e POSTGRES_DB=collector_test \
  -p 127.0.0.1::5432 "$image" >/dev/null || { echo "ERROR: podman could not start $image" >&2; exit 1 }

for _ in {1..60}; do
  podman exec "$name" pg_isready -U postgres -d collector_test -h 127.0.0.1 >/dev/null 2>&1 && break
  sleep 1
done
podman exec "$name" pg_isready -U postgres -d collector_test -h 127.0.0.1 >/dev/null \
  || { echo "ERROR: PostgreSQL in $name did not become ready in 60s" >&2; exit 1 }

port="$(podman port "$name" 5432/tcp | head -1 | sed 's/.*://')"
export COLLECTOR_TEST_DSN="postgres://postgres:${password}@127.0.0.1:${port}/collector_test?sslmode=disable&connect_timeout=3"

cd "${0:A:h}/.."
echo "running go test against $name (port $port)" >&2
go test -count=1 "$@" ./... || { echo "ERROR: tests failed against PostgreSQL in $name (output above)" >&2; exit 1 }
