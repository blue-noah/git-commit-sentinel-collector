# git-commit-sentinel-collector behind Apache httpd 2.4 (ADR 0026).
# Include inside the HTTPS <VirtualHost>, never at server level:
#   Include conf.d/git-commit-sentinel-collector-apache.inc
# Needs mod_proxy, mod_proxy_http. Upstream: COLLECTOR_LISTEN_ADDR.
# Never log the Authorization header.

# --- 1. Ingest service -------------------------------------------------------
# URL for the senders (token events:write):
#   POST https://tools.example.com/git-commit-sentinel-collector/v1/tenants/division-a/events
ProxyPassMatch ^/git-commit-sentinel-collector/v1/(tenants/[a-z0-9-]+/events)$ http://127.0.0.1:18473/v1/$1 timeout=15
<LocationMatch "^/git-commit-sentinel-collector/v1/tenants/[a-z0-9-]+/events$">
    # Above the collector's 2 MiB: oversized batches get its 202 (ADR 0006).
    LimitRequestBody 4194304
</LocationMatch>

# --- 2. Dashboard (optional: remove to publish ingest only) -----------------
# URL for the readers (browser, token reports:read):
#   https://tools.example.com/git-commit-sentinel-collector/v1/tenants/division-a/dashboard/
# Live stream (SSE): unbuffered, before the general rule.
ProxyPassMatch ^/git-commit-sentinel-collector/v1/(tenants/[a-z0-9-]+/dashboard/stream)$ http://127.0.0.1:18473/v1/$1 timeout=15 flushpackets=on
ProxyPassMatch ^/git-commit-sentinel-collector/v1/(tenants/[a-z0-9-]+/dashboard(/.*)?)$ http://127.0.0.1:18473/v1/$1 timeout=15
ProxyPassReverse /git-commit-sentinel-collector/v1/ http://127.0.0.1:18473/v1/
