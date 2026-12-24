# Reverse Proxy & Subpath Guide

Flintarr binds to loopback (`127.0.0.1:8989`) by default and relies on your reverse proxy for TLS termination and (optionally) authentication.

Annotated, ready-to-edit configs ship in [`examples/`](../examples/):

| Proxy | Sample file | Highlights |
| --- | --- | --- |
| **nginx** | [examples/nginx.conf](../examples/nginx.conf) | TLS 1.2/1.3, optional Basic Auth, `Remote-User` forward-auth, subpath block, `/metrics` lockdown |
| **Caddy** | [examples/Caddyfile](../examples/Caddyfile) | Automatic HTTPS, commented `basic_auth` / `forward_auth`, `handle_path` subpath, `/metrics` deny-external |
| **Traefik** | [examples/traefik.yml](../examples/traefik.yml) | Dynamic file provider + Docker labels, `forwardAuth`, `StripPrefix` vs `--base-path`, `/metrics` internal-only |

---

## Subpath Hosting (`--base-path`)

To host Flintarr under a subpath (for example `https://lab.example.com/flintarr`):

1. Set `--base-path /flintarr` (or `FLINTARR_BASE_PATH=/flintarr`).
2. Flintarr injects `<base href="/flintarr/">`, prefixes API calls with `/flintarr`, and uses relative asset paths (`./css/app.css`, `./manifest.json`, `./icon.svg`).
3. On the proxy side, **either** forward the prefix unchanged **or** strip the prefix with the proxy (do not double-strip!).

---

## Forward-Auth SSO (Authelia / Authentik / Pocket ID)

To trust the username header set by your reverse proxy:

1. Enable `FLINTARR_AUTH_MODE=header` (and optionally `FLINTARR_AUTH_HEADER=Remote-User`).
2. Set `FLINTARR_TRUSTED_PROXIES` to the exact IP/CIDR of your proxy (defaults to `127.0.0.1/32,::1/128`). Requests from untrusted peers are rejected with `401`.
3. Leave `/api/health` unauthenticated for Docker Compose and Uptime Kuma probes.

---

## Security Checklist

- **Keep `/metrics` internal-only.** Do not route `GET /metrics` through a public server block.
- **Gate `/calendar.ics` intentionally.** Calendar apps often cannot send Basic Auth headers; leave it gated (or use `?token=<auth-token>` in token auth mode) unless you explicitly pass `--allow-public-ics`.
- **Protect `/api/hooks/torrent-done`.** Set `--webhook-secret` if anything outside loopback can reach Flintarr.
