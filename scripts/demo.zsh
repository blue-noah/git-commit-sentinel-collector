#!/usr/bin/env zsh
# Local demo: PostgreSQL and the collector in one Podman pod, left running, data on named volumes.
# Usage: scripts/demo.zsh up | show [N] | hook-token | token | reports-token | down | reset
#   up     build the image, create random credentials once, start the pod, create tenant "demo",
#          then hook-token
#   show [N]       up, then send N plausible events (default 400, last 30 days), copy a
#                  dashboard token to the clipboard and open the dashboard
#   hook-token     make sure $DEMO_SECRETS_FILE (default ~/.zshenv.secrets) exports a working ingest
#                  token as GIT_COMMIT_SENTINEL_TELEMETRY_TOKEN, for `git-commit-sentinel setup`;
#                  a token that still works is kept, so running it again changes nothing
#   token          issue an ingest token for tenant "demo" (printed on stdout)
#   reports-token  issue a dashboard token for tenant "demo" (printed on stdout)
#   down   stop and remove the pod; volumes and credentials stay
#   reset  down, then delete volumes and credentials (all demo data is lost)
set -euo pipefail

ROOT=${0:A:h:h}
MANIFEST=$ROOT/deploy/demo/collector-demo.yaml
SECRET=collector-demo-credentials
ADMIN=(podman exec collector-demo-collector collector-admin)

DSN="@127.0.0.1:5432/collector?sslmode=disable&connect_timeout=3"
ENDPOINT=http://127.0.0.1:18473/v1/tenants/demo/events
SECRETS=${DEMO_SECRETS_FILE:-$HOME/.zshenv.secrets}
TOKEN_VAR=GIT_COMMIT_SENTINEL_TELEMETRY_TOKEN

credentials() {
  local pg=$(openssl rand -hex 16) mig=$(openssl rand -hex 16) ing=$(openssl rand -hex 16) rep=$(openssl rand -hex 16)
  local dsn=$DSN
  print -r -- "apiVersion: v1
kind: Secret
metadata: {name: $SECRET}
stringData:
  postgres-password: $pg
  migrate-password: $mig
  ingest-password: $ing
  reports-password: $rep
  migrate-dsn: \"postgres://collector_migrate:$mig$dsn\"
  ingest-dsn: \"postgres://collector_ingest:$ing$dsn\"
  reports-dsn: \"postgres://collector_reports:$rep$dsn\"" | podman secret create $SECRET - >/dev/null
}

# Credentials created before the dashboard lack the reports DSN: add it, keeping every password.
add_reports_dsn() {
  local data=$(podman secret inspect --showsecret --format '{{.SecretData}}' $SECRET)
  [[ $data == *reports-dsn* ]] && return
  local rep=$(print -r -- "$data" | sed -n 's/^ *reports-password: //p')
  podman secret rm $SECRET >/dev/null
  print -r -- "$data
  reports-dsn: \"postgres://collector_reports:$rep$DSN\"" | podman secret create $SECRET - >/dev/null
}

DASHBOARD=http://localhost:18473/v1/tenants/demo/dashboard/

show() {
  $0 up  # idempotent; rebuilds the image, so the page is the current one
  echo "sending $1 events..." >&2
  DEMO_TOKEN_HOOK=$($ADMIN token issue --tenant demo --source git-commit-sentinel --note "demo show" 2>/dev/null) \
  DEMO_TOKEN_SCRIPTRUNNER=$($ADMIN token issue --tenant demo --source scriptrunner-commit-check --note "demo show" 2>/dev/null) \
    $ROOT/scripts/demo-seed.py --events $1
  local reader=$($ADMIN token issue --tenant demo --scope reports:read --note "demo show" 2>/dev/null)
  if (( $+commands[pbcopy] )); then
    print -rn -- $reader | pbcopy
    echo "dashboard token copied to the clipboard: paste it in the sign-in form" >&2
  else
    echo "dashboard token (paste it in the sign-in form):" >&2
    print -r -- $reader
  fi
  echo "dashboard: $DASHBOARD" >&2
  if (( $+commands[open] )); then open $DASHBOARD; fi
}

# Idempotent: keeps the exported token while the collector accepts it, otherwise issues one
# and replaces the export line, leaving the rest of the file as it is.
hook_token() {
  curl -fs 127.0.0.1:18474/readyz >/dev/null || { echo "ERROR: the demo collector is not running: scripts/demo.zsh up" >&2; exit 1 }
  local file=${SECRETS:A}  # a symlinked dotfile is updated, not replaced
  local current=$(sed -n "s/^export $TOKEN_VAR=//p" $file 2>/dev/null | tail -1 | tr -d "\"'")
  # The header goes through stdin: a token in the command line shows up in ps.
  if [[ -n $current ]] && print -r -- "Authorization: Bearer $current" \
      | curl -fs -o /dev/null -H @- -H 'Content-Type: application/json' --data '[]' $ENDPOINT; then
    echo "$TOKEN_VAR in $SECRETS still works: unchanged" >&2
    return
  fi
  local token=$($ADMIN token issue --tenant demo --source git-commit-sentinel --note "demo hook, $SECRETS")
  local tmp=$(mktemp "$file.XXXXXX")
  chmod 600 $tmp
  { [[ -f $file ]] && grep -v "^export $TOKEN_VAR=" $file || true; print -r -- "export $TOKEN_VAR=$token" } >$tmp
  mv $tmp $file
  local action=added; [[ -n $current ]] && action=replaced
  echo "$TOKEN_VAR $action in $SECRETS (mode 600)" >&2
  echo "connect the hook: source $SECRETS && git-commit-sentinel setup -telemetry-sink http -telemetry-endpoint $ENDPOINT" >&2
}

case ${1:-} in
  up)
    echo "building the image..." >&2
    podman build -q -t localhost/git-commit-sentinel-collector:demo -f $ROOT/deploy/demo/Containerfile $ROOT >/dev/null \
      || { echo "ERROR: podman build failed (output above); is the Podman machine running? podman machine start" >&2; exit 1 }
    if podman secret exists $SECRET; then add_reports_dsn; else echo "creating credentials..." >&2; credentials; fi
    echo "starting the pod..." >&2
    podman kube play --replace $MANIFEST >/dev/null \
      || { echo "ERROR: podman kube play $MANIFEST failed (output above)" >&2; exit 1 }
    echo "waiting for the collector (up to 2 minutes)..." >&2
    for _ in {1..60}; do curl -fs 127.0.0.1:18474/readyz >/dev/null && break; sleep 2; done
    curl -fs 127.0.0.1:18474/readyz >/dev/null || { echo "ERROR: collector not ready after 2 minutes, see: podman logs collector-demo-collector" >&2; exit 1; }
    $ADMIN tenant list | grep -q '^demo\b' || $ADMIN tenant add --slug demo --name Demo >&2
    echo "collector ready: http://127.0.0.1:18473/v1/tenants/demo/events (metrics: http://127.0.0.1:18474/debug/vars)" >&2
    echo "dashboard: http://localhost:18473/v1/tenants/demo/dashboard/ (sign in with: scripts/demo.zsh reports-token)" >&2
    hook_token ;;
  hook-token) hook_token ;;
  show) show ${2:-400} ;;
  token) $ADMIN token issue --tenant demo --source git-commit-sentinel --note demo ;;
  reports-token) $ADMIN token issue --tenant demo --scope reports:read --note dashboard ;;
  down)  podman kube down $MANIFEST >&2 ;;
  reset) podman kube down --force $MANIFEST >&2; podman secret rm $SECRET >&2 ;;
  *)     echo "usage: scripts/demo.zsh up | show [N] | hook-token | token | reports-token | down | reset" >&2; exit 2 ;;
esac
