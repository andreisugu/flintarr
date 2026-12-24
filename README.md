<div align="center">

  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/logo-light.svg">
    <img alt="Flintarr" src="docs/assets/logo-light.svg" width="84">
  </picture>

  <h1>Flintarr</h1>

  <p>
    <strong>A single-binary media automation server for TV, anime, movies, books, comics, and music.</strong><br>
    Replaces Sonarr, Radarr, Prowlarr, Bazarr, and Seerr in ~15 MiB of RAM — with an embedded PWA and native <code>*arr</code> API compatibility.
  </p>

  <p>
    <a href="https://github.com/andreisugu/flintarr/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/andreisugu/flintarr/ci.yml?branch=main&style=flat-square&label=CI" alt="CI"></a>
    <a href="https://github.com/andreisugu/flintarr/releases/latest"><img src="https://img.shields.io/github/v/release/andreisugu/flintarr?style=flat-square&label=Release" alt="Latest Release"></a>
    <img src="https://img.shields.io/badge/Go-1.22%2B-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.22+">
    <a href="LICENSE"><img src="https://img.shields.io/github/license/andreisugu/flintarr?style=flat-square" alt="License"></a>
    <a href="https://discord.gg/hMpK3QpXKn"><img src="https://img.shields.io/badge/Discord-Join-5865F2?style=flat-square&logo=discord&logoColor=white" alt="Discord"></a>
  </p>

  <p>
    <a href="#why-flintarr">Why</a> ·
    <a href="#capabilities">Capabilities</a> ·
    <a href="#companion-app-apis">Companion APIs</a> ·
    <a href="#quick-start">Quick Start</a> ·
    <a href="docs/CONFIGURATION.md">Configuration</a> ·
    <a href="docs/ARCHITECTURE.md">Architecture</a>
  </p>

  <br>

  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/hero-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/hero-light.png">
    <img alt="Flintarr release calendar" src="docs/assets/hero-dark.png" width="880">
  </picture>

</div>

---

## Why Flintarr

Running a traditional `*arr` stack typically requires five separate runtimes, a database per service, a mesh of inter-app API keys, and a gigabyte of RAM before a single torrent starts. Flintarr consolidates the entire workflow into one static Go binary built for low-RAM VPSes, Raspberry Pis, routers, and home servers.

| | Traditional `*arr` stack | Flintarr |
| --- | --- | --- |
| **Memory** | 1 GB+ across 5 containers | **~14–18 MiB RSS** |
| **Startup** | 20–60 s per container | **<50 ms** |
| **Artifact** | Multi-GB runtime images | **~8 MB static binary** (~17 MB Alpine image) |
| **Storage** | SQLite / PostgreSQL per app | **Human-readable YAML &amp; JSON** |
| **Upstream keys** | TMDB, TVDB, OpenSubtitles, indexer accounts | **Zero third-party API keys** required |
| **Frontend** | Node build pipeline | **Zero-build ES modules**, embedded via `go:embed` |

---

## Capabilities

### Unified Multi-Media Library
- **Release Calendar &amp; `.ics` Feed:** Week and month calendars merging AniList, TVMaze, and TheXEM metadata with live disk and downloader state.
- **Granular TV &amp; Anime Monitoring:** Season Pass presets (`future`, `current`, `all`, `none`), per-episode toggles, bulk edits, quality profiles, per-series season/episode offsets, and new-season/ended lifecycle alerts.
- **First-Class Movie Management:** Radarr-style poster grid, detail pages, existing-library disk import, minimum availability (`announced`, `in_cinemas`, `released`), quality cutoff upgrades, and bulk editing.
- **Books, Comics &amp; Music + Multi-Root Folders:** Built-in `Books`, `Comics`, and `Music` libraries with keyless OpenLibrary, AniList Manga, and MusicBrainz metadata lookup, plus multiple root folders (`root_folders`) exposed to the UI and `*arr` `/rootfolder` APIs.

### Keyless Discovery, Search &amp; Scoring
- **Discover &amp; Watchlist Import Lists:** Browse airing/upcoming/trending anime, popular TV, and movies with `In Library` badges, and auto-sync public AniList profiles or RSS/Atom watchlists (Letterboxd, Trakt, IMDb).
- **Protocol-Only Indexer Engine (Torznab, Newznab, RSS &amp; JSON):** Bring your own Torznab/Newznab (Prowlarr, Jackett, private trackers, Usenet), generic RSS, or declarative JSON endpoints via `--indexers` (`indexers.yml`) or **Settings → Indexers**, with per-indexer circuit breakers, server-side `.torrent`/`.nzb` byte uploads, and relevance filtering.
- **TRaSH-Inspired Quality Presets &amp; Size-Aware Ranking:** One-click profile &amp; custom-format bundles (Compact 1080p HEVC `< 1 GB`, Anime Dual-Audio, TV WEB-DL, Movies BluRay, 4K UHD HDR/DV), plus one-click **Blocklist &amp; Retry**.

### Automated Organization, Media Servers &amp; Subtitles
- **Sonarr/Radarr Naming, LocalFS Hardlinks &amp; Flattening:** Confined WebDAV `MOVE` or native `LocalFS` hardlinks (with `EXDEV` atomic-copy fallback so active seeds stay intact), flattening nested multi-file movie directories, and pruning leftover junk folders once seeding stops.
- **Native Jellyfin, Emby &amp; Plex Refreshes:** Real-time item-scoped library refresh notifications on organize, rename, and download completion with live connectivity testing in **Settings → System**.
- **Keyless Subtitles:** Search and download OpenSubtitles v3 `.srt` sidecars directly beside your media with configurable language priority and automatic disk sidecar detection.

### Self-Hoster Ergonomics
- **Embedded PWA:** Responsive Dark / Light / System UI with a `Ctrl+K` / `/` quick-jump command palette and live **Transmission**, **qBittorrent** (4.x/5.x), **SABnzbd**, or **NZBGet** queue with Turtle Mode / speed throttling.
- **Operations &amp; Security:** Subpath hosting (`--base-path`), opt-in `header` (forward-auth) and `token` auth, HMAC-SHA256 signed webhooks, `ntfy` / Discord / generic JSON webhook / Apprise alerts, opt-in Prometheus `/metrics`, and redacted JSON backup export/restore.

---

## Companion App APIs

Flintarr exposes clean-room compatibility endpoints for the five core `*arr` protocols from the same binary, authenticated with a single auto-generated API key (`X-Api-Key` header or `?apikey=` query parameter, manageable under **Settings → System** or pinned via `--api-key` / `FLINTARR_API_KEY`).

Connect mobile controllers and dashboards such as **Atrium**, **LunaSea**, **nzb360**, **Overseerr/Jellyseerr**, **Homepage**, or any **Torznab** client directly to one Flintarr instance:

| Protocol | Base URL | Coverage |
| --- | --- | --- |
| **Sonarr** (`v3/v4`) | `http://<host>:8989/sonarr` | Series &amp; episodes CRUD, lookup, calendar, wanted/cutoff, queue, interactive search &amp; grab, bulk editor, Season Pass, quality profiles &amp; custom formats, commands |
| **Radarr** (`v3/v5`) | `http://<host>:8989/radarr` | Movies &amp; files CRUD, lookup, calendar, wanted/cutoff, queue, interactive search &amp; grab, bulk editor, quality profiles &amp; custom formats, commands |
| **Prowlarr** (`v1` + Torznab) | `http://<host>:8989/prowlarr` | Configured Torznab/Newznab/RSS/JSON indexers, enable/disable toggles, live health tests, category tree, stats, central search &amp; grab, plus Torznab XML at `/prowlarr/all/api` |
| **Bazarr** (`v1`) | `http://<host>:8989/bazarr` | Missing subtitle badges, series/episode/movie lists, wanted &amp; history, live keyless subtitle search, WebDAV download &amp; delete |
| **Seerr / Jellyseerr** (`v1`) | `http://<host>:8989/seerr` | Keyless trending/discover/search feeds, poster image proxy, request tracking, and one-tap movie/TV/anime requests |

> [!NOTE]
> Companion API endpoints authenticate via `X-Api-Key` independently of web UI session/forward-auth settings. Destructive `deleteFiles=true` calls are strictly confined beneath the configured WebDAV media prefix and cannot remove top-level library roots (`Anime`, `Shows`, `Movies`).

---

## Interface

| Discover &amp; Quick Add | Library &amp; Season Pass |
| :---: | :---: |
| ![Flintarr Discover view](docs/assets/discover-dark.png) | ![Flintarr Series library view](docs/assets/series-dark.png) |

---

## Quick Start

### Docker Compose

Flintarr publishes a ~17 MB non-root multi-arch image (`linux/amd64`, `linux/arm64`) to GHCR:

```bash
mkdir -p flintarr/{config,data} && cd flintarr
curl -fLO https://raw.githubusercontent.com/andreisugu/flintarr/main/examples/docker-compose.yml
curl -fLO https://raw.githubusercontent.com/andreisugu/flintarr/main/examples/.env.example
cp .env.example .env
# Copy examples/secrets.yml.example and examples/watchlist.yml.example into ./config/
docker compose up -d
curl -fsS http://127.0.0.1:8989/api/health
```

### Static Binary (Linux, macOS, Windows)

Prebuilt archives with SHA-256 checksums are published on [GitHub Releases](https://github.com/andreisugu/flintarr/releases/latest):

```bash
# Replace VERSION with the latest release tag (e.g. v1.3.0)
VERSION=v1.3.0
curl -fLO "https://github.com/andreisugu/flintarr/releases/download/${VERSION}/flintarr_${VERSION}_linux_amd64.tar.gz"
curl -fLO "https://github.com/andreisugu/flintarr/releases/download/${VERSION}/SHA256SUMS.txt"
sha256sum --ignore-missing -c SHA256SUMS.txt
tar -xzf "flintarr_${VERSION}_linux_amd64.tar.gz"
sudo install -m 0755 flintarr /usr/local/bin/flintarr
flintarr --listen 127.0.0.1:8989
```

### Minimal `secrets.yml`

Keep `secrets.yml` readable only by the service user (`chmod 0600`):

```yaml
transmission:
  host: 127.0.0.1
  port: 9091
  user: CHANGE_ME
  pass: CHANGE_ME

webdav:
  url: https://dav.example.com
  user: CHANGE_ME
  pass: CHANGE_ME
  prefix: /media

notify:
  type: ntfy # ntfy | discord | webhook | apprise
  url: https://ntfy.example.com/topic
```

> [!WARNING]
> Flintarr binds loopback (`127.0.0.1:8989`) with web UI auth disabled by default. Put remote access behind a TLS reverse proxy ([nginx](examples/nginx.conf), [Caddy](examples/Caddyfile), or [Traefik](examples/traefik.yml)) or enable `--auth-mode header|token` — see [docs/REVERSE-PROXY.md](docs/REVERSE-PROXY.md).

---

## Architecture

```mermaid
flowchart LR
  UI["Embedded PWA"]
  APPS["Companion Apps<br/>Atrium · LunaSea · nzb360 · Seerr"]
  subgraph host["Flintarr Host (~15 MiB RSS)"]
    FA["Flintarr Binary (:8989)<br/>Native UI + *arr Compat APIs"]
    ST[("watchlist.yml<br/>state.json")]
    FG["FlexGet Timer<br/>(optional RSS runner)"]
  end
  TR["Transmission · qBittorrent<br/>SABnzbd · NZBGet"]
  DAV["LocalFS Hardlinks<br/>or WebDAV Share"]
  EXT["Metadata, Subtitles, Media Servers<br/>&amp; User Indexers"]

  UI -->|REST| FA
  APPS -->|"X-Api-Key (/sonarr /radarr /prowlarr /bazarr /seerr)"| FA
  FA -->|atomic read/write| ST
  FG -->|reads| ST
  FA -->|RPC / WebUI v2| TR
  FG -->|adds torrents| TR --> DAV
  FA -->|hardlink / MOVE / PUT / DELETE| DAV
  FA -->|HTTPS| EXT
```

### Design Boundaries
- **No built-in torrent or Usenet engine** — delegates downloads cleanly to Transmission (JSON-RPC), qBittorrent (WebUI API v2), SABnzbd, or NZBGet.
- **No database server or message broker** — state lives in flat JSON and YAML files with `fsync` and rolling backups.
- **No hardcoded piracy sites or telemetry** — outbound requests go only to your configured services, metadata/subtitle providers, and user-supplied Torznab/Newznab/RSS/JSON indexers.

---

## Documentation &amp; Platforms

| Document | Contents |
| --- | --- |
| [docs/CONFIGURATION.md](docs/CONFIGURATION.md) | CLI flags, `FLINTARR_*` environment variables, `flintarr import`, `secrets.yml`, `indexers.yml`, notifications, auth, systemd, and building from source |
| [docs/COMPATIBILITY.md](docs/COMPATIBILITY.md) | Companion `*arr` &amp; Seerr API matrices, Atrium/LunaSea/nzb360 setup, download clients, and storage backends |
| [docs/REVERSE-PROXY.md](docs/REVERSE-PROXY.md) | Nginx, Caddy, and Traefik configs, `--base-path` subpath hosting, forward-auth SSO, and security checklist |
| [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) | Privilege boundaries, middleware pipeline, HTTP API contract, and cross-platform build layout |
| [docs/ROADMAP.md](docs/ROADMAP.md) | Architectural milestones, design invariants, and resource budgets |
| [CHANGELOG.md](CHANGELOG.md) · [CONTRIBUTING.md](CONTRIBUTING.md) · [SECURITY.md](SECURITY.md) | Release history, contribution guidelines, and vulnerability reporting |

**Supported platforms:** Linux (`amd64`, `arm64`, `armv7` — tarballs, `.deb`, `.rpm`), macOS (`amd64`, `arm64`), Windows (`amd64`), and multi-arch Docker (`linux/amd64`, `linux/arm64`).

---

## Companion Suite

Built alongside two other pure-Go self-hosted services designed for low-RAM hosts:

| Project | Role | Typical RAM | Backend |
| --- | --- | --- | --- |
| **[Tektifin](https://github.com/andreisugu/tektifin)** | Direct-play media server (Jellyfin alternative) | ~15 MiB | Local FS / WebDAV + SQLite |
| **[Stainich](https://github.com/andreisugu/stainich)** | Photo &amp; video library (Immich alternative) | ~15–35 MiB | Local FS / WebDAV + SQLite |
| **[Flintarr](https://github.com/andreisugu/flintarr)** | Sonarr + Radarr + Prowlarr + Bazarr + Seerr | ~14 MiB | Transmission / qBit / SABnzbd / NZBGet + LocalFS / WebDAV |

---

## Community &amp; License

Questions, bug reports, and feature requests are welcome in [GitHub Discussions](https://github.com/andreisugu/flintarr/discussions) or on Discord at **[discord.gg/hMpK3QpXKn](https://discord.gg/hMpK3QpXKn)**.

Licensed under the [GNU Affero General Public License v3.0](LICENSE).
