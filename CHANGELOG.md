# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added

- **Full UI-First Settings & Zero-Restart Hot Reload.** Reorganized Settings into 6 tabs (**General & UI**, **Media**, **Downloads**, **Indexers**, **Profiles**, **Connections**) with live hot-reloading (no restart required):
  - **Quality Profiles CRUD & Size/Word Rules:** Create, edit, clone, and delete quality profiles (target quality, upgrade cutoff, min seeders/score, must/must-not-contain, per-format score overrides), plus tunable episode/movie size thresholds and global Must/Must-Not-Contain filters.
  - **File & Folder Naming Engine (`internal/naming`):** Configurable Sonarr/Radarr-style episode and movie naming templates with live sample preview (`POST /api/naming/preview`) and toggles for season folders, episode titles, and quality tags.
  - **Live Hot-Reload Download Clients & Storage:** Configure and test (`POST /api/downloader/test`, `POST /api/storage/test`) Transmission, qBittorrent, SABnzbd, NZBGet, LocalFS hardlinks, WebDAV, and Docker path mappings from the UI with instant swap, fallback to CLI/`secrets.yml`, and `[REDACTED]` backup/restore preservation.
  - **UI Preferences & Indexer YAML Import:** Configure default landing page, calendar week start (Mon/Sun), 24h/12h clock, visible optional sidebar libraries (`Movies`, `Books`, `Comics`, `Music`), live subtitle languages, wanted cooldown, rescan webhook URL, and paste-import `indexers.yml` snippets (`POST /api/indexers/import-yaml`).

## [1.3.0] - 2026-12-24

### Added

- **Usenet Support (Newznab + SABnzbd & NZBGet).** Pure-stdlib `SABnzbd` HTTP and `NZBGet` JSON-RPC 2.0 download clients selectable via `--downloader sabnzbd|nzbget` (or `auto`) in `secrets.yml`, `newznab` indexer protocol support alongside Torznab/RSS/JSON, and server-side `.nzb` payload fetching and upload without leaking API keys.
- **Native Media Server Refreshes (Jellyfin, Emby & Plex).** New `internal/mediaserver` client fires item-scoped library refreshes on organize, rename, and torrent completion (Jellyfin/Emby `/Library/Media/Updated` with `/Library/Refresh` fallback; Plex per-section `/library/sections/<sec>/refresh?path=...`). Configurable in **Settings → System** with live connection testing (`POST /api/media-servers/test`), zero API-key leakage, and `[REDACTED]` backup/restore preservation.
- **Books, Comics & Music Libraries with Keyless Metadata.** Registered `book`, `comic`, and `music` media types in `internal/library` with keyless discovery via OpenLibrary (books), AniList Manga (comics/manga), and MusicBrainz + Cover Art Archive (music) at `/api/discover?kind=book|comic|music`, exposed through a shared library view (`#/library/book`, `#/library/comic`, `#/library/music`) with cover thumbnails, disk import, filtering, interactive search, and Quick Jump entries.
- **Multi-Root Folder Support.** Manage additional media root folders in **Settings → System** (`root_folders`) with optional media-type scoping, per-item `root_path` overrides for disk scanning and downloads, and automatic exposure in `/sonarr/api/v3/rootfolder` and `/radarr/api/v3/rootfolder`.
- **One-Click TRaSH-Inspired Quality Presets.** Five built-in profile + custom-format bundles (`Compact 1080p HEVC (< 1 GB)`, `Anime 1080p Dual-Audio / Multi-Sub`, `TV 1080p WEB-DL`, `Movies 1080p BluRay / WEB-DL`, `4K UHD HDR / Dolby Vision`) available via `GET /api/scoring/presets`, `POST /api/scoring/presets/{id}/apply`, and **Settings → Scoring & Profiles**.
- **Keyless Watchlist Import Lists.** Auto-sync public AniList profiles (`PLANNING` / `CURRENT`) and generic RSS/Atom movie & TV watchlists (Letterboxd, Trakt, IMDb) via **Settings → Feeds & Alerts**, `POST /api/lists/sync`, and the scheduled refresh loop with duplicate protection.

## [1.2.0]

### Added

- **5-in-1 Companion `*arr` & Seerr APIs.** Clean-room compatibility endpoints for Sonarr v3 (`/sonarr`), Radarr v3 (`/radarr`), Prowlarr v1 (`/prowlarr`, including Torznab XML at `/prowlarr/{id}/api`), Bazarr v1 (`/bazarr`), and Seerr/Jellyseerr v1 (`/seerr`, including keyless poster imageproxy), authenticated with a single auto-generated API key (`--api-key` / `FLINTARR_API_KEY`). Documented in `docs/COMPATIBILITY.md`.
- **Unified Movie Library & Flattening.** First-class Radarr-style movie grid, detail pages, disk import, minimum availability (`announced`, `in_cinemas`, `released`), quality cutoff tracking, multi-file release flattening, and junk-folder cleanup.
- **LocalFS Storage Backend & Hardlinks.** `--storage-mode` (`auto|webdav|local`), `--hardlinks`, and `--download-path-map` (`remote=local`). Hardlinks keep active seeds intact; `EXDEV` falls back to atomic copy with a one-time actionable hint instead of moving active seeds; `deleteFiles=true` unlinks only the media-library copy.
- **qBittorrent WebUI API v2.** Native pure-stdlib qBittorrent client supporting 4.x and 5.x (`/api/v2/app/webapiVersion` detection for `pause`/`resume` vs `stop`/`start`), transparent `403` SID re-authentication, and raw `.torrent` multipart uploads alongside Transmission base64 `metainfo` uploads.
- **Protocol-Only Indexer Engine & Circuit Breakers.** Zero hardcoded tracker URLs: bring your own Torznab (`?t=caps`, category overrides, server-side `.torrent` byte grabs), generic Torrent RSS, or declarative JSON endpoints via `--indexers` (`examples/indexers.yml.example`) or **Settings → Indexers**, protected by per-indexer exponential backoff circuit breakers and backup API-key redaction.
- **One-Shot Sonarr / Radarr Migration (`flintarr import`).** Migrate live Sonarr v3 and Radarr v3 libraries into `watchlist.yml` and `flintarr-state.json` with `--dry-run` preview and duplicate protection.
- **Per-Series Scene/Cour Offsets.** Manual `season_offset` and `episode_offset` overrides in `watchlist.yml` and the Edit Show modal.
- **Crash-Safe State Persistence.** `fsync` before atomic rename and rolling 5-snapshot local backups (`flintarr-state.json.bak.1..5`).
- **CI Footprint & Latency Gate + Native Linux Packages.** CI enforces static binary size ≤ 15 MiB, cold startup ≤ 500 ms, and synthetic 500-show + 2,000-movie library heap ≤ 25 MiB. Release workflow now publishes native `.deb` and `.rpm` packages (`amd64`, `arm64`) alongside tarballs, Windows `.zip`, and multi-arch GHCR Docker images.

## [1.1.0]

### Added

- **`FLINTARR_*` environment variables for every CLI flag.** Precedence is default < env < flag, so container and systemd deployments can configure Flintarr without wrapper scripts. New flags include `--transmission-web-url`, `--base-path`, `--webhook-secret`, `--auth-mode`, `--auth-header`, `--auth-token`, `--trusted-proxies`, `--metrics`, and `--allow-public-ics`.
- **Optional Docker image.** Multi-stage, non-root (UID/GID 1000) Alpine image at ~15 MB, published to `ghcr.io/andreisugu/flintarr` for `linux/amd64` and `linux/arm64`. Ships with a hardened `examples/docker-compose.yml` (read-only rootfs, `no-new-privileges`, `cap_drop: ALL`, loopback port binding) and `.env.example`. The image is intentionally Flintarr-only; FlexGet runs separately on the host or as a sidecar.
- **Optional built-in auth.** `--auth-mode header` trusts a username header (default `Remote-User`) injected by a reverse proxy from `--trusted-proxies` CIDRs; `--auth-mode token` adds a shared-secret login via `POST /api/auth/login` / `POST /api/auth/logout`. Both are off by default (`none`).
- **HMAC-SHA256 webhook signing.** `--webhook-secret` requires inbound webhooks (e.g. `/api/hooks/torrent-done`) to carry a valid `X-Flintarr-Signature-256` header. Outbound notifications can be signed the same way via `notify.secret` in `secrets.yml`.
- **Prometheus metrics.** `--metrics` (or `FLINTARR_ENABLE_METRICS=true`) exposes text-format metrics at `GET /metrics`. Documented as internal-only in all reverse-proxy examples.
- **Backup restore.** `POST /api/backup/restore` restores watchlist + state from a previously exported `GET /api/backup` JSON; the frontend Settings view supports drag-and-drop backup import.
- **Additional notification backends.** `notify.type` now supports `ntfy` | `discord` | `webhook` (generic JSON) | `apprise` (Apprise API `/notify/<key>`), alongside the existing options.
- **Reverse-proxy subpath hosting.** `--base-path /flintarr` serves the frontend and API under a URL prefix using relative asset URLs. Annotated examples for nginx, Caddy (`handle_path`), and Traefik (`StripPrefix` vs `--base-path`).
- **Windows support.** `windows/amd64` builds are published as `flintarr_<version>_windows_amd64.zip` (containing `flintarr.exe`, `scripts/flexget-ctl`, `examples/`, `README.md`, `LICENSE`). CI cross-compiles and format-checks all six targets (Linux ×3, macOS ×2, Windows ×1).
- **Frontend QoL.** Dark / Light / System theme sync, `:focus-visible` focus rings, and relative `--base-path` asset URLs.
- **Graceful degradation on non-systemd hosts.** `/api/logs` reports `available: false` on macOS, Windows, and container hosts instead of erroring.
- **Reverse-proxy examples.** New [examples/Caddyfile](examples/Caddyfile) and [examples/traefik.yml](examples/traefik.yml); [examples/nginx.conf](examples/nginx.conf) updated with header-auth, subpath, and `/metrics` lockdown notes.
- **CI Docker build check.** A `docker-build` job verifies the multi-arch image builds cleanly on every push without pushing.

### Security

- Docker image runs as non-root UID/GID 1000 with read-only rootfs, `no-new-privileges`, and all capabilities dropped; Compose example binds to `127.0.0.1` only.
- Header-based auth only honors auth headers from `--trusted-proxies` CIDRs (default loopback), preventing spoofing.
- Inbound webhooks support HMAC-SHA256 verification via `--webhook-secret`; outbound notifications support HMAC signing via `notify.secret`.
- `/metrics` and `/calendar.ics` remain opt-in and documented as internal-only / auth-gated by default.

## [1.0.0] - 2026-12-14

The first public release of Flintarr: a Sonarr + Prowlarr + Seerr style web UI and micro-API for FlexGet + Transmission + WebDAV, distributed as one static Go binary.

### Added

- **Single static binary.** `CGO_ENABLED=0` build with the frontend embedded via `go:embed`. No containers, no database server, no message broker; ~11–16 MB steady RSS and sub-50 ms startup.
- **Calendar & metadata.** Sonarr-style week and month calendars built from keyless AniList GraphQL (anime), TVMaze (TV), and TheXEM scene-numbering badges, merged with on-disk files and live Transmission downloads, plus a subscribable `/calendar.ics` feed.
- **Granular monitoring & Season Pass.** Per-show monitor modes (`future`, `current`, `all`, `none`), per-season and per-episode toggles, multi-select Season Pass bulk edits, monitor presets, named quality profiles, custom tags, must-contain / must-not-contain rules, and new-season / ended lifecycle alerts.
- **Discover.** Browse feeds for airing, next-season, and trending anime plus popular TV and movies, with `In Library` badges and one-click Add to Flintarr.
- **Multi-indexer search & custom formats.** Parallel search across user-configured Torznab, RSS, and JSON indexers, scored by TRaSH-inspired custom formats, quality profiles, and a release-title sandbox.
- **Wanted & blocklist.** Missing episodes filtered by monitor mode, `begin:` watermarks, and dismissed overrides; sub-1080p cutoff-unmet detection; persistent blocklist with one-click Blocklist & Retry.
- **Safe WebDAV rename & keyless subtitles.** Confined RFC 4918 `MOVE` renames into `Show - S01E01.ext` that skip actively seeding files, and OpenSubtitles v3 `.srt` downloads placed beside episodes via WebDAV `PUT`.
- **Queue & notifications.** Live Transmission queue, Turtle Mode alt-speed toggle, finished-seed auto-clean, completion hook at `/api/hooks/torrent-done`, live journald viewers, and optional ntfy / Discord alerts.
- **Mobile PWA & command palette.** Installable dark-mode PWA with client-side routing, and a `Ctrl+K` / `/` quick-jump command palette.
- **Configurable runtime.** Flags for listen address, watchlist, secrets, cache, state, media mount, router media root, WebDAV prefix, `flexget-ctl` path, metadata refresh interval, dev frontend directory, and `--version`. `scripts/flexget-ctl` honors matching `FLINTARR_*` environment variables.
- **`--rescan-webhook`.** Optional HTTP POST notification on torrent completion and rename.
- **`--subtitle-langs`.** Configurable preferred subtitle language order instead of a hardcoded pair.
- **`/api/health` additions.** Reports `version` and `media_root` alongside mount, disk, WebDAV, wanted, and cache health.
- **Release engineering.** Tag-driven release workflow publishing static tarballs for `linux/amd64`, `linux/arm64`, `linux/armv7`, `darwin/amd64`, and `darwin/arm64`, with a `SHA256SUMS.txt` manifest. CI enforces `gofmt`, `go vet`, race-enabled tests, static cross-builds, frontend module syntax, and `flexget-ctl` syntax.
- **Deployment examples.** Hardened systemd unit, nginx reverse-proxy config, and annotated `secrets.yml` / `watchlist.yml` samples under `examples/`.
- **Documentation.** Rewritten README, architecture and API contract in `docs/ARCHITECTURE.md`, `SECURITY.md`, and `CONTRIBUTING.md`.

### Security

- Loopback-only bind by default with no built-in authentication, intended to sit behind an authenticating reverse proxy.
- Unprivileged runtime user with `NoNewPrivileges`, `PrivateTmp`, and `ProtectSystem=strict`; journal access is read-only via group membership.
- Transmission and WebDAV paths confined to their configured roots; renames never touch actively seeding files.
- `secrets.yml` values and webhook URLs redacted from `/api/backup` and never logged.
- `flexget-ctl` children isolated in their own process group and terminated as a group.

[Unreleased]: https://github.com/andreisugu/flintarr/compare/v1.3.0...HEAD
[1.3.0]: https://github.com/andreisugu/flintarr/releases/tag/v1.3.0
[1.2.0]: https://github.com/andreisugu/flintarr/releases/tag/v1.2.0
[1.1.0]: https://github.com/andreisugu/flintarr/releases/tag/v1.1.0
[1.0.0]: https://github.com/andreisugu/flintarr/releases/tag/v1.0.0
