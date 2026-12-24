# Contributing to Flintarr

Thanks for helping make Flintarr sharper. Flintarr is licensed under the [GNU AGPL-3.0](LICENSE); by contributing you agree that your contribution is licensed under the same terms.

## Ground rules
- Keep it small. No new heavyweight frameworks, sidecars, or containers. The project's whole point is instant startup and a low resource draw.
- No secrets. Never commit `secrets.yml`, webhook URLs, tokens, or real hostnames/IPs. Use placeholders in docs and tests.
- Keep paths configurable. Deployment-specific paths belong in flags/config defaults, not hardcoded in request handlers.
- Minimal diffs. Touch only what the change needs; preserve existing formatting.

## Workflow
1. Open an issue first for anything non-trivial so the approach can be agreed before code.
2. Write or update a test first (`test-driven-development`), then implement the smallest passing change.
3. Format and verify before opening a PR:

```bash
gofmt -w .
CGO_ENABLED=0 go vet ./...
make test
make build
```

4. In the PR description, state the behavior change, how you verified it, and any config/API changes. Update `README.md` and `docs/ARCHITECTURE.md` when you add or change an endpoint or flag.

## Reporting bugs
Use the bug report template and redact credentials, tokens, and private hostnames from any logs you paste. Include your Go version, OS/architecture, and available RAM where relevant.
