# git-commit-sentinel-collector behind nginx (ADR 0026).
# Include inside the HTTPS server block, never at http level:
#   include conf.d/git-commit-sentinel-collector-nginx.inc;
# Upstream: COLLECTOR_LISTEN_ADDR. Never log the Authorization header.

# --- 1. Ingest service -------------------------------------------------------
# URL for the senders (token events:write):
#   POST https://tools.example.com/git-commit-sentinel-collector/v1/tenants/division-a/events
location ~ ^/git-commit-sentinel-collector/v1/(tenants/[a-z0-9-]+/events)$ {
    proxy_pass http://127.0.0.1:18473/v1/$1$is_args$args;
    proxy_http_version 1.1;
    proxy_set_header Connection "";
    proxy_read_timeout 15s;
    proxy_send_timeout 15s;
    # Above the collector's 2 MiB: oversized batches get its 202 (ADR 0006).
    client_max_body_size 4m;
}

# --- 2. Dashboard (optional: remove to publish ingest only) -----------------
# URL for the readers (browser, token reports:read):
#   https://tools.example.com/git-commit-sentinel-collector/v1/tenants/division-a/dashboard/
# Live stream (SSE): unbuffered, before the general rule.
location ~ ^/git-commit-sentinel-collector/v1/(tenants/[a-z0-9-]+/dashboard/stream)$ {
    proxy_pass http://127.0.0.1:18473/v1/$1$is_args$args;
    proxy_http_version 1.1;
    proxy_set_header Connection "";
    proxy_buffering off;
    proxy_read_timeout 15s;
}
location ~ ^/git-commit-sentinel-collector/v1/(tenants/[a-z0-9-]+/dashboard(/.*)?)$ {
    proxy_pass http://127.0.0.1:18473/v1/$1$is_args$args;
    proxy_http_version 1.1;
    proxy_set_header Connection "";
    proxy_read_timeout 15s;
}
