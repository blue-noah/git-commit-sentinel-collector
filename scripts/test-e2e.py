#!/usr/bin/env python3
"""End-to-end test of the real binaries against a throwaway Podman PostgreSQL (ADR 0016).

Builds collector and collector-admin, creates the three roles of ADR 0014,
migrates, registers a tenant, issues a token, starts the server and checks
ingest, idempotency, rejections, authentication and graceful shutdown, also
through Apache and nginx with the files of deploy/proxy (ADR 0026).
The containers and temporary files are always removed.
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
import urllib.error
import urllib.request
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
IMAGE = "docker.io/library/postgres:17-alpine"
LISTEN, INTERNAL = "127.0.0.1:28473", "127.0.0.1:28474"
PREFIX = "/git-commit-sentinel-collector"

# Minimal web servers around the shipped include files, inside the virtual host
# as the manual asks; only the upstream address changes. Plain HTTP: TLS is the
# web server's own business.
PROXIES = {
    "apache": {
        "image": "docker.io/library/httpd:2.4-alpine",
        "include": "git-commit-sentinel-collector-apache.inc",
        "include_at": "/usr/local/apache2/conf/git-commit-sentinel-collector-apache.inc",
        "main_at": "/usr/local/apache2/conf/httpd.conf",
        "main": """ServerRoot /usr/local/apache2
Listen 8080
LoadModule mpm_event_module modules/mod_mpm_event.so
LoadModule unixd_module modules/mod_unixd.so
LoadModule authz_core_module modules/mod_authz_core.so
LoadModule proxy_module modules/mod_proxy.so
LoadModule proxy_http_module modules/mod_proxy_http.so
LoadModule rewrite_module modules/mod_rewrite.so
User daemon
Group daemon
ServerName localhost
ErrorLog /proc/self/fd/2
<VirtualHost *:8080>
    Include conf/git-commit-sentinel-collector-apache.inc
</VirtualHost>
""",
    },
    "nginx": {
        "image": "docker.io/library/nginx:alpine",
        "include": "git-commit-sentinel-collector-nginx.inc",
        "include_at": "/etc/nginx/git-commit-sentinel-collector-nginx.inc",
        "main_at": "/etc/nginx/nginx.conf",
        "main": """events {}
http {
    server {
        listen 8080;
        include /etc/nginx/git-commit-sentinel-collector-nginx.inc;
    }
}
""",
    },
}


def log(msg: str) -> None:
    print(f"e2e: {msg}", file=sys.stderr)


def sh(*args: str, env: dict | None = None, check: bool = True) -> str:
    result = subprocess.run(args, capture_output=True, text=True, env=env)
    if check and result.returncode != 0:
        raise RuntimeError(f"{' '.join(args[:3])} failed ({result.returncode}): {result.stderr.strip()}")
    return result.stdout.strip()


def uuid7() -> str:
    ms = int(time.time() * 1000)
    rand = int.from_bytes(secrets.token_bytes(10), "big")
    value = (ms << 80) | (0x7 << 76) | ((rand >> 68) & 0xFFF) << 64 | (0b10 << 62) | (rand & ((1 << 62) - 1))
    return str(uuid.UUID(int=value))


def event(event_id: str, email: str = "Dev@Example.com", **override) -> dict:
    ev = {
        "schema_version": 1,
        "event_id": event_id,
        "ts": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "actor": {"email": email, "installation_id": uuid7()},
        "repo": {"kind": "remote", "host": "github.com", "path": "blue-noah/x"},
        "result": {"outcome": "warned", "findings": [{"rule": "subject-max-length", "level": "warn"}]},
        "tool": {"name": "git-commit-sentinel", "version": "1.4.0"},
        "environment": {"git_version": "2.52.0", "os": "linux", "arch": "amd64"},
    }
    ev.update(override)
    return ev


def post(token: str, body: bytes, tenant: str = "div-a", base: str = f"http://{LISTEN}") -> tuple[int, dict, dict]:
    req = urllib.request.Request(
        f"{base}/v1/tenants/{tenant}/events", data=body, method="POST",
        headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json",
                 "traceparent": "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"})
    try:
        with urllib.request.urlopen(req, timeout=10) as resp:
            return resp.status, json.load(resp), dict(resp.headers)
    except urllib.error.HTTPError as err:
        return err.code, json.load(err), dict(err.headers)


def send(url: str, body: bytes, token: str = "") -> tuple[int, dict]:
    """POSTs body and returns the status and headers, whoever answers."""
    headers = {"Authorization": f"Bearer {token}"} if token else {}
    try:
        with urllib.request.urlopen(urllib.request.Request(url, data=body, method="POST", headers=headers), timeout=10) as resp:
            return resp.status, dict(resp.headers)
    except urllib.error.HTTPError as err:
        return err.code, dict(err.headers)


def expect(name: str, condition: bool, detail: object = "") -> None:
    if not condition:
        raise AssertionError(f"{name}: {detail}")
    log(f"ok - {name}")


def wait_ready(proc: subprocess.Popen) -> None:
    for _ in range(100):
        if proc.poll() is not None:
            raise RuntimeError(f"collector exited with {proc.returncode}")
        try:
            with urllib.request.urlopen(f"http://{INTERNAL}/readyz", timeout=1) as resp:
                if resp.status == 200:
                    return
        except (urllib.error.URLError, ConnectionError):
            pass
        time.sleep(0.1)
    raise RuntimeError("collector not ready in 10s")


def psql(container: str, query: str) -> str:
    # The collector's tables are in its own schema (ADR 0025).
    return sh("podman", "exec", "-e", "PGOPTIONS=-csearch_path=git_commit_sentinel_collector", container,
              "psql", "-U", "postgres", "-d", "collector", "-tAc", query)


def start_proxy(kind: str, work: Path) -> tuple[str, str]:
    """Starts the web server of kind in front of the collector: (container, base URL)."""
    spec = PROXIES[kind]
    name = f"collector-e2e-{kind}-{os.getpid()}"
    # host.containers.internal reaches the host's loopback; nginx needs an
    # address, not a name, in a proxy_pass with variables.
    hosts = sh("podman", "run", "--rm", spec["image"], "cat", "/etc/hosts")
    host = next(line.split()[0] for line in hosts.splitlines() if "host.containers.internal" in line.split()[1:])
    include = (ROOT / "deploy" / "proxy" / spec["include"]).read_text()
    expect(f"{kind}: the include file points at the default listen address", "http://127.0.0.1:18473/v1/" in include)
    (work / f"{kind}.inc").write_text(include.replace("127.0.0.1:18473", f"{host}:{LISTEN.rsplit(':', 1)[1]}"))
    (work / f"{kind}.conf").write_text(spec["main"])
    sh("podman", "create", "--name", name, "-p", "127.0.0.1::8080", spec["image"])
    sh("podman", "cp", str(work / f"{kind}.inc"), f"{name}:{spec['include_at']}")
    sh("podman", "cp", str(work / f"{kind}.conf"), f"{name}:{spec['main_at']}")
    sh("podman", "start", name)
    port = sh("podman", "port", name, "8080/tcp").splitlines()[0].rsplit(":", 1)[1]
    base = f"http://127.0.0.1:{port}{PREFIX}"
    for _ in range(50):
        try:
            urllib.request.urlopen(f"{base}/v1/tenants/div-a/events", timeout=1)
        except urllib.error.HTTPError:
            return name, base
        except (urllib.error.URLError, ConnectionError):
            time.sleep(0.2)
    raise RuntimeError(f"{kind} not ready in 10s: {sh('podman', 'logs', name, check=False)}")


def open_stream(dash: str, cookie: str):
    stream = urllib.request.urlopen(urllib.request.Request(f"{dash}/stream", headers={"Cookie": cookie.split(";")[0]}), timeout=10)
    if stream.headers["Content-Type"] != "text/event-stream" or stream.readline() != b"retry: 5000\n":
        raise AssertionError(f"stream did not open: {stream.headers}")
    return stream


def next_commit(stream) -> dict:
    line, deadline = b"", time.time() + 5
    while time.time() < deadline and line != b"event: commit\n":
        line = stream.readline()
    return json.loads(stream.readline().removeprefix(b"data: "))


def proxy_checks(kind: str, work: Path, token: str, cookie: str, reader: str) -> None:
    name, base = start_proxy(kind, work)
    try:
        status, body, _ = post(token, json.dumps([event(uuid7())]).encode(), base=base)
        expect(f"{kind}: a batch reaches the collector without the prefix", status == 202 and body["accepted"] == 1, body)
        status, body, _ = post(token, b"[" + b" " * (3 << 20) + b"]", base=base)
        expect(f"{kind}: a 3 MiB body reaches the collector and is rejected", status == 202 and body["rejected"] == 1, (status, body))
        # Above 4 MiB the web server answers 413 itself, without X-Request-Id (ADR 0026).
        for size in ((4 << 20) + 1, 5 << 20):
            status, headers = send(f"{base}/v1/tenants/div-a/events", b" " * size, token)
            expect(f"{kind}: {size} bytes on the ingest URL get the proxy's 413", status == 413 and "X-Request-Id" not in headers, (status, headers))
        if kind == "apache":
            # Apache's limit is a rule scoped to the ingest URL: other routes of the
            # same vhost keep their own limits (nginx's are per location anyway).
            origin = base.removesuffix(PREFIX)
            for path in (f"{PREFIX}/v1/tenants/div-a/dashboard/login", "/other-app/upload"):
                status, headers = send(origin + path, b" " * (5 << 20))
                expect(f"{kind}: 5 MiB on {path} do not get the ingest limit", status != 413 or "X-Request-Id" in headers, (status, headers))
        stream = open_stream(f"{base}/v1/tenants/div-a/dashboard", cookie)
        sent = time.time()
        post(token, json.dumps([event(uuid7(), repo={"kind": "local"})]).encode())
        commit = next_commit(stream)
        stream.close()
        expect(f"{kind}: the stream is not buffered", commit["repo"] == {"kind": "local"} and time.time() - sent < 3, commit)
        dash = f"{base}/v1/tenants/div-a/dashboard"
        with urllib.request.urlopen(dash, timeout=5) as resp:
            expect(f"{kind}: the dashboard redirect keeps the prefix", resp.url == dash + "/" and resp.status == 200, resp.url)
        with urllib.request.urlopen(urllib.request.Request(f"{dash}/summary?days=30", headers={"Authorization": f"Bearer {reader}"}), timeout=5) as resp:
            expect(f"{kind}: the query string reaches the dashboard", json.load(resp)["days"] == 30)
        # Only ingest and dashboard are published (ADR 0026): the collector stamps
        # X-Request-Id on every answer, the web server's own 404 has none.
        for path in ("/v2/tenants/div-a/events", "/v1/tenants/div-a/other", "/livez", "/"):
            try:
                urllib.request.urlopen(base + path, timeout=5)
                expect(f"{kind}: {path} is not published", False)
            except urllib.error.HTTPError as err:
                expect(f"{kind}: {path} is not published", err.code == 404 and "X-Request-Id" not in err.headers, (err.code, dict(err.headers)))
    finally:
        subprocess.run(["podman", "rm", "-f", name], capture_output=True)


def scenario(container: str, port: str, work: Path) -> None:
    bin_dir = work / "bin"
    sh("go", "build", "-o", str(bin_dir) + "/", "./cmd/...")
    keys = work / "keys"
    keys.mkdir(mode=0o700)
    base = f"127.0.0.1:{port}/collector?sslmode=disable&connect_timeout=3"
    env = {**os.environ,
           "COLLECTOR_DB_DSN": f"postgres://collector_ingest:ingest@{base}",
           "COLLECTOR_DB_REPORTS_DSN": f"postgres://collector_reports:reports@{base}",
           "COLLECTOR_DB_MIGRATE_DSN": f"postgres://collector_migrate:migrate@{base}",
           "COLLECTOR_KEYS_DIR": str(keys), "COLLECTOR_JWT_ISSUER": "collector-e2e",
           "COLLECTOR_JWT_AUDIENCE": "collector-ingest", "COLLECTOR_LISTEN_ADDR": LISTEN,
           "COLLECTOR_INTERNAL_ADDR": INTERNAL, "COLLECTOR_RATE_LIMIT": "1000/s,1000"}
    admin = lambda *a: sh(str(bin_dir / "collector-admin"), *a, env=env)

    sh(str(bin_dir / "collector"), "migrate", env=env)
    admin("tenant", "add", "--slug", "div-a", "--name", "Division A")
    expect("keys init generates both keys", "generated" in admin("keys", "init"))
    expect("key files are 0400", all(oct(p.stat().st_mode & 0o777) == "0o400" for p in keys.iterdir()))
    token = admin("token", "issue", "--tenant", "div-a", "--source", "git-commit-sentinel", "--note", "e2e")
    other = admin("token", "issue", "--tenant", "div-a", "--source", "scriptrunner-commit-check")

    server = subprocess.Popen([str(bin_dir / "collector"), "serve"], env=env, stderr=subprocess.PIPE, text=True)
    try:
        wait_ready(server)
        first = uuid7()
        status, body, headers = post(token, json.dumps([event(first), event(uuid7())]).encode())
        expect("valid batch is accepted", status == 202 and body == {"accepted": 2, "duplicates": 0, "rejected": 0}, body)
        expect("trace id is echoed", headers.get("X-Request-Id") == "4bf92f3577b34da6a3ce929d0e0e4736", headers)
        status, body, _ = post(token, json.dumps([event(first)]).encode())
        expect("retry is a duplicate", status == 202 and body["duplicates"] == 1 and body["accepted"] == 0, body)
        status, body, _ = post(other, json.dumps([event(uuid7())]).encode())
        expect("wrong source is rejected", status == 202 and body["rejected"] == 1, body)
        status, body, _ = post(token, b'{"not":"an array"}')
        expect("non-array body is rejected", status == 202 and body["rejected"] == 1, body)
        status, body, _ = post(token, b"[" + b" " * (3 << 20) + b"]")
        expect("oversized body is rejected", status == 202 and body["rejected"] == 1, body)
        status, body, _ = post("not-a-token", b"[]")
        expect("bad token is 401", status == 401 and body["error"] == "unauthenticated", body)
        status, body, _ = post(token, b"[]", tenant="div-b")
        expect("other tenant is 403", status == 403, body)

        expect("email never stored", psql(container, "SELECT count(*) FROM event WHERE payload::text ILIKE '%example.com%'") == "0")
        expect("raw never holds the email", psql(container, "SELECT count(*) FROM rejected_event WHERE encode(raw, 'escape') ILIKE '%example.com%'") == "0")
        expect("identity is an hmac", psql(container, "SELECT DISTINCT actor_identity_scheme FROM event") == "hmac-sha256/k1")
        expect("findings stored", psql(container, "SELECT count(*) FROM finding") == "2")

        listed = [line.split() for line in admin("token", "list").splitlines()[1:]]
        jti = next(row[0] for row in listed if row[3] == "git-commit-sentinel")
        admin("token", "revoke", "--jti", jti)
        deadline = time.time() + 10
        while time.time() < deadline and post(token, b"[]")[0] != 401:
            time.sleep(0.2)
        expect("revoked token is refused within 10s", post(token, b"[]")[0] == 401)
        expect("other tokens keep working", post(other, b"[]")[0] == 202)

        psql(container, "UPDATE event SET ts = now() - interval '13 months' WHERE client_event_id = '" + first + "'")
        expect("retention deletes expired events", admin("retention", "run") == "deleted 1 events and 0 rejected events")
        expect("findings follow their event", psql(container, "SELECT count(*) FROM finding") == "1")

        exported = admin("person", "export", "--email", "dev@example.com").splitlines()
        expect("person export finds the remaining event", len(exported) == 1 and json.loads(exported[0])["identity_scheme"] == "hmac-sha256/k1", exported)
        expect("signing key rotates", "signing key k2 is now active" in admin("keys", "rotate", "--kind", "signing"))
        fresh = admin("token", "issue", "--tenant", "div-a", "--source", "git-commit-sentinel")
        deadline = time.time() + 10
        while time.time() < deadline and post(fresh, b"[]")[0] != 202:
            time.sleep(0.2)
        expect("token signed by the new key works", post(fresh, b"[]")[0] == 202)
        expect("token signed by the retired key still works", post(other, b"[]")[0] == 202)
        expect("person delete erases the events",
               admin("person", "delete", "--email", "DEV@example.com", "--yes", "--reason", "ticket-42") == "deleted 1 events")
        audit = admin("audit", "list")
        expect("the audit records the admin commands", all(c in audit for c in
               ("tenant add", "keys init", "token issue", "token revoke", "retention run", "person export", "keys rotate", "person delete")), audit)
        expect("the audit has the reason, never the email or a token",
               "ticket-42" in audit and "example.com" not in audit.lower() and token not in audit, audit)

        # Dashboard (ADR 0021, ADR 0022): sign-in cookie, summary, live stream.
        reader = admin("token", "issue", "--tenant", "div-a", "--scope", "reports:read", "--note", "e2e")
        dash = f"http://{LISTEN}/v1/tenants/div-a/dashboard"
        sign_in = urllib.request.Request(f"{dash}/login", data=f"token={reader}".encode(), method="POST",
                                         headers={"Content-Type": "application/x-www-form-urlencoded"})
        with urllib.request.urlopen(sign_in, timeout=10) as resp:
            cookie = resp.headers["Set-Cookie"]
        expect("sign-in sets a strict HttpOnly cookie", resp.status == 204 and cookie.startswith("__Secure-collector_dashboard=")
               and "HttpOnly" in cookie and "SameSite=Strict" in cookie and "Path" not in cookie, cookie)
        stream = open_stream(dash, cookie)
        expect("stream opens", stream.headers["X-Accel-Buffering"] == "no", stream.headers)
        post(fresh, json.dumps([event(uuid7(), email="dash@example.com", repo={"kind": "personal"})]).encode())
        commit = next_commit(stream)
        stream.close()
        expect("a stored event is streamed without identity", commit["repo"] == {"kind": "personal"} and commit["outcome"] == "warned"
               and "actor" not in commit and commit["findings"] == [{"rule": "subject-max-length", "level": "warn"}], commit)
        with urllib.request.urlopen(urllib.request.Request(f"{dash}/summary?days=7", headers={"Authorization": f"Bearer {reader}"}), timeout=10) as resp:
            summary = json.load(resp)
        expect("summary counts the stored event", summary["outcomes"]["warned"] == 1 and summary["repos"][0]["repo"] == {"kind": "personal"}, summary)
        try:
            urllib.request.urlopen(urllib.request.Request(f"{dash}/summary", headers={"Authorization": f"Bearer {fresh}"}), timeout=10)
            expect("an ingest token cannot read the dashboard", False)
        except urllib.error.HTTPError as err:
            expect("an ingest token cannot read the dashboard", err.code == 403, err.code)

        with urllib.request.urlopen(f"http://{INTERNAL}/debug/vars", timeout=2) as resp:
            metrics = json.load(resp)
        expect("metrics are exposed", metrics["collector_events_accepted"] == 3 and metrics["collector_breaker_state"] == "closed", metrics.get("collector_events_accepted"))

        # Reverse proxies (ADR 0026): the shipped include files in real web servers.
        for kind in PROXIES:
            proxy_checks(kind, work, fresh, cookie, reader)

        # Fault injection (ADR 0010): a stopped database opens the breaker, then it recovers.
        sh("podman", "pause", container)
        try:
            codes = [post(fresh, json.dumps([event(uuid7())]).encode())[0] for _ in range(6)]
        finally:
            sh("podman", "unpause", container)
        with urllib.request.urlopen(f"http://{INTERNAL}/debug/vars", timeout=2) as resp:
            state = json.load(resp)["collector_breaker_state"]
        expect("stopped database answers 503 and opens the breaker", set(codes) == {503} and state != "closed", (codes, state))
        deadline = time.time() + 30
        while time.time() < deadline and post(fresh, json.dumps([event(uuid7())]).encode())[0] != 202:
            time.sleep(1)
        expect("service recovers when the database is back", post(fresh, json.dumps([event(uuid7())]).encode())[0] == 202)
    finally:
        server.send_signal(signal.SIGTERM)
        try:
            code = server.wait(timeout=25)
        except subprocess.TimeoutExpired:
            server.kill()
            code = None
        logs = server.stderr.read() if server.stderr else ""
    expect("SIGTERM stops the server cleanly", code == 0, logs[-2000:])
    expect("logs never hold the email or the token", "example.com" not in logs.lower() and token not in logs and reader not in logs, "leak")


def main() -> int:
    name = f"collector-e2e-{os.getpid()}"
    password = secrets.token_hex(12)
    try:
        sh("podman", "run", "-d", "--name", name, "-e", f"POSTGRES_PASSWORD={password}", "-e", "POSTGRES_DB=collector",
           "-p", "127.0.0.1::5432", IMAGE)
        for _ in range(60):
            if subprocess.run(["podman", "exec", name, "pg_isready", "-U", "postgres", "-h", "127.0.0.1"], capture_output=True).returncode == 0:
                break
            time.sleep(1)
        roles = """
            CREATE ROLE collector_migrate LOGIN PASSWORD 'migrate';
            CREATE ROLE collector_ingest LOGIN PASSWORD 'ingest';
            CREATE ROLE collector_reports LOGIN PASSWORD 'reports';
            ALTER DATABASE collector OWNER TO collector_migrate;
            CREATE SCHEMA git_commit_sentinel_collector AUTHORIZATION collector_migrate;
            GRANT USAGE ON SCHEMA git_commit_sentinel_collector TO collector_ingest, collector_reports;
            ALTER ROLE collector_ingest SET statement_timeout = '5s';
            ALTER ROLE collector_ingest SET lock_timeout = '1s';
            ALTER ROLE collector_ingest SET idle_in_transaction_session_timeout = '10s';
            ALTER ROLE collector_reports SET statement_timeout = '30s';
        """
        sh("podman", "exec", name, "psql", "-U", "postgres", "-d", "collector", "-v", "ON_ERROR_STOP=1", "-c", roles)
        port = sh("podman", "port", name, "5432/tcp").splitlines()[0].rsplit(":", 1)[1]
        os.chdir(ROOT)
        with tempfile.TemporaryDirectory() as work:
            scenario(name, port, Path(work))
        log("all checks passed")
        return 0
    except (RuntimeError, AssertionError) as err:
        log(f"FAILED: {err}")
        return 1
    finally:
        subprocess.run(["podman", "rm", "-f", name], capture_output=True)


if __name__ == "__main__":
    sys.exit(main())
