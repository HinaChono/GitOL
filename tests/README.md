# Tests

## Unit and race tests

```bash
go test ./...
go test -race ./...
```

Tests are stored next to the packages they cover. They include flat format validation, snapshot chains, selective cloud reads, queue staging/verification/restart recovery, multi-cloud operations, storage probes and adapters, Git helpers, transactions, auth, TLS, HTTP/Git handlers, and web UI embedded serving.

## Integration tests

`tests/integration` uses the `integration` build tag and starts real GitOL instances over loopback HTTP.

```bash
go test -tags=integration ./tests/integration/... -v
```

Covered flows:

- Two GitOL instances sharing a WebDAV folder in CAS, server-lock and single-writer modes (create, discover, push, pull in both directions).
- Delete and recreate with WebDAV collection cleanup in all coordination modes.
- SHA-256 repositories across two instances.
- Built-in post-quantum TLS via `App.Start`.
- Optional live S3 test controlled by `GITOL_TEST_S3_ENDPOINT` and the other `GITOL_TEST_S3_*` variables.

Run the live S3 test locally with VersityGW:

```bash
set -a; source ./s3test.env; set +a
go test -tags=integration ./tests/integration/... -run TestS3Live -v
go test ./internal/core/storage/s3/ -run TestS3Live -v
```

## Browser E2E tests

```bash
make build
make e2e
```

`tests/e2e/global-setup.ts` builds and starts `tests/tools/e2ed`, an in-process GitOL instance with WebDAV test storage and three seeded repositories. The suite covers:

- Authentication, preferences, mobile navigation and password dialog validation.
- Multi-cloud repository creation, per-repository owner editing, connection add/remove and typed delete confirmation.
- Access token creation and revocation.
- Repository browsing: directory sorting, README rendering and Preview/Code switching, file view, raw download, commits/diffs, branches, tags, ref switching, empty repository guide and a full create/push/edit/restore/delete workflow.
- Storage probe/display, add/edit/delete, duplicate-root rejection and attaching an existing storage.
- Responsive layout at eight viewport widths (320×568 through 2560×1440), Chinese and dark variants, plus a test that vertical scrollbar appearance and dialog scroll lock do not shift page content.
- Regeneration of `docs/assets/screenshots/`.

Run a single spec file or use `-g` to filter tests. Temporary state lives under `tests/e2e/.state/` and `web/test-results/`.

## GitHub Actions

The only workflow is `.github/workflows/release.yml`. It runs on pushes to `main`, builds the web interface once, cross-compiles single-file binaries for Windows x64/arm64, Linux x64/arm64 and macOS Intel/Apple Silicon, builds and pushes the multi-architecture Docker image to GHCR, and creates or updates the `v<version>` GitHub Release with the binaries and checksums.
