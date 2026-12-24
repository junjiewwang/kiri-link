# Contributing

## Layout

- `desktop/` — macOS host connector (Go module, embedded dashboard, MCP).
- `docker/` — VM connector (Go module, netstack, gateway, VM API).
- `deploy/` — deployment scripts; `common.sh` holds shared helpers.
- `docs/` — three tracked topic notes: `features.md`, `fix-registry.md` and
  `testing.md`; local implementation records are gitignored.
- Root `*.md` — product documentation, kept in sync with the code.

## Local checks

```bash
make help   # list every check
make check  # the full suite: vet, race tests, syntax, docs, cross builds, diff
```

The root `Makefile` is the single definition of these commands; CI calls the
same targets, so a new check is added in one place. Individual targets (used
by CI's four jobs) are `check-host`, `test-vm-all`, `vet-vm`,
`test-vm-deterministic`, `test-vm-wire`, `check-frontend`, `check-scripts`,
`check-docs`, `cross-host`, `cross-vm` and `diff-check`.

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
- A feature updates `README.md`'s capability table and its check under
  "Local checks"; every bug fix adds a check that fails without the fix and
  gets one entry in the fix registry (newest first, with the check name).
- Only `docs/features.md`, `docs/fix-registry.md` and `docs/testing.md` are
  versioned; local implementation records are never committed. Never put
  credentials, email addresses, or user-home absolute paths in the tracked
  notes. CI scans both root `*.md` and `docs/*.md`.
- Public docs (`README.md`, `ARCHITECTURE.md`, `LIMITATIONS.md`, …) are the
  source of truth and must not contain credentials, email addresses, or
  user-home absolute paths. CI scans root `*.md` for these.

## Releases

Run `bash deploy/release.sh vX.Y.Z [--dry-run]` to perform the steps below in
order: tag, wait for the release assets, trigger the tap's `update-formula.yml`,
wait for that run, then update the local brew install. It is re-runnable and
needs no credentials; `--dry-run` prints the plan only.
`sudo brew services restart kiri-link` still has to be done by hand.

The individual steps are:

1. Update `CHANGELOG.md` (drop `unreleased`, add the release notes) and make
   sure `main` CI is green.
2. From `main` in this repo: `git tag -a vX.Y.Z -m "vX.Y.Z"` and
   `git push origin vX.Y.Z` trigger
   `.github/workflows/release.yml`: GoReleaser builds both binaries with
   `-ldflags "-X main.version=<version>"` and publishes `checksums.txt`; the
   VM image goes to `ghcr.io/junjiewwang/kiri-link-vm:<tag>` and `:latest`
   with `VERSION=<tag>` injected by `build-args`.
3. Once the release has its archives and `checksums.txt`, trigger the tap's
   `update-formula.yml` by hand: `bash deploy/bump-formula.sh vX.Y.Z`
   (add `--dry-run` to preview; the script checks the tag and release first).
   It is a `workflow_dispatch` replay, so no cross-repository credentials are
   needed. The tap workflow takes the two darwin archive SHA-256s from
   `checksums.txt`, verifies both architecture branches with
   `Homebrew::SimulateSystem`, runs `ruby -c`, `brew style` and `brew audit`,
   and commits the formula only if it changed. The formula installs
   GoReleaser's pre-built darwin archives and keeps its `service` block;
   GoReleaser's own `brews` section is intentionally not used. Check the run
   with `gh run list --repo junjiewwang/homebrew-tap --workflow
   update-formula.yml --limit 3`; it is idempotent, so a formula already at
   that tag produces no commit.
4. On the Mac: `brew upgrade junjiewwang/tap/kiri-link` (downloads the
   pre-built archive, no Go toolchain), then
   `sudo brew services restart kiri-link` (root service, interactive admin
   auth), and check `/api/status`, `/api/vm/health`, `/api/config` and MCP
   `get_status`.
