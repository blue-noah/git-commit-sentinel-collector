#!/usr/bin/env python3
"""Runs the Artillery scenarios against a local collector and a Podman PostgreSQL (ADR 0020).

Usage: loadtest/run-local.py [smoke|steady|spike]
Everything it starts is removed at the end, even on failure.
"""

from __future__ import annotations

import json
import os
import secrets
import signal
import subprocess
import sys
import tempfile
import time
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
IMAGE = "docker.io/library/postgres:17-alpine"
ARTILLERY = "artillery@2.0.34"
LISTEN, INTERNAL = "127.0.0.1:38473", "127.0.0.1:38474"
ROLES = """
    CREATE ROLE collector_migrate LOGIN PASSWORD 'migrate';
    CREATE ROLE collector_ingest LOGIN PASSWORD 'ingest';
    CREATE ROLE collector_reports LOGIN PASSWORD 'reports';
    ALTER DATABASE collector OWNER TO collector_migrate;
    ALTER SCHEMA public OWNER TO collector_migrate;
    GRANT USAGE ON SCHEMA public TO collector_ingest, collector_reports;
    ALTER ROLE collector_ingest SET statement_timeout = '5s';
    ALTER ROLE collector_ingest SET lock_timeout = '1s';
"""


def log(msg: str) -> None:
    print(f"loadtest: {msg}", file=sys.stderr)


def sh(*args: str, env: dict | None = None) -> str:
    result = subprocess.run(args, capture_output=True, text=True, env=env)
    if result.returncode != 0:
        raise RuntimeError(f"{' '.join(args[:3])} failed: {result.stderr.strip()}")
    return result.stdout.strip()


def start_postgres(name: str) -> str:
    sh("podman", "run", "-d", "--name", name, "-e", f"POSTGRES_PASSWORD={secrets.token_hex(12)}",
       "-e", "POSTGRES_DB=collector", "-p", "127.0.0.1::5432", IMAGE)
    for _ in range(60):
        if subprocess.run(["podman", "exec", name, "pg_isready", "-U", "postgres", "-h", "127.0.0.1"],
                          capture_output=True).returncode == 0:
            break
        time.sleep(1)
    sh("podman", "exec", name, "psql", "-U", "postgres", "-d", "collector", "-v", "ON_ERROR_STOP=1", "-c", ROLES)
    return sh("podman", "port", name, "5432/tcp").splitlines()[0].rsplit(":", 1)[1]


def wait_ready() -> None:
    for _ in range(100):
        try:
            with urllib.request.urlopen(f"http://{INTERNAL}/readyz", timeout=1) as resp:
                if resp.status == 200:
                    return
        except OSError:
            pass
        time.sleep(0.1)
    raise RuntimeError("collector not ready in 10s")


def main() -> int:
    phases = sys.argv[1] if len(sys.argv) > 1 else "smoke"
    if phases not in ("smoke", "steady", "spike"):
        log("usage: loadtest/run-local.py [smoke|steady|spike]")
        return 2
    name = f"collector-loadtest-{os.getpid()}"
    server = None
    try:
        port = start_postgres(name)
        log(f"postgres container {name} ready")
        with tempfile.TemporaryDirectory() as work:
            bin_dir, keys = Path(work) / "bin", Path(work) / "keys"
            keys.mkdir(mode=0o700)
            sh("go", "build", "-C", str(ROOT), "-o", str(bin_dir) + "/", "./cmd/...")
            base = f"127.0.0.1:{port}/collector?sslmode=disable&connect_timeout=3"
            env = {**os.environ,
                   "COLLECTOR_DB_DSN": f"postgres://collector_ingest:ingest@{base}",
                   "COLLECTOR_DB_REPORTS_DSN": f"postgres://collector_reports:reports@{base}",
                   "COLLECTOR_DB_MIGRATE_DSN": f"postgres://collector_migrate:migrate@{base}",
                   "COLLECTOR_KEYS_DIR": str(keys), "COLLECTOR_JWT_ISSUER": "loadtest",
                   "COLLECTOR_JWT_AUDIENCE": "loadtest", "COLLECTOR_LISTEN_ADDR": LISTEN,
                   "COLLECTOR_INTERNAL_ADDR": INTERNAL, "COLLECTOR_LOG_LEVEL": "warn"}
            admin = lambda *a: sh(str(bin_dir / "collector-admin"), *a, env=env)
            sh(str(bin_dir / "collector"), "migrate", env=env)
            admin("tenant", "add", "--slug", "loadtest", "--name", "Load test", "--identity-mode", "hmac")
            admin("keys", "init")
            tokens = [admin("token", "issue", "--tenant", "loadtest", "--source", "git-commit-sentinel",
                            "--valid-days", "1", "--note", "loadtest") for _ in range(4)]
            server = subprocess.Popen([str(bin_dir / "collector"), "serve"], env=env)
            wait_ready()
            log(f"running {phases} (podman pause {name} to simulate a stopped database)")
            code = subprocess.run(
                ["npx", "--yes", ARTILLERY, "run", "--environment", phases, str(ROOT / "loadtest" / "scenarios.yml")],
                env={**env, "LOADTEST_TARGET": f"http://{LISTEN}", "LOADTEST_TOKENS": ",".join(tokens)},
            ).returncode
            with urllib.request.urlopen(f"http://{INTERNAL}/debug/vars", timeout=2) as resp:
                metrics = json.load(resp)
            print(json.dumps({k: v for k, v in metrics.items() if k.startswith("collector_")}, indent=2))
            return code
    except RuntimeError as err:
        log(f"FAILED: {err}")
        return 1
    finally:
        if server:
            server.send_signal(signal.SIGTERM)
            server.wait(timeout=25)
        subprocess.run(["podman", "rm", "-f", name], capture_output=True)


if __name__ == "__main__":
    sys.exit(main())
