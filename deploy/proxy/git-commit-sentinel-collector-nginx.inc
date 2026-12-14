# git-commit-sentinel-collector behind nginx (ADR 0014, ADR 0026).
#
# Include it INSIDE the HTTPS server block:
#
#   server {
#       listen 443 ssl;
#       ...
#       include conf.d/git-commit-sentinel-collector-nginx.inc;
#   }
#
# The .inc suffix keeps it out of "include conf.d/*.conf"; at http level
# nginx refuses it ("location" directive is not allowed here).
# Keep the Authorization header out of log_format (the default leaves it out).
# Upstream: the collector's COLLECTOR_LISTEN_ADDR, 127.0.0.1:18473 by default.
# The collector ignores the prefix: its routes stay on /v1/.

# The dashboard stream is not buffered (ADR 0021); a regex location wins over
# the prefix one. The collector sends a heartbeat every 10 s, below the 15 s timeout.
location ~ ^/git-commit-sentinel-collector/(v1/tenants/[a-z0-9-]+/dashboard/stream)$ {
    proxy_pass http://127.0.0.1:18473/$1$is_args$args;
    proxy_http_version 1.1;
    proxy_set_header Connection "";
    proxy_buffering off;
    proxy_read_timeout 15s;
}

location /git-commit-sentinel-collector/ {
    proxy_pass http://127.0.0.1:18473/;
    proxy_http_version 1.1;
    proxy_set_header Connection "";
    proxy_read_timeout 15s;
    proxy_send_timeout 15s;
    # Above the collector's 2 MiB: oversized batches reach it and are recorded as rejected (ADR 0006).
    client_max_body_size 4m;
}
