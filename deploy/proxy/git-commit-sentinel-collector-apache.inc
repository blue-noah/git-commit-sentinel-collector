# git-commit-sentinel-collector behind Apache httpd 2.4 (ADR 0026).
# Include inside the HTTPS <VirtualHost>, never at server level:
#   Include conf.d/git-commit-sentinel-collector-apache.inc
# Needs mod_proxy, mod_proxy_http; mod_rewrite is optional (without it, no body limit: section 3).
# Upstream: COLLECTOR_LISTEN_ADDR.
# Never log the Authorization header.

# --- 1. Ingest service -------------------------------------------------------
# URL for the senders (token events:write):
#   POST https://tools.example.com/git-commit-sentinel-collector/v1/tenants/division-a/events
ProxyPassMatch ^/git-commit-sentinel-collector/v1/(tenants/[a-z0-9-]+/events)$ http://127.0.0.1:18473/v1/$1 timeout=15
<LocationMatch "^/git-commit-sentinel-collector/v1/tenants/[a-z0-9-]+/events$">
    # mod_proxy ignores it: the 413 above 4 MiB is section 3. Between the
    # collector's 2 MiB and 4 MiB, oversized batches get its 202 (ADR 0006).
    LimitRequestBody 4194304
</LocationMatch>

# --- 2. Dashboard (optional: remove to publish ingest only) -----------------
# URL for the readers (browser, token reports:read):
#   https://tools.example.com/git-commit-sentinel-collector/v1/tenants/division-a/dashboard/
# Live stream (SSE): unbuffered, before the general rule.
ProxyPassMatch ^/git-commit-sentinel-collector/v1/(tenants/[a-z0-9-]+/dashboard/stream)$ http://127.0.0.1:18473/v1/$1 timeout=15 flushpackets=on
ProxyPassMatch ^/git-commit-sentinel-collector/v1/(tenants/[a-z0-9-]+/dashboard(/.*)?)$ http://127.0.0.1:18473/v1/$1 timeout=15
ProxyPassReverse /git-commit-sentinel-collector/v1/ http://127.0.0.1:18473/v1/

# --- 3. Body limit (mod_proxy ignores LimitRequestBody) ----------------------
# 413 above 4 MiB, only on the ingest URL. Skipped if mod_rewrite is not loaded.
<IfModule rewrite_module>
    <LocationMatch "^/git-commit-sentinel-collector/v1/tenants/[a-z0-9-]+/events$">
        <If "%{HTTP:Content-Length} -gt 4194304">
            RewriteEngine On
            RewriteRule ^ - [R=413,L]
        </If>
    </LocationMatch>
</IfModule>
