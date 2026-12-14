# 26. Reverse proxy configuration as files to include

## Status

Accepted

## Context

The collector is published by a web server that someone else maintains (ADR 0014). The proxy settings are not generic: prefix, stream without buffering (ADR 0021), body limit above 2 MiB (ADR 0006), timeouts above the heartbeat. Written by hand from the manual they drift from what the collector expects. The web server can be Apache httpd or nginx.

## Decision

- The repository ships one file per web server in `deploy/proxy/`: `git-commit-sentinel-collector-apache.inc` and `git-commit-sentinel-collector-nginx.inc`. Every release attaches them, with their checksums in `SHA256SUMS`.
- Each file has two sections, each publishing its routes by name, API version included: the ingest service (`/v1/tenants/{tenant}/events`) and the dashboard with its stream (`/v1/tenants/{tenant}/dashboard…`), which can be removed. Nothing else under the prefix reaches the collector.
- Each file holds only what goes inside the HTTPS virtual host. The web server's maintainer includes it there; the `.inc` suffix keeps it out of the `conf.d/*.conf` loaded at server level.
- Two documented ways: copy the file into the web server's configuration, or include it from a root-owned directory, `/opt/git-commit-sentinel-collector/proxy/`, replaced at each upgrade.
- The end-to-end test runs both files in Apache and nginx containers: prefix, oversized body, live stream.

## Consequences

- A proxy change is a reviewed change in this repository and reaches the web servers with a release.
- Whoever writes the included file controls the web server: the directory is never the service user's.
- The files point at `127.0.0.1:18473`; a different `COLLECTOR_LISTEN_ADDR` means editing the copy.
- The 4 MiB body limit of the ingest URL: nginx uses `client_max_body_size`; Apache uses an `<If>` on `Content-Length` with `mod_rewrite`, because `LimitRequestBody` does not apply to proxied requests. Without `mod_rewrite` Apache has no limit, and chunked bodies without `Content-Length` are not covered: the collector bounds what it reads.
