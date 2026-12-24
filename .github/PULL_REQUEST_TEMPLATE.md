## What changed

Brief description of the behavior change and why it is needed.

## Verification

- [ ] `gofmt -w .`
- [ ] `CGO_ENABLED=0 go vet ./...`
- [ ] `make test`
- [ ] `make build`

## Checklist

- [ ] Tests added or updated for the new behavior
- [ ] `README.md` / `docs/ARCHITECTURE.md` updated for any API or flag changes
- [ ] No secrets, webhook URLs, private hostnames, or IP addresses included
- [ ] No new heavyweight dependency or background loop without justification

Closes #
