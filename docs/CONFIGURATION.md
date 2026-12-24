# Configuration Reference

Every Flintarr CLI flag has a matching `FLINTARR_*` environment variable. Precedence is strictly:

**built-in default < environment variable < CLI flag**

Run `flintarr -h` to print the same flag list directly from your installed binary.

---

## CLI Flags & Environment Variables

| Flag | Env var | Default | Purpose |
| --- | --- | --- | --- |
| `--listen` | `FLINTARR_LISTEN` | `127.0.0.1:8989` | HTTP bind address (`0.0.0.0:8989` inside Docker) |
| `--watchlist` | `FLINTARR_WATCHLIST` | `/etc/flexget/watchlist.yml` | FlexGet watchlist — the source of truth |
| `--secrets` | `FLINTARR_SECRETS` | `/etc/flexget/secrets.yml` | Transmission / WebDAV / notify credentials (`0600`) |
| `--cache` | `FLINTARR_CACHE` | `/var/lib/flexget/flintarr-cache.json` | Metadata cache |
| `--state` | `FLINTARR_STATE` | `/var/lib/flexget/flintarr-state.json` | UI state (profiles, blocklist, wanted movies) |
| `--media-mount` | `FLINTARR_MEDIA_MOUNT` | `/mnt/nas/media` | Local read-only mount of the media share, for scanning |
| `--router-media` | `FLINTARR_ROUTER_MEDIA` | `/mnt/media` | Media root as seen by Transmission (path templates, confined targets, `media_root` in `/api/health`) |
| `--webdav-prefix` | `FLINTARR_WEBDAV_PREFIX` | `/media/` | WebDAV path prefix everything is confined beneath (`webdav.prefix` in `secrets.yml` overrides it when set) |
| `--flexget-ctl` | `FLINTARR_FLEXGET_CTL` | `/usr/local/bin/flexget-ctl` | Validated watchlist writer |
| `--rescan-webhook` | `FLINTARR_RESCAN_WEBHOOK` | *(empty)* | Optional HTTP POST URL notified on torrent completion / rename |
| `--subtitle-langs` | `FLINTARR_SUBTITLE_LANGS` | `eng` | Preferred subtitle languages, comma-separated ISO 639-2/639-1 |
| `--web-dir` | `FLINTARR_WEB_DIR` | *(empty)* | Serve the frontend from disk instead of `go:embed` (dev only) |
| `--refresh` | `FLINTARR_REFRESH` | `6h` | Metadata refresh interval |
| `--transmission-web-url` | `FLINTARR_TRANSMISSION_WEB_URL` | *(empty)* | Transmission web UI URL for queue deep-links |
| `--base-path` | `FLINTARR_BASE_PATH` | *(empty)* | URL subpath prefix (e.g. `/flintarr`) for reverse-proxy subpath hosting |
| `--webhook-secret` | `FLINTARR_WEBHOOK_SECRET` | *(empty)* | HMAC-SHA256 secret; inbound webhooks must carry `X-Flintarr-Signature-256` |
| `--auth-mode` | `FLINTARR_AUTH_MODE` | `none` | Built-in auth: `none` \| `header` \| `token` |
| `--auth-header` | `FLINTARR_AUTH_HEADER` | `Remote-User` | Header carrying the authenticated username when `--auth-mode=header` |
| `--auth-token` | `FLINTARR_AUTH_TOKEN` | *(empty)* | Shared secret for `--auth-mode=token` (login via `POST /api/auth/login`) |
| `--api-key` | `FLINTARR_API_KEY` | *(auto-generated in `state.json`)* | Override API key for Sonarr/Radarr/Prowlarr/Bazarr compatibility endpoints |
| `--trusted-proxies` | `FLINTARR_TRUSTED_PROXIES` | `127.0.0.1/32,::1/128` | Comma-separated CIDRs permitted to set `X-Forwarded-For` / auth headers |
| `--metrics` | `FLINTARR_ENABLE_METRICS` | `false` | Serve Prometheus text-format metrics at `GET /metrics` |
| `--allow-public-ics` | `FLINTARR_ALLOW_PUBLIC_ICS` | `false` | Allow unauthenticated `GET /calendar.ics` subscriptions |
| `--storage-mode` | `FLINTARR_STORAGE_MODE` | `auto` | Media storage backend: `auto` \| `webdav` \| `local` (`auto` preserves WebDAV when configured, otherwise uses local FS) |
| `--hardlinks` | `FLINTARR_HARDLINKS` | `true` | Prefer hardlinks on local storage (falls back to atomic copy on `EXDEV`, never moving active seeds) |
| `--download-path-map` | `FLINTARR_DOWNLOAD_PATH_MAP` | *(empty)* | Comma-separated `remote=local` path prefix mappings for Docker download clients (e.g. `/downloads=/data/downloads`) |
| `--downloader` | `FLINTARR_DOWNLOADER` | `auto` | Download client backend: `auto` \| `transmission` \| `qbittorrent` (`auto` prefers Transmission when configured) |
| `--indexers` | `FLINTARR_INDEXERS` | *(empty)* | Optional path to a YAML file defining user-configured Torznab, RSS, or JSON indexers (see `examples/indexers.yml.example`) |
| `--version` | — | — | Print version, commit, and build date, then exit |

---

## One-Shot Sonarr / Radarr Migration (`flintarr import`)

Import existing libraries directly from live Sonarr v3 and/or Radarr v3 instances without overwriting existing Flintarr entries:

```bash
# Preview changes without modifying any files
flintarr import \
  --sonarr-url http://127.0.0.1:8989 --sonarr-api-key YOUR_SONARR_KEY \
  --radarr-url http://127.0.0.1:7878 --radarr-api-key YOUR_RADARR_KEY \
  --watchlist /etc/flexget/watchlist.yml \
  --state /var/lib/flexget/flintarr-state.json \
  --dry-run

# Run for real (drop --dry-run)
```

---

## `secrets.yml`

Keep `secrets.yml` owned by the service user with mode `0600`. Never commit a real secrets file.

```yaml
# Configure transmission OR qbittorrent (or both and select with --downloader)
transmission:
  host: 127.0.0.1
  port: 9091
  user: CHANGE_ME
  pass: CHANGE_ME

# qbittorrent:
#   url: http://127.0.0.1:8080
#   user: admin
#   pass: CHANGE_ME

webdav:
  url: https://dav.example.com
  user: CHANGE_ME
  pass: CHANGE_ME
  prefix: /media                 # optional; overrides --webdav-prefix

notify:
  type: ntfy                     # "ntfy" | "discord" | "webhook" | "apprise" | "" to disable
  url: https://ntfy.example.com/topic
  # secret: CHANGE_ME_HMAC_SECRET  # optional HMAC-SHA256 signing key
```

A fully annotated template lives at [examples/secrets.yml.example](../examples/secrets.yml.example).

---

## `watchlist.yml`

Shared directly with FlexGet so `flexget.timer` and the Flintarr UI always agree. Copy [examples/watchlist.yml.example](../examples/watchlist.yml.example) for a starter with feeds, fansub groups, quality floors, `begin:` watermarks, and per-season monitoring.

---

## `flexget-ctl` Environment Variables

`scripts/flexget-ctl` is invoked by Flintarr inside a process-group-isolated subprocess and reads all filesystem paths from environment variables:

| Variable | Default | Purpose |
| --- | --- | --- |
| `FLINTARR_WATCHLIST` | `/etc/flexget/watchlist.yml` | Watchlist the tool reads and writes |
| `FLINTARR_CONFIG` | `/var/lib/flexget/config.yml` | Generated FlexGet config |
| `FLINTARR_DB` | `/var/lib/flexget/db-config.sqlite` | FlexGet history database |
| `FLINTARR_SECRETS` | `/etc/flexget/secrets.yml` | Secrets file referenced by the generated config |
| `FLINTARR_FLEXGET_BIN` | `/opt/flexget/venv/bin/flexget` | FlexGet executable (falls back to `PATH`) |
| `FLINTARR_MEDIA_MOUNT` | `/mnt/nas/media` | Local media root used for on-disk checks |
| `FLINTARR_MEDIA_ROOT` | `/mnt/media` | Media root used when building path templates |
| `FLINTARR_SERVICE_USER` | `flexget` | Owner applied to files the tool writes |

---

## Notifications & HMAC Signing

Configure the `notify:` block in `secrets.yml` (or through the UI under **Settings**):

| Type | `url` value | Payload |
| --- | --- | --- |
| `ntfy` | Topic URL (e.g. `https://ntfy.sh/mytopic`) | Plain text with `Title` header |
| `discord` | Discord channel webhook URL | JSON `{"content": ...}` |
| `webhook` | Any HTTP endpoint | Generic JSON (`event`, `title`, `body`, `timestamp`) |
| `apprise` | Apprise API `/notify/<key>` URL | JSON (`title`, `body`, `type`) |

When `notify.secret` is set, outbound payloads include an HMAC-SHA256 hex signature in `X-Flintarr-Signature-256: sha256=<hex>`. Inbound webhooks (`/api/hooks/torrent-done`) verify the same header (or `Authorization: Bearer <secret>`) when `--webhook-secret` is configured.

---

## Optional Auth & Prometheus Metrics

Auth is **disabled** by default (`--auth-mode none`) because Flintarr binds loopback and expects a reverse proxy. Two opt-in modes are built in:

- **`header`** — trusts a username header (default `Remote-User`, configurable with `--auth-header`) injected by Authelia, Authentik, Caddy, or Traefik. Honored **only** from `--trusted-proxies` CIDRs.
- **`token`** — shared secret (`--auth-token`). Supports `Authorization: Bearer <token>` and a built-in login form (`POST /api/auth/login` / `POST /api/auth/logout`) with a bounded 10/min rate limiter.

Enable Prometheus metrics with `--metrics` (or `FLINTARR_ENABLE_METRICS=true`). Keep `GET /metrics` internal-only — see [REVERSE-PROXY.md](REVERSE-PROXY.md).

---

## Companion Apps (`*arr` API Compatibility)

Flintarr exposes clean-room **Sonarr v3**, **Radarr v3**, **Prowlarr v1**, and **Bazarr v1** compatibility APIs from the same binary so mobile controllers and dashboards (**Atrium**, **LunaSea**, **nzb360**, **Overseerr/Jellyseerr**, **Homepage**) can connect using just a **URL + API Key** (`X-Api-Key` header or `?apikey=` query param):

| Service | Base URL | Backed By |
| --- | --- | --- |
| **Sonarr** | `http://<host>:8989/sonarr` | Watchlist (Anime + TV), episodes, calendar, wanted, queue, rename, commands |
| **Radarr** | `http://<host>:8989/radarr` | Movies library, upgrades, calendar, wanted, queue, rename, commands |
| **Prowlarr** | `http://<host>:8989/prowlarr` | 8 built-in keyless indexers, enable/disable toggles, stats, central search, Torznab XML (`/prowlarr/all/api`) |
| **Bazarr** | `http://<host>:8989/bazarr` | Keyless OpenSubtitles v3 search/download, disk sidecar detection, missing badges |
| **Seerr / Jellyseerr** | `http://<host>:8989/seerr` | Keyless Discover/Search feeds, artwork proxy, and one-tap movie/TV/anime requests |

Find or regenerate your API key under **Settings → System → Companion Apps**, or pin it via `--api-key` / `FLINTARR_API_KEY`. Compatibility endpoints authenticate with `X-Api-Key` even when web UI `--auth-mode=token|header` is enabled.

---

## Backup Export & Restore

- `GET /api/backup` — downloads a redacted JSON backup of `watchlist.yml` and UI state (`notify.url` and `notify.secret` are replaced with `[REDACTED]`).
- `POST /api/backup/restore` — validates and restores a previously exported JSON backup atomically, preserving existing redacted notification credentials. Also available as **Import JSON** in **Settings**.

---

## Systemd Installation (Linux)

```bash
# Create the service user if you don't already run FlexGet as one:
sudo useradd --system --home /var/lib/flexget --shell /usr/sbin/nologin flexget
sudo install -d -o flexget -g flexget -m 0750 /etc/flexget /var/lib/flexget
sudo install -o flexget -g flexget -m 0600 examples/secrets.yml.example /etc/flexget/secrets.yml
sudo install -o flexget -g flexget -m 0640 examples/watchlist.yml.example /etc/flexget/watchlist.yml
sudoedit /etc/flexget/secrets.yml

sudo install -m 0644 examples/flintarr.service /etc/systemd/system/flintarr.service
sudo systemctl daemon-reload
sudo systemctl enable --now flintarr.service
journalctl -u flintarr.service -f
```

## Build From Source & `go install`

```bash
# go install (Go 1.22+)
go install github.com/andreisugu/flintarr/cmd/flintarr@latest

# Build from source
git clone https://github.com/andreisugu/flintarr.git
cd flintarr
make build   # CGO_ENABLED=0 static binary at bin/flintarr
make test    # CGO_ENABLED=0 test suite
make dev     # serve ./web live from disk on :8990
```
