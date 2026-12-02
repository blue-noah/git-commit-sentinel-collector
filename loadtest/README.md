# Load tests

Artillery scenarios for ADR 0020: small batches, large batches (500 events) and duplicate retries,
with `steady`, `spike` and `smoke` phase sets.

## Locally

```sh
loadtest/run-local.py smoke     # or steady, spike
```

It starts PostgreSQL with Podman, the collector, a `loadtest` tenant with four tokens, runs Artillery
(`npx artillery@2.0.34`) and prints the collector's `/debug/vars` at the end. Everything is removed afterwards.

Slow or stopped database: while a run is going, `podman pause <container>` and `podman unpause <container>`;
expect `503`s, `collector_breaker_state` going to `open` and back to `closed`.

## On the deployment machine

From another machine, off-hours and with notice to whoever runs it:

```sh
collector-admin tenant add --slug loadtest --name "Load test" --identity-mode none
for i in 1 2 3 4; do collector-admin token issue --tenant loadtest --source git-commit-sentinel --valid-days 2 --note loadtest; done
LOADTEST_TARGET=https://<host>/git-commit-sentinel-collector LOADTEST_TOKENS=t1,t2,t3,t4 \
  npx artillery@2.0.34 run --environment steady loadtest/scenarios.yml
```

Afterwards revoke the tokens and delete the tenant's data:
`DELETE FROM event WHERE tenant_id = (SELECT id FROM tenant WHERE slug = 'loadtest');` (as `collector_migrate`).
