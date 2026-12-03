# Operations

How to install, upgrade and run the collector. The reasons behind each choice are in [docs/adr](adr).

## First installation

1. A DBA creates the database and runs [`deploy/roles.sql`](../deploy/roles.sql) with real passwords.
2. An administrator enables lingering for the service user: `loginctl enable-linger <user>`.
3. As the service user:

   ```sh
   mkdir -p ~/collector/bin ~/collector/keys ~/.config/systemd/user
   chmod 700 ~/collector/keys
   # copy collector and collector-admin from the release into ~/collector/bin
   cp deploy/collector.env.example ~/collector/collector.env && chmod 600 ~/collector/collector.env
   # edit collector.env
   cp deploy/collector.service ~/.config/systemd/user/
   set -a; . ~/collector/collector.env; set +a
   ~/collector/bin/collector migrate
   ~/collector/bin/collector-admin keys init
   ```

4. **Back up `~/collector/keys` now**, outside the database backups. Losing a pseudonym key makes its pseudonyms unrecoverable; losing a signing key means reissuing every token.
5. Start: `systemctl --user enable --now collector`, then `curl -s 127.0.0.1:18474/readyz`.
6. Add the Apache snippet in [`deploy/apache.conf`](../deploy/apache.conf).

## Tenants and tokens

```sh
collector-admin tenant add --slug division-a --name "Division A"            # identity mode hmac by default
collector-admin token issue --tenant division-a --source git-commit-sentinel --note "workstations"
collector-admin token issue --tenant division-a --source scriptrunner-commit-check --note "bitbucket"
collector-admin token list
collector-admin token revoke --jti <jti>                                     # effective within seconds
```

The token is printed on stdout only once. Clients post to
`https://<host>/git-commit-sentinel-collector/v1/tenants/<slug>/events`.

## Upgrade

1. Copy the new binaries into `~/collector/bin`.
2. `collector migrate` (the server refuses to start with pending migrations).
3. `systemctl --user restart collector`.
4. Check `127.0.0.1:18474/readyz` and `/livez` (it reports the version).

## Key rotation

- Signing key: `collector-admin keys rotate --kind signing`, reissue the tokens, then revoke the old ones. Tokens of the retired key keep working.
- Pseudonym key: `collector-admin keys rotate --kind pseudonym`, copy the new file to every instance, restart them. Old events keep the scheme of the key they were written with.
- Back up the keys directory after every rotation.

## Personal data requests

```sh
collector-admin person export --email someone@example.com > export.jsonl
collector-admin person delete --email someone@example.com --yes
```

Both search the clear email and its HMAC under every usable pseudonym key.

## Retention

Runs every hour in the server (events 12 months, rejected events 90 days). On demand:
`collector-admin retention run`.

## Monitoring

`127.0.0.1:18474/debug/vars` exposes `collector_events_*`, `collector_responses`, `collector_latency_ms`
(histogram buckets in ms), `collector_requests_in_flight`, `collector_breaker_state` and `collector_retention`.
Logs are JSON lines in the user journal: `journalctl --user -u collector`.

## Local demo

PostgreSQL and the collector in one Podman pod, described with Kubernetes manifests
([`deploy/demo/collector-demo.yaml`](../deploy/demo/collector-demo.yaml)):

```sh
scripts/demo.zsh up       # build the image, start the pod, create tenant "demo"
scripts/demo.zsh token    # issue a token for tenant "demo"
scripts/demo.zsh down     # stop; data, keys and credentials stay on the named volumes
scripts/demo.zsh reset    # delete everything
```

The API answers on `http://127.0.0.1:18473/v1/tenants/demo/events`, metrics on `http://127.0.0.1:18474/debug/vars`.
The pod restarts its containers on failure; after a reboot of the host or of the Podman machine run `up` again.
Database passwords are random, created once and kept in the Podman secret `collector-demo-credentials`.
SQL access: `podman exec -it collector-demo-postgres psql -U postgres -d collector`.

## Tests

- `go test ./...`: everything that needs no database.
- `scripts/test-postgres.sh`: also the PostgreSQL adapter, against a throwaway Podman container.
- `scripts/test-e2e.py`: the real binaries end to end, against a throwaway Podman container.
