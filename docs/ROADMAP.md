# Flintarr Roadmap

Flintarr replaces the classic multi-container `*arr` stack (Sonarr, Radarr, Prowlarr, Bazarr, and Seerr) with a single static Go binary and an embedded zero-build PWA.

This document tracks the architectural milestones, non-negotiable engineering invariants, and real-world deployment traps we design around before writing code.

---

## Core Design Invariants & Resource Budgets

Every milestone must preserve these hard constraints:

- **Single static binary, zero external database:** Go standard library + `gopkg.in/yaml.v3` only. State stays human-readable in `watchlist.yml` and `flintarr-state.json` (with atomic writes, `fsync`, and rolling backups).
- **Sub-25 MiB live RSS:** Keep memory usage flat and bounded on low-power ARM SBCs, VPS instances, and routers (target ~12–20 MiB live RSS; < 25 MiB even on large synthetic libraries).
- **Zero-regression defaults:** Existing WebDAV + Transmission + FlexGet deployments continue working identically without config changes.
- **No frontend build pipeline:** Vanilla ES modules and CSS embedded directly via `go:embed`.
- **Safe by default for seeding & private trackers:** Never break active torrent seeds during organization or cleanup, and never leak API keys in backups, diagnostics, or logs.

---

## Milestone 1 — Broad Self-Hosting Adoption (Storage, qBittorrent, Private Torznab) — Completed (`v1.2.0`)

Milestone 1 removes the three biggest adoption blockers for self-hosters outside router/WebDAV + Transmission setups. It is delivered in **three separate, independently testable steps**:

### Step 1A — Storage Abstraction (`internal/storage`) & LocalFS Hardlinks

Make Flintarr a first-class fit for Docker, Unraid, TrueNAS, Synology, and bare-metal NAS setups alongside router WebDAV mounts.

- `storage.Backend` interface unifying file operations (`Move`, `LinkOrCopy`, `MkdirAll`, `WriteFile`, `DeleteFile`, `DeleteFolder`, `SupportsHardlinks`).
- `WebDAVAdapter` wrapping the existing `internal/webdav` client with zero behavioral change.
- Native `LocalFS` backend supporting instant, zero-duplication hardlinks (`os.Link`) when `--storage-mode=local` (or automatically when WebDAV is unconfigured).
- **Hard requirement — `EXDEV` safety for active seeds:** When `/downloads` and `/media` are mounted as separate volumes in Docker, `os.Link` returns `EXDEV` (cross-device link). On `EXDEV`, `LocalFS` **never** falls back to `os.Rename`/move on an active seed — it falls back to an atomic copy (`dst.tmp` → `Sync` → `Rename`) so seeding stays unbroken, and logs a clear, rate-limited hint advising a single shared mount (e.g. `/data`).
- **Hard requirement — Docker path prefix mapping:** Support optional remote-to-local path prefix mapping (`--download-path-map` / `FLINTARR_DOWNLOAD_PATH_MAP`, e.g. `/downloads=/data/downloads`) so Flintarr resolves paths accurately when the torrent client container sees a different mount prefix.
- **Hard requirement — Seeding-safe cleanup & `deleteFiles=true`:**
  - Release-folder flattening and junk-directory pruning never touch directories containing active/seeding torrents.
  - Deleting a series/movie with `deleteFiles=true` unlinks only the media-library path, leaving any hardlinked torrent data in the download directory intact.

### Step 1B — Downloader Abstraction (`internal/downloader`) & qBittorrent WebUI v2

Add first-class qBittorrent support while keeping Transmission as a zero-regression default.

- `downloader.Client` interface (`Name`, `Configured`, `List`, `AddMagnet`, `AddTorrentBytes`, `Pause`, `Resume`, `Remove`, `SetLocation`, `Verify`, `Test`).
- `TransmissionAdapter` wrapping `internal/transmission` (extended with `AddTorrentBytes` via base64 `metainfo`).
- Pure-stdlib **qBittorrent WebUI API v2** client (`internal/downloader/qbittorrent.go`).
- **Hard requirement — qBittorrent 4.x and 5.x compatibility:** Query and cache `/api/v2/app/webapiVersion` (`>= 2.11` uses `/api/v2/torrents/stop` and `start`; `< 2.11` uses `pause` and `resume`), and normalize both `pausedDL`/`pausedUP` and `stoppedDL`/`stoppedUP` torrent states.
- **Hard requirement — Transparent session recovery:** qBittorrent invalidates `SID` session cookies on restart or timeout. On `403 Forbidden`, automatically re-authenticate once and retry the failed request.
- **Hard requirement — Raw `.torrent` upload:** Implement `AddTorrentBytes` via `multipart/form-data` upload to `/api/v2/torrents/add` (`torrents` field + optional `savepath`) so private-tracker grabs work identically on qBittorrent and Transmission.

### Step 1C — Bring-Your-Own Torznab, Circuit Breaker, Golden Corpus & Crash-Safe State

Unlock private trackers and make built-in search/parsing measurably more resilient.

- **BYO Torznab XML indexers (`internal/search/torznab.go`):**
  - Query any Torznab-compatible endpoint (Prowlarr, Jackett, private trackers) via standard `t=search`, `t=tvsearch`, `t=movie`.
  - Support `?t=caps` discovery (categories and supported search modes) while allowing manual category overrides in Settings.
  - **Hard requirement — Private `.torrent` payload grabs:** When a Torznab release provides an HTTP(S) download URL rather than a `magnet:` URI, Flintarr fetches the `.torrent` payload server-side (bounded size, handling HTTP→`magnet:` redirects cleanly) and uploads raw bytes via `downloader.AddTorrentBytes`.
  - **Hard requirement — Backup & diagnostic redaction:** Torznab API keys persisted in `flintarr-state.json` are scrubbed to `[REDACTED]` in `/api/backup`, preserved on `/api/restore`, and omitted from error strings and status payloads.
- **Per-indexer Circuit Breaker (`internal/search/breaker.go`):**
  - Trips after consecutive failures with exponential cooldown so slow or dead indexers do not stall search fan-out.
  - Exposed in Settings UI and `/prowlarr/api/v1/indexerstatus`, with one-click reset.
- **Golden release-parsing corpus & Go fuzz tests (`internal/scanner/testdata/release_corpus.json`):**
  - 35+ curated real-world anime, TV, multi-episode, absolute-numbered, remux, HDR/DV, PROPER/REPACK, and movie release titles locked into regression tests plus Go fuzz targets.
- **Crash-safe state persistence (`internal/state`):**
  - `fsync` temporary state files before atomic rename and rotate rolling local backups (`flintarr-state.json.bak.1..5`).

---

## Milestone 2 — Zero-Friction Migration, Quality Gates & Packaging — Completed (`v1.2.0`)

- **CI Performance & Footprint Budget Gate:** Automated CI check enforcing static binary size ceiling, cold startup latency, and RSS memory ceiling against a synthetic 500-show + 2,000-movie library.
- **`flintarr import` CLI subcommand:** One-shot import from existing Sonarr (`--sonarr-url`) and Radarr (`--radarr-url`) instances using their API keys, mapping monitored status, quality profiles, and folders directly into `watchlist.yml` and `flintarr-state.json`.
- **Per-series episode/season offset overrides:** Manual scene-numbering / cour-offset overrides in `watchlist.yml` for anime and specials where TVDB/AniList diverge.
- **Externalizable indexer mirror overrides:** Optional YAML override file for built-in public indexer mirrors so users never need to wait for a release when a domain rotates.
- **Native Linux packaging:** Automated `.deb` and `.rpm` packages alongside tarballs, `.zip` (Windows), and multi-arch GHCR Docker images in release workflows.

---

## Milestone 3 — Unified Media Library Expansion & Ecosystem Depth — Completed (`v1.3.0`)

- **Additional `internal/library` media types:** Registered `book` (`Books`), `comic` (`Comics`), and `music` (`Music`) alongside `movie` in `TypeSpec`, wired into `/api/library/{type}` and a shared `library_view.js` UI with sidebar navigation, Quick Jump, search, and disk import.
- **Multi-root library support:** Configure secondary root folders (`root_folders`) in **Settings → System** and assign per-item `root_path` overrides; scanned live on disk, used for download directory targeting, and exposed via `/radarr/api/v3/rootfolder` and `/sonarr/api/v3/rootfolder`.
- **Real-time media server notifications (`internal/mediaserver`):** Native Jellyfin, Emby, and Plex refresh clients with item-scoped updates (`/Library/Media/Updated` with `/Library/Refresh` fallback, and Plex `/library/sections/<sec>/refresh?path=...`), live **Settings → System** connectivity tests (`POST /api/media-servers/test`), and backup API-key redaction/preservation.
- **Deeper `*arr` & companion app parity:** Documented and verified in `docs/COMPATIBILITY.md` across mobile clients (Atrium, LunaSea, nzb360) and request portals.

---

## Milestone 4 — Usenet, Keyless Multi-Media Metadata, Presets & Import Lists — Completed (`v1.3.0`)

- **Usenet ecosystem (`internal/downloader`, `internal/search`):** Pure-stdlib `SABnzbd` and `NZBGet` JSON-RPC download clients, `newznab` indexer protocol support, and server-side `.nzb` payload grabs.
- **Keyless catalog discovery (`internal/metadata/catalog.go`):** OpenLibrary (books), AniList Manga (comics/manga), and MusicBrainz + Cover Art Archive (music) lookup wired directly into `/api/discover` and the library add modal.
- **TRaSH-inspired quality profile presets (`internal/scoring/presets.go`):** Five idempotent one-click profile + custom-format bundles in **Settings → Scoring & Profiles**.
- **Keyless watchlist import lists (`internal/lists`):** Scheduled and on-demand sync for public AniList profiles and RSS/Atom movie/TV watchlists (Letterboxd, Trakt, IMDb).

---

## Explicit Non-Goals

- Requiring an external database (Postgres, MariaDB, or heavy ORM layers).
- Adding a Node/npm frontend build toolchain or SPA bundler.
- Built-in media transcoding or streaming (use Jellyfin, Plex, or Emby alongside Flintarr).
