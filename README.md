# git-commit-sentinel-collector

Receives and stores the usage telemetry of
[git-commit-sentinel](https://github.com/blue-noah/git-commit-sentinel) and of
compatible server-side checks: which rules fire, in which repositories, for
which teams. Multi-tenant, with pseudonymized authors, on PostgreSQL.

Status: `0.x`, not yet in production.

## Try it

PostgreSQL and the collector in one Podman pod:

```sh
scripts/demo.zsh up
GIT_COMMIT_SENTINEL_TELEMETRY_TOKEN=$(scripts/demo.zsh token) \
  git-commit-sentinel setup -telemetry-sink http \
  -telemetry-endpoint http://127.0.0.1:18473/v1/tenants/demo/events
```

Every commit is then delivered to the demo; `git-commit-sentinel doctor`
shows the last delivery.

- **Manual**: [docs/MANUAL.md](docs/MANUAL.md): install, configuration,
  tenants and tokens, ingest API, findings dashboard, personal data, keys,
  monitoring, troubleshooting.
- **Design decisions**: [docs/adr](docs/adr).
- **Event schema**: [schema](schema), a copy of the producer's JSON Schema.
- **Docs site**: https://blue-noah.github.io/git-commit-sentinel-collector/

## Build & test

```sh
go build ./...
go vet ./...
go test ./...
scripts/test-postgres.sh   # with the PostgreSQL adapter, needs Podman

# dashboard page (web/dashboard): lint and a Chromium smoke test
pnpm install && pnpm run lint && pnpm run smoke
```

## License

[MIT](LICENSE)
