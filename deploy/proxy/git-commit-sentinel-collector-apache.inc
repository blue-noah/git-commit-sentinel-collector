# Reverse proxy (ADR 0014). The collector ignores the prefix: routes stay on /v1/.
# Keep the Authorization header out of LogFormat.
# The body limit stays above the collector's 2 MiB: oversized batches must reach it (ADR 0006).
# The dashboard stream must not be buffered (ADR 0021); more specific first.
ProxyPassMatch   ^/git-commit-sentinel-collector/(v1/tenants/[a-z0-9-]+/dashboard/stream)$ http://127.0.0.1:18473/$1 timeout=15 flushpackets=on
ProxyPass        /git-commit-sentinel-collector/ http://127.0.0.1:18473/ timeout=15
ProxyPassReverse /git-commit-sentinel-collector/ http://127.0.0.1:18473/
<Location /git-commit-sentinel-collector/>
  LimitRequestBody 4194304
</Location>
