# Contributing

## Layout

- `desktop/` — macOS host connector (Go module, embedded dashboard, MCP).
- `docker/` — VM connector (Go module, netstack, gateway, VM API).
- `deploy/` — deployment scripts; `common.sh` holds shared helpers.
- `docs/` — flat, topic-named documents; `implementation.md` is the single
  implementation record (requirements, progress, open items).
- Root `*.md` — product documentation, kept in sync with the code.

## Local checks

```bash
(cd desktop && go vet ./... && go test -race -count=1 ./...)
(cd docker && go vet ./... && go test -race -count=1 ./...)
for f in desktop/dashboard/*.js; do node --check "$f"; done
for f in deploy/*.sh; do bash -n "$f"; done
```

Raw-socket code paths need Linux; the CI job runs them in a Linux container
with `--cap-add NET_RAW`.

## Conventions

- Go code: `gofmt`, small focused packages, no new runtime dependencies
  without a note in `THIRD_PARTY_NOTICES.md`.
- Dashboard: ES modules; `api.js` is the only HTTP caller; markup lives in
  `views.js`; `esc()` all interpolated text; keep ARIA and
  `prefers-reduced-motion` behaviour.
- Config/API changes update `API_CONTRACT.md` in the same change.
- Commit messages follow conventional commits (`feat:`, `fix:`, `docs:`).
- Docs stay flat and topic-named under `docs/`; no dated directories or
  historical logs. They must not contain credentials, email addresses, or
  user-home absolute paths. CI scans for these and for subdirectory layout.
- Public docs (`README.md`, `ARCHITECTURE.md`, `LIMITATIONS.md`, …) are the
  source of truth; `docs/implementation.md` carries the implementation record.

## Releases

Tags `vX.Y.Z` trigger `.github/workflows/release.yml`; GoReleaser builds both
binaries with `-ldflags "-X main.version=<tag>"` and publishes checksums.
The container image is published to `ghcr.io/junjiewwang/kiri-link-vm` and the
Homebrew formula lives in `junjiewwang/homebrew-tap` (tap `junjiewwang/tap`).
