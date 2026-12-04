#!/usr/bin/env python3
"""Fill the demo collector with plausible events, spread over the last 30 days.

Usage: DEMO_TOKEN_HOOK=<token> DEMO_TOKEN_SCRIPTRUNNER=<token> scripts/demo-seed.py [--events N]
Tokens come from the environment, not the command line, so they never show up in ps.
Called by `scripts/demo.zsh show`; only the standard library is used.
"""
import argparse
import json
import os
import random
import secrets
import sys
import time
import urllib.error
import urllib.request

ENDPOINT = "http://127.0.0.1:18473/v1/tenants/demo/events"
BATCH = 100
DAYS = 30

# Rules of git-commit-sentinel with the level they usually have.
WARN_RULES = ["header-length", "description-period", "body-blank-line"]
ERROR_RULES = ["type", "format", "description-empty"]
REMOTE_REPOS = [
    ("github.com", "blue-noah/git-commit-sentinel"),
    ("github.com", "blue-noah/git-commit-sentinel-collector"),
    ("bitbucket.example.com", "payments/ledger"),
    ("bitbucket.example.com", "payments/gateway"),
    ("bitbucket.example.com", "platform/infra"),
    ("bitbucket.example.com", "platform/observability"),
    ("bitbucket.example.com", "mobile/app"),
    ("gitlab.example.com", "data/pipelines"),
]
PEOPLE = [f"dev{i}@example.com" for i in range(1, 9)]


def log(message: str) -> None:
    print(f"seed: {message}", file=sys.stderr)


def uuid7(ms: int) -> str:
    """A UUIDv7 whose timestamp is ms (milliseconds since the epoch)."""
    raw = bytearray(ms.to_bytes(6, "big") + secrets.token_bytes(10))
    raw[6] = (raw[6] & 0x0F) | 0x70
    raw[8] = (raw[8] & 0x3F) | 0x80
    h = raw.hex()
    return f"{h[:8]}-{h[8:12]}-{h[12:16]}-{h[16:20]}-{h[20:]}"


def repo(rng: random.Random) -> dict:
    roll = rng.random()
    if roll < 0.1:
        return {"kind": "personal"}
    if roll < 0.15:
        return {"kind": "local"}
    host, path = rng.choice(REMOTE_REPOS)
    return {"kind": "remote", "host": host, "path": path}


def result(rng: random.Random) -> dict:
    roll = rng.random()
    if roll < 0.6:
        return {"outcome": "passed", "findings": []}
    warns = rng.sample(WARN_RULES, rng.choice([1, 1, 2]))
    findings = [{"rule": r, "level": "warn"} for r in warns]
    if roll < 0.85:
        return {"outcome": "warned", "findings": findings}
    findings.append({"rule": rng.choice(ERROR_RULES), "level": "error"})
    return {"outcome": "rejected", "findings": findings}


def event(rng: random.Random, now_ms: int, tool: str, installs: dict) -> dict:
    ms = now_ms - int(rng.random() ** 1.5 * DAYS * 86_400_000)  # more recent than old
    email = rng.choice(PEOPLE)
    return {
        "schema_version": 1,
        "event_id": uuid7(ms),
        "ts": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(ms / 1000)),
        "actor": {"email": email, "installation_id": installs[email]},
        "repo": repo(rng),
        "result": result(rng),
        "tool": {"name": tool, "version": "0.2.0"},
        "environment": {"git_version": "2.52.0", "os": rng.choice(["darwin", "linux", "windows"]), "arch": "arm64"},
    }


def post(token: str, events: list) -> dict:
    request = urllib.request.Request(
        ENDPOINT,
        data=json.dumps(events).encode(),
        method="POST",
        headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json"},
    )
    try:
        with urllib.request.urlopen(request, timeout=10) as response:
            return json.load(response)
    except urllib.error.HTTPError as err:
        raise SystemExit(f"ERROR: the collector answered {err.code}: {err.read().decode(errors='replace')}") from err
    except urllib.error.URLError as err:
        raise SystemExit(f"ERROR: cannot reach {ENDPOINT}: {err.reason}; is the demo up?") from err


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("--events", type=int, default=400, help="events to send (default 400)")
    args = parser.parse_args()
    tokens = {
        "git-commit-sentinel": os.environ.get("DEMO_TOKEN_HOOK", ""),
        "scriptrunner-commit-check": os.environ.get("DEMO_TOKEN_SCRIPTRUNNER", ""),
    }
    missing = [name for name, value in (("DEMO_TOKEN_HOOK", tokens["git-commit-sentinel"]),
                                        ("DEMO_TOKEN_SCRIPTRUNNER", tokens["scriptrunner-commit-check"])) if not value]
    if missing:
        print(f"ERROR: set {', '.join(missing)} (ingest tokens of tenant demo)", file=sys.stderr)
        return 2

    rng = random.Random()
    now_ms = int(time.time() * 1000)
    installs = {email: uuid7(now_ms - 40 * 86_400_000) for email in PEOPLE}
    by_tool: dict[str, list] = {name: [] for name in tokens}
    for _ in range(args.events):
        tool = "git-commit-sentinel" if rng.random() < 0.8 else "scriptrunner-commit-check"
        by_tool[tool].append(event(rng, now_ms, tool, installs))

    totals = {"accepted": 0, "duplicates": 0, "rejected": 0}
    for tool, events in by_tool.items():
        for start in range(0, len(events), BATCH):
            counts = post(tokens[tool], events[start:start + BATCH])
            for key in totals:
                totals[key] += counts.get(key, 0)
        log(f"{len(events)} events from {tool}")
    log(f"accepted {totals['accepted']}, duplicates {totals['duplicates']}, rejected {totals['rejected']}")
    return 0 if totals["rejected"] == 0 else 1


if __name__ == "__main__":
    sys.exit(main())
