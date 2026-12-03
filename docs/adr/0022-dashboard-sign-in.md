# 22. Dashboard sign-in

## Status

Accepted

## Context

The dashboard is opened in a browser. `EventSource` cannot send an `Authorization` header, and a token in the URL ends up in proxy logs and browser history. Readers already have `reports:read` tokens (ADR 0005).

## Decision

- Sign-in form: the reader pastes a `reports:read` token for that tenant. The collector verifies it like any token (signature, expiry, revocation, tenant, scope) and stores it in a cookie.
- Cookie `__Secure-collector_dashboard`: `HttpOnly`, `Secure`, `SameSite=Strict`, no `Domain`, no `Path`: the browser scopes it to `…/v1/tenants/{tenant}/dashboard`, whatever the reverse proxy prefix. One cookie per tenant.
- Lifetime: 8 hours, or less if the token expires first. No server-side session: every request verifies the token again, so a revocation applies at the next request, and any instance can serve it.
- The dashboard routes also accept `Authorization: Bearer`, for scripts.
- `POST` routes refuse requests whose `Sec-Fetch-Site` is `cross-site`.
- Responses: `Content-Security-Policy: default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'`, `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`; `Cache-Control: no-store` on data.
- The token is never logged nor echoed in a page.

## Consequences

- No new dependency and no session table: the cookie is the token.
- Logout clears the cookie; to cut off a stolen cookie, revoke the token.
- `Secure` cookies are accepted on `http://localhost` by Chrome and Firefox, so the local demo works there; Safari needs HTTPS.
