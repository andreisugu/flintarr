# Security Policy

Flintarr is a single static binary that runs unprivileged, talks only to services you configure, and ships no telemetry. This document covers supported versions, how to report a problem, and the boundaries the design relies on.

## Supported Versions

Security fixes land on the latest `1.x` release line.

| Version | Supported |
| --- | --- |
| `1.x` (latest release) | :white_check_mark: |
| `0.x`, pre-release tags, `main` snapshots | :x: |

If you run an unreleased build, reproduce against the latest tagged release before reporting.

## Reporting a Vulnerability

**Do not open a public issue.** Use GitHub Security Advisories:

<https://github.com/andreisugu/flintarr/security/advisories/new>

Please include:

- Flintarr version (`flintarr --version`) and the output of `curl -s localhost:8989/api/health`.
- OS/architecture, deployment shape (systemd, container, bare process), and whether a reverse proxy fronts it.
- A minimal reproduction, and the impact you believe it has.
- Redacted logs only. Never paste `secrets.yml`, WebDAV or Transmission passwords, notification webhook URLs, or real hostnames.

Expect an acknowledgement within a few days. Fixes are prepared privately and released with an advisory; you will be credited unless you ask otherwise. Please give a reasonable disclosure window before publishing details.

## Security Design Boundaries

These are the properties the architecture guarantees. A report that shows one of them is bypassable is a security bug.

**Loopback-only by default.** `--listen` defaults to `127.0.0.1:8989`. Flintarr ships no built-in authentication, so exposing it beyond loopback is an explicit operator decision that must go through an authenticating reverse proxy (see [`examples/nginx.conf`](examples/nginx.conf)).

**Unprivileged execution.** The service runs as a dedicated user (reference unit: `User=flexget`) with `NoNewPrivileges=true`, `PrivateTmp=true`, and `ProtectSystem=strict`; only the watchlist, state, and cache directories are writable. Journal read access comes from `SupplementaryGroups=systemd-journal` and is read-only. No `sudo`, no setuid helper, no root-owned runtime files.

**Path confinement.** Transmission destinations are confined beneath the configured media root, and every WebDAV `MOVE`/`PUT`/`DELETE` is confined beneath `--webdav-prefix`. Traversal outside those roots is rejected, not normalized into place. Renames additionally skip files actively seeding in Transmission, so a rename can never corrupt an in-flight download.

**Secret redaction.** `secrets.yml` values and notification webhook URLs are redacted from `/api/backup` responses and never written to logs. `secrets.yml` is expected to be `0600` and owned by the service user; Flintarr never rewrites it.

**Process-group isolation.** `flexget-ctl` runs as a child in its own process group and is killed as a group on timeout or shutdown, so a hung Python validation cannot leak helpers or survive a restart.

**Outbound-only hooks.** The completion webhook (`/api/hooks/torrent-done`) triggers local bookkeeping. `--rescan-webhook` is an outbound POST to an operator-supplied URL and is disabled when empty; Flintarr does not accept commands back over it.

**No bundled credentials or telemetry.** No indexer keys, no API keys, no accounts, no analytics. Outbound HTTPS requests go only to the metadata, subtitle, and indexer endpoints the enabled features require, plus your own Transmission and WebDAV hosts.

## Operational Hardening Checklist

- Keep Flintarr on loopback and terminate TLS at the proxy; enable Basic Auth or an SSO gate there.
- Run it as its own user; leave `secrets.yml` at `0600` and `watchlist.yml` at `0640`.
- Give the unit `MemoryMax=256M` — enough for the short `flexget-ctl` Python bursts without letting a runaway child starve the host.
- Keep the binary current; there are no in-place upgrades, just replace the file and restart the unit.

## Out of Scope

- Vulnerabilities in Transmission, FlexGet, WebDAV servers, or third-party indexers and metadata APIs. Report those upstream.
- Anything that requires an attacker to already have shell access to the host or the service user's credentials.
- Missing hardening on a deployment that deliberately exposes Flintarr directly to the internet without a proxy.
- Findings that only affect unsupported versions.

## License

Flintarr is licensed under the [GNU AGPL-3.0](LICENSE). Section 13 obliges anyone offering a modified Flintarr as a network service to offer that service's users access to the corresponding source.
