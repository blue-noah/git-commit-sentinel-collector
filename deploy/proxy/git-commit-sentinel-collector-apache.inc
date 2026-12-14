# git-commit-sentinel-collector behind Apache httpd 2.4 (ADR 0014, ADR 0026).
#
# Include it INSIDE the HTTPS virtual host, never at server level:
#
#   <VirtualHost *:443>
#       ...
#       Include conf.d/git-commit-sentinel-collector-apache.inc
#   </VirtualHost>
#
# The .inc suffix keeps it out of "IncludeOptional conf.d/*.conf".
# Needs mod_proxy and mod_proxy_http. Keep the Authorization header out of LogFormat.
# Upstream: the collector's COLLECTOR_LISTEN_ADDR, 127.0.0.1:18473 by default.
# The collector ignores the prefix: its routes stay on /v1/.

# The dashboard stream is not buffered (ADR 0021); more specific first.
# The collector sends a heartbeat every 10 s, below the 15 s timeout.
ProxyPassMatch   ^/git-commit-sentinel-collector/(v1/tenants/[a-z0-9-]+/dashboard/stream)$ http://127.0.0.1:18473/$1 timeout=15 flushpackets=on
ProxyPass        /git-commit-sentinel-collector/ http://127.0.0.1:18473/ timeout=15
ProxyPassReverse /git-commit-sentinel-collector/ http://127.0.0.1:18473/

# Above the collector's 2 MiB: oversized batches reach it and are recorded as rejected (ADR 0006).
<Location /git-commit-sentinel-collector/>
    LimitRequestBody 4194304
</Location>
