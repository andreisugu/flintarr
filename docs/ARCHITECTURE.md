# Flintarr Architecture

## Design Goals
1. **Ultra-Low Resource Footprint:** A single static binary runs comfortably on a 1 GB RAM host at ~11–16 MB steady RSS, with no containers and no sidecar services. `MemoryMax` headroom is needed only for brief child `flexget-ctl check-file` Python bursts. An optional ~15 MB non-root Docker image is published for teams that prefer container deployment.
2. **Single Source of Truth:** `/etc/flexget/watchlist.yml` drives both scheduled FlexGet polling (`flexget.timer`, 0 MB idle) and the Flintarr UI. Reads are lock-free; mutations serialize on `writeMu` and validate a temp file via process-group-isolated `flexget-ctl check-file` before atomic rename.
3. **Lock-Free I/O:** Slow media-mount folder scans in `metadata.Manager.RescanDisk` and targeted `RescanSeries` execute outside mutexes so HTTP requests never block on network storage.
4. **Zero API Keys & Zero Build Pipeline:** Keyless AniList GraphQL, TVMaze REST, TheXEM, OpenSubtitles v3 Stremio, and 8 torrent indexers. Frontend uses native ES modules embedded via `go:embed`.

## Runtime Configuration
Every deployment-specific path is a flag with a matching `FLINTARR_*` environment variable; nothing is hardcoded in request handlers. Precedence: **default < env var < CLI flag**.

| Flag | Env var | Default | Consumed by |
| --- | --- | --- | --- |
| `--listen` | `FLINTARR_LISTEN` | `127.0.0.1:8989` | `server.New` HTTP bind |
| `--watchlist` | `FLINTARR_WATCHLIST` | `/etc/flexget/watchlist.yml` | `watchlist.Store` reads and validated writes |
| `--secrets` | `FLINTARR_SECRETS` | `/etc/flexget/secrets.yml` | `config.LoadSecrets` (Transmission, WebDAV, notify) |
| `--cache` | `FLINTARR_CACHE` | `/var/lib/flexget/flintarr-cache.json` | `metadata.Manager` snapshot |
| `--state` | `FLINTARR_STATE` | `/var/lib/flexget/flintarr-state.json` | `state.Store` (profiles, custom formats, blocklist, settings) |
| `--media-mount` | `FLINTARR_MEDIA_MOUNT` | `/mnt/nas/media` | Local read-only mount used by the on-disk scanner and subtitle sidecar placement |
| `--router-media` | `FLINTARR_ROUTER_MEDIA` | `/mnt/media` | Transmission target confinement, `path` templates written into the watchlist, and `media_root` in `/api/health` |
| `--webdav-prefix` | `FLINTARR_WEBDAV_PREFIX` | `/media/` | Confinement root for WebDAV `MOVE`/`PUT`/`DELETE`; a non-empty `webdav.prefix` in `secrets.yml` overrides it |
| `--flexget-ctl` | `FLINTARR_FLEXGET_CTL` | `/usr/local/bin/flexget-ctl` | Process-group-isolated wrapper in `internal/flexget` |
| `--rescan-webhook` | `FLINTARR_RESCAN_WEBHOOK` | *(empty)* | Optional HTTP POST URL fired on torrent completion and rename; empty disables it |
| `--subtitle-langs` | `FLINTARR_SUBTITLE_LANGS` | `eng` | Preferred subtitle languages, comma-separated ISO 639-2/639-1, in priority order |
| `--web-dir` | `FLINTARR_WEB_DIR` | *(empty)* | Serves the frontend from disk instead of the `go:embed` bundle (dev only) |
| `--refresh` | `FLINTARR_REFRESH` | `6h` | Metadata refresh ticker |
| `--transmission-web-url` | `FLINTARR_TRANSMISSION_WEB_URL` | *(empty)* | Transmission web UI base URL for queue deep-links in the frontend |
| `--base-path` | `FLINTARR_BASE_PATH` | *(empty)* | URL prefix (e.g. `/flintarr`) under which all routes and assets are served; used for reverse-proxy subpath hosting |
| `--webhook-secret` | `FLINTARR_WEBHOOK_SECRET` | *(empty)* | HMAC-SHA256 key; when set, inbound webhooks must carry a valid `X-Flintarr-Signature-256` header |
| `--auth-mode` | `FLINTARR_AUTH_MODE` | `none` | Built-in auth mode: `none` \| `header` \| `token` |
| `--auth-header` | `FLINTARR_AUTH_HEADER` | `Remote-User` | Header carrying the authenticated username when `--auth-mode=header` |
| `--auth-token` | `FLINTARR_AUTH_TOKEN` | *(empty)* | Shared secret for `--auth-mode=token` |
| `--trusted-proxies` | `FLINTARR_TRUSTED_PROXIES` | `127.0.0.1/32,::1/128` | Comma-separated CIDRs permitted to set `X-Forwarded-For` and auth headers |
| `--metrics` | `FLINTARR_ENABLE_METRICS` | `false` | Exposes Prometheus text-format metrics at `GET /metrics` |
| `--allow-public-ics` | `FLINTARR_ALLOW_PUBLIC_ICS` | `false` | Permits unauthenticated `GET /calendar.ics` subscriptions |
| `--version` | — | — | Prints version, commit, and build date, then exits |

`scripts/flexget-ctl` mirrors the same knobs through environment variables, so it stays usable outside the reference layout: `FLINTARR_WATCHLIST`, `FLINTARR_CONFIG`, `FLINTARR_DB`, `FLINTARR_SECRETS`, `FLINTARR_FLEXGET_BIN`, `FLINTARR_MEDIA_MOUNT`, `FLINTARR_MEDIA_ROOT`, and `FLINTARR_SERVICE_USER`.

## Privilege & Network Boundary
- Runs unprivileged as a dedicated service user that owns the watchlist, secrets file, and state/cache directory; membership in `systemd-journal` is for read-only log viewing only. No `sudo` required at runtime. The Docker image runs as UID/GID 1000 (`flintarr:flintarr`) with a read-only rootfs, `no-new-privileges`, and all capabilities dropped.
- Binds to loopback by default (`127.0.0.1:8989`); expose it through an authenticating reverse proxy when remote access is needed. The Docker image defaults to `0.0.0.0:8989` inside the container network.
- Transmission destination paths are strictly confined beneath the configured media root (`--router-media`, default `/mnt/media`).
- WebDAV `MOVE`/`PUT`/`DELETE` paths are strictly confined beneath the configured prefix (`--webdav-prefix`, default `/media/`), and renames skip any file actively seeding in Transmission.
- Subtitle downloads land only beside their episode inside `--media-mount`, using the language preference order from `--subtitle-langs`.
- `--rescan-webhook` is an outbound POST only; Flintarr never accepts commands from it. An empty value disables outbound notifications entirely.
- Secrets (`secrets.yml`, notification webhook URLs) are redacted from `/api/backup` and never echoed in logs.
- `flexget-ctl` children run in their own process group and are terminated as a group on timeout or shutdown, so a stuck Python validation cannot orphan helpers.

## Middleware Boundaries
Request processing flows through a small, ordered middleware chain in `internal/server`:

1. **Base-path router** — when `--base-path` is set, every route (frontend assets, API, `/calendar.ics`, `/metrics`) is registered under that prefix. Asset URLs in the frontend are relative, so the SPA works under any prefix without recompilation.
2. **Trusted-proxy gate** — `X-Forwarded-For` and auth headers are honored only when the immediate peer matches a `--trusted-proxies` CIDR (default loopback). This prevents header spoofing from untrusted clients.
3. **Auth middleware** — behavior depends on `--auth-mode`:
   - `none`: no-op; the deployment is expected to sit behind an authenticating proxy.
   - `header`: reads the username from `--auth-header` (default `Remote-User`); rejected if absent or if the peer is not a trusted proxy.
   - `token`: requires a valid session cookie issued by `POST /api/auth/login` (which checks `--auth-token`); `POST /api/auth/logout` clears it.
4. **Webhook HMAC verification** — for inbound webhook endpoints (e.g. `/api/hooks/torrent-done`), when `--webhook-secret` is set the raw request body's HMAC-SHA256 hex digest must match the `X-Flintarr-Signature-256` header.
5. **Metrics gate** — `GET /metrics` is registered only when `--metrics` is enabled. It is the operator's responsibility to keep it off public proxy routes; all example proxy configs document this.
6. **Public ICS gate** — `/calendar.ics` requires auth unless `--allow-public-ics` is set, since calendar subscribers frequently cannot send credentials.

## HTTP API Contract
- `GET  /api/health`                         Service, version, media root, mount, disk gauge, WebDAV, wanted counts & cache health
- `GET  /api/dashboard`                      Aggregated series, metadata, disk, queue & counts
- `GET  /api/calendar?from=&to=`             Calendar episodes merged with disk & download state
- `GET  /calendar.ics`                       Subscribable iCalendar feed (auth-gated unless `--allow-public-ics`)
- `GET  /api/series`                         All series (monitored, unmonitored, profiles, tags, monitor modes)
- `GET  /api/series/{id}`                    Full show detail with seasons, episodes, TheXEM badge, files, alerts
- `POST /api/series`                         Add a new show (validates via `flexget-ctl check-file`)
- `PUT  /api/series/{id}`                    Update show settings (monitor mode, profile, tags, must/must-not, aliases, begin, path)
- `POST /api/series/bulk`                    Season Pass bulk update across selected series
- `POST /api/series/{id}/monitor`            Toggle season or episode monitoring (`unmonitored_seasons` / `unmonitored_episodes`)
- `POST /api/series/{id}/monitor-preset`     Apply a Sonarr-style monitoring preset (all / latest / future / missing / none)
- `GET  /api/series/{id}/rename-preview`     Dry-run WebDAV rename plan (marks active seeds as skipped)
- `POST /api/series/{id}/rename`             Execute approved WebDAV `MOVE` renames (then fires `--rescan-webhook`)
- `DELETE /api/series/{id}`                  Remove show from watchlist (does not delete media files)
- `GET  /api/discover?kind=&q=`              Live AniList / TVMaze search for Add Show
- `GET  /api/discover/browse?tab=`           Browse feeds (`anime_airing`, `anime_upcoming`, `anime_trending`, `tv_popular`, `movies_trending`)
- `GET  /api/search`                         8-indexer parallel torrent search with Custom Format + Profile scoring
- `POST /api/grab`                           Send torrent URL/magnet to Transmission with confined target dir
- `POST /api/auto-grab`                      Automatic grab for a missing or cutoff-unmet item
- `GET  /api/wanted`                         Smart Missing episodes + Cutoff Unmet upgrades + Blocklist
- `GET  /api/subtitles`                      Keyless OpenSubtitles v3 search, ordered by `--subtitle-langs`
- `POST /api/subtitles/download`             Download `.srt` and upload beside media file via WebDAV `PUT`
- `GET  /api/queue`                          Live Transmission torrents + Turtle Mode speed state
- `POST /api/queue/alt-speed`                Toggle Transmission Turtle Mode (`alt-speed-enabled`)
- `POST /api/queue/{id}/{action}`            `start`, `stop`, `remove`, `delete`, `blocklist-retry`
- `GET  /api/history`                        FlexGet executions, grabs, and failures
- `GET  /api/logs?unit=&lines=`              Read-only systemd journal tail (`flexget.service` / `flintarr.service`); reports `available: false` on non-systemd/container hosts
- `GET  /api/settings` / `PUT /api/settings` Indexers, Custom Formats, Quality Profiles, RSS Feeds, Notify, Auto-Clean
- `POST /api/scoring/sandbox`                Release title parser & Custom Format score debugger
- `POST /api/actions/poll`                   Trigger immediate `flexget-ctl run`
- `POST /api/actions/refresh`                Force metadata & disk cache refresh
- `POST /api/actions/test-notify`            Send test notification (ntfy / Discord / webhook / Apprise)
- `POST /api/hooks/torrent-done`             Transmission completion webhook (targeted rescan + notification + outbound `--rescan-webhook`); HMAC-verified when `--webhook-secret` is set
- `GET  /api/movies` / `GET/POST/DELETE /api/movies/wanted` / `GET /api/movies/search`
- `GET  /api/backup`                         Redacted JSON backup of watchlist + Flintarr state
- `POST /api/backup/restore`                 Restore watchlist + state from a previously exported backup JSON
- `POST /api/auth/login`                     Exchange `--auth-token` for a session cookie (token auth mode only)
- `POST /api/auth/logout`                    Clear the session cookie (token auth mode only)
- `GET  /metrics`                            Prometheus text-format metrics (only when `--metrics` is enabled)

## Notification Backends & HMAC Contract
The `notify:` block in `secrets.yml` selects one backend:

| Type | Endpoint | Payload |
| --- | --- | --- |
| `ntfy` | Configured topic URL | Plain-text/JSON publish |
| `discord` | Discord webhook URL | Rich embed JSON |
| `webhook` | Any HTTP endpoint | Generic JSON body (`title`, `message`, `event`, `series`, ...) |
| `apprise` | Apprise API base URL | POST to `/notify/<key>` with title/body |

When `notify.secret` is set, every outbound notification payload is signed with **HMAC-SHA256** and the hex digest is sent in the `X-Flintarr-Signature-256` header, allowing the receiver to verify authenticity. Inbound webhooks use the same header name and algorithm, keyed by `--webhook-secret`.

## Cross-Platform Build Layout
Flintarr builds as a `CGO_ENABLED=0` static binary for all targets; platform differences are isolated behind Go build tags and runtime capability detection rather than separate codebases:

| Platform | Architectures | Artifact | Notes |
| --- | --- | --- | --- |
| Linux | `amd64`, `arm64`, `armv7` (`GOARM=7`) | `.tar.gz` | Full feature set including systemd journal integration |
| macOS | `amd64`, `arm64` | `.tar.gz` | `/api/logs` reports `available: false` (no systemd) |
| Windows | `amd64` | `.zip` (`flintarr.exe`) | `/api/logs` reports `available: false`; paths use OS-appropriate separators |
| Docker | `linux/amd64`, `linux/arm64` | OCI image (`ghcr.io/andreisugu/flintarr`) | Non-root Alpine ~15 MB; `/api/logs` reports `available: false` |

CI cross-compiles every target on each push and verifies the binary format (`statically linked` ELF on Linux, `Mach-O` on macOS, `PE32+` on Windows). The release workflow packages per-OS archives and pushes the multi-arch Docker image on version tags.
