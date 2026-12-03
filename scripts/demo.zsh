#!/usr/bin/env zsh
# Local demo: PostgreSQL and the collector in one Podman pod, left running, data on named volumes.
# Usage: scripts/demo.zsh up | token | down | reset
#   up     build the image, create random credentials once, start the pod, create tenant "demo"
#   token  issue a token for tenant "demo" (printed on stdout)
#   down   stop and remove the pod; volumes and credentials stay
#   reset  down, then delete volumes and credentials (all demo data is lost)
set -euo pipefail

ROOT=${0:A:h:h}
MANIFEST=$ROOT/deploy/demo/collector-demo.yaml
SECRET=collector-demo-credentials
ADMIN=(podman exec collector-demo-collector collector-admin)

credentials() {
  local pg=$(openssl rand -hex 16) mig=$(openssl rand -hex 16) ing=$(openssl rand -hex 16) rep=$(openssl rand -hex 16)
  local dsn="@127.0.0.1:5432/collector?sslmode=disable&connect_timeout=3"
  print -r -- "apiVersion: v1
kind: Secret
metadata: {name: $SECRET}
stringData:
  postgres-password: $pg
  migrate-password: $mig
  ingest-password: $ing
  reports-password: $rep
  migrate-dsn: \"postgres://collector_migrate:$mig$dsn\"
  ingest-dsn: \"postgres://collector_ingest:$ing$dsn\"" | podman secret create $SECRET - >/dev/null
}

case ${1:-} in
  up)
    podman build -q -t localhost/git-commit-sentinel-collector:demo -f $ROOT/deploy/demo/Containerfile $ROOT >/dev/null
    podman secret exists $SECRET || credentials
    podman kube play --replace $MANIFEST >/dev/null
    for _ in {1..60}; do curl -fs 127.0.0.1:18474/readyz >/dev/null && break; sleep 2; done
    curl -fs 127.0.0.1:18474/readyz >/dev/null || { echo "ERROR: collector not ready, see: podman logs collector-demo-collector" >&2; exit 1; }
    $ADMIN tenant list | grep -q '^demo\b' || $ADMIN tenant add --slug demo --name Demo >&2
    echo "collector ready: http://127.0.0.1:18473/v1/tenants/demo/events (metrics: http://127.0.0.1:18474/debug/vars)" >&2 ;;
  token) $ADMIN token issue --tenant demo --source git-commit-sentinel --note demo ;;
  down)  podman kube down $MANIFEST >&2 ;;
  reset) podman kube down --force $MANIFEST >&2; podman secret rm $SECRET >&2 ;;
  *)     echo "usage: scripts/demo.zsh up | token | down | reset" >&2; exit 2 ;;
esac
