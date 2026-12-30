# Development guide

GitOL is maintained on a best-effort basis. The project does not accept pull requests, patches or other contributions; issues are the only accepted feedback. This guide describes the local toolchain and test setup used while working on the project.

## Toolchain

| Tool | Version | Notes |
| :--- | :--- | :--- |
| Go | 1.27+ | Uses the standard library post-quantum TLS and ML-DSA packages. |
| Git | 2.40+ | Runtime dependency of GitOL and used by tests and E2E seeding. |
| Node.js | 22+ | Frontend build and Playwright. |
| pnpm | 12+ | `web/package.json` declares `packageManager: pnpm@12.16.1`. |
| Playwright Chromium | `pnpm exec playwright install chromium` | Browser E2E and screenshots. |
| VersityGW (optional) | v1.12.0 | Live S3 integration tests. |
| golangci-lint (optional) | v2.16.0 | Config in `.golangci.yml` (v2 format). |

```bash
make bootstrap
cd web && pnpm exec playwright install chromium
```

## Repository layout

```text
cmd/gitol/                  CLI entrypoint
internal/cli/               init, serve, passwd, tls generate, doctor, version
internal/config/            TOML config, ${ENV} placeholders, validation, atomic writes
internal/instance/          data_dir layout, instance id, process lock
internal/server/            HTTP app, REST handlers, Git Smart HTTP, embedded UI, queue worker, jobs, SSE
internal/server/auth/       password hashing, PATs, sessions, rate limiting
internal/server/tlsutil/    TLS 1.3 policy and ML-DSA-65 certificate generation
internal/core/format/       flat cloud format structs, snapshots, tree indexes, chain helpers
internal/core/storage/      Backend interface, probes, probe cache, memory backend
internal/core/storage/s3/   S3 adapter (AWS SDK v2)
internal/core/storage/webdav/       WebDAV client and test server
internal/core/gitx/         git runner, hooks, loose objects, snapshot inventory, tree indexes
internal/core/repo/         mirror materialization and Git read models
internal/core/cache/        disposable cache layout, accounting, eviction, rebuild
internal/core/txn/          leases, create/delete, snapshot commits, metadata/ref writes, restore, GC
web/                        React SPA (Vite, Tailwind, shadcn/ui), embedded via web/embed.go
tests/integration/          Real HTTP and Git integration tests (build tag `integration`)
tests/e2e/                  Playwright specs
tests/tools/e2ed/           Seeded demo instance used by Playwright
docs/                       Documentation, OpenAPI spec, screenshots
deploy/                     Reverse proxy, systemd and Windows service samples
```

## Make targets

| Target | What it does |
| :--- | :--- |
| `make web-build` | `pnpm build` in `web/` → `web/dist` (Vite keeps `dist/.gitkeep`). |
| `make build` | Builds the web UI, then builds `bin/gitol` with version metadata. |
| `make build-go` | Go build only (assumes `web/dist` is already built). |
| `make test` / `make test-race` | `go test ./...` / `go test -race ./...`. |
| `make web-test` | Vitest suite (19 tests). |
| `make lint` | `go vet ./...`, ESLint and TypeScript checks. |
| `make integration` | `go test -tags=integration ./tests/integration/...` (live S3 when env vars are set). |
| `make e2e` | Builds the web UI and runs Playwright against the seeded harness. |
| `make docker` | `docker build -t gitol:$(VERSION) .`. |
| `make clean` | Removes `bin/` and `web/dist/*`, keeping `web/dist/.gitkeep`. |

## Local development

Run the backend and the Vite dev server in separate terminals:

```bash
./bin/gitol init --config gitol.toml --public-url http://127.0.0.1:7280
./bin/gitol serve --config gitol.toml
cd web && pnpm dev
```

Vite serves the SPA under `/ui/` and proxies `/api`, `/healthz`, `/readyz` to `127.0.0.1:7280`. Because the browser origin is `http://127.0.0.1:5173`, add it to the backend config when using the dev server:

```toml
[server]
allowed_origins = ["http://127.0.0.1:5173"]
```

Restart `gitol serve` after config changes. Production builds embed `web/dist` via `make build`.

### Frontend notes

- **Stack:** React 19, TypeScript, Vite, Tailwind CSS 3.4, shadcn/ui components in `web/src/components/ui` (Radix primitives), TanStack Query, react-router (basename `/ui`), highlight.js, react-markdown + remark-gfm + rehype-raw + rehype-sanitize, sonner, lucide icons.
- **Structure:** `src/api` (typed client and endpoint modules), `src/auth`, `src/app` (theme, EventBridge), `src/i18n` (`en.ts`, `zh-CN.ts`, provider, `useErrorMessage`), `src/components/{ui,layout,repo,common,account}`, `src/pages` and `src/pages/repo`.
- **Theme:** black/white shadcn tokens in `src/index.css` and `tailwind.config.ts`; Manrope (body), Space Grotesk (display), JetBrains Mono (code) via `@fontsource-variable`. Light, dark and system modes are supported.
- **i18n:** all UI strings live in both `en.ts` and `zh-CN.ts`; Vitest checks that the key sets match. API errors map by `error.code` to `errors.<code>` keys and fall back to the server message.
- **Scrollbars and layout:** the root `html` element uses `overflow-y: scroll` and `scrollbar-gutter: stable` so appearing scrollbars and dialog scroll locking do not shift content horizontally. Playwright checks this explicitly.
- **Responsive rules:** mobile-first. The centered top navigation is shown from `md` (768 px); below that a menu button opens a Sheet. Containers use `min-w-0` where needed; dialogs use viewport-relative widths and internal scrolling. Playwright checks document `scrollWidth` at eight viewport sizes.
- **Embedding:** `web/embed.go` embeds `web/dist` (`//go:embed all:dist`). `web/dist/*` is git-ignored except `.gitkeep` so Go packages compile before the first web build. The UI handler returns `503` with a build hint if `index.html` is missing.

## Testing

### Unit and race tests

```bash
go test ./...
go test -race ./...
go vet ./...
golangci-lint run ./...      # optional locally
```

Coverage includes flat format validation, snapshot chains, cloud-direct selective reads, per-file queue staging/verification/retry and restart recovery, multi-cloud copy/remove, owner propagation, storage probes and adapter conformance, Git hooks and loose object/index helpers, cache sync and rebuild, transaction leases/fencing/restore/GC, auth and CSRF, post-quantum TLS, Git Smart HTTP with real `git`, REST API and web handlers, and embedded UI serving.

### Integration tests

`tests/integration` has `//go:build integration` and boots real `server.App` instances over HTTP with temporary configs:

```bash
go test -tags=integration ./tests/integration/... -v
```

- `TestTwoInstancesWebDAVCAS`, `TestTwoInstancesWebDAVServerLock` and `TestTwoInstancesWebDAVSingleWriterFallback` exercise two instances sharing one WebDAV folder across coordination modes: create on A, discover on B, pushes and pulls in both directions.
- `TestWebDAVServerLockDeleteRecreateAndCleanup`, `TestWebDAVSingleWriterDeleteRecreateAndCleanup` and `TestWebDAVCASDeleteRecreate` cover deletion, name reuse and collection-only residue cleanup.
- `TestSHA256RepositoryAcrossInstances` covers SHA-256 repositories across two instances.
- `TestStrictPQTLSAppStart` and `TestTLSFallbackWarnsWhenPQDisabled` cover built-in TLS and fallback behavior.
- `TestS3LiveTwoInstancesGitHosting` runs when `GITOL_TEST_S3_ENDPOINT`, `_REGION`, `_BUCKET`, `_PREFIX`, `_ACCESS_KEY` and `_SECRET_KEY` are set.

Live S3 locally:

```bash
set -a; source ./s3test.env; set +a
go test -tags=integration ./tests/integration/... -run TestS3Live -v
go test ./internal/core/storage/s3/ -run TestS3Live -v
```

### Browser E2E and screenshots

```bash
make build
make e2e            # or: cd web && pnpm exec playwright test --config ../tests/e2e/playwright.config.ts
```

`tests/e2e/global-setup.ts` builds `tests/tools/e2ed` and starts it with a random admin password. The harness boots an in-process GitOL server with:

- a primary `webdavtest` server (conditional PUT + server LOCK, Basic auth) with a GitOL manifest;
- secondary WebDAV servers for add-storage and attach tests;
- three repositories created through `RepoManager.CreateRepoForSeed` and seeded with real `git push`: `aurora-notes` (4 commits, rich README, branch `feature/sync-engine`, annotated tag `v0.0.1`), `dotfiles` (1 commit) and `scratch` (empty);
- `tests/e2e/.state/info.json` consumed by the specs and cleaned up on teardown.

| Spec | Covers |
| :--- | :--- |
| `auth.spec.ts` | Login/logout, protected redirects, language and theme persistence, change-password validation, mobile navigation. |
| `cleanup.spec.ts` | Multi-cloud repository creation, per-repository owner edit, connection add/copy/remove, typed delete confirmation. |
| `tokens.spec.ts` | Token creation, one-time secret display and revocation. |
| `repo.spec.ts` | Seeded browsing (directory sorting, README rendering and Preview/Code toggle, file view, raw download, commits/diff, ref switching, clone dialog, archive, branches/tags) and a full create → push → edit → restore → delete workflow. |
| `storages.spec.ts` | Storage card and probe report; add/edit/delete validation, duplicate root rejection, attach existing storage. |
| `responsive.spec.ts` | Eight viewport sizes, navigation shell, mobile file sheet, dialog bounds, no horizontal overflow, zh-CN and dark variants, and a scrollbar layout-shift test. |
| `screenshots.spec.ts` | Regenerates `docs/assets/screenshots/*.png`. |

Playwright uses one worker against a shared harness; mutating specs use dedicated repositories and connections. `tests/e2e/.state/`, `web/test-results/` and `web/playwright-report/` are git-ignored.

## GitHub Actions and releases

There is one workflow file: `.github/workflows/release.yml`. It runs on every push to `main` and does everything in a single job:

1. Builds the web UI once.
2. Reads the version from `internal/version/version.go` (currently `0.0.1`).
3. Cross-compiles static single-file binaries for `windows/amd64`, `windows/arm64`, `linux/amd64`, `linux/arm64`, `darwin/amd64` and `darwin/arm64`.
4. Builds and pushes the multi-architecture Docker image (`linux/amd64`, `linux/arm64`) to `ghcr.io/hinachono/gitol`.
5. Creates or updates the GitHub Release for `v<version>` with the six binaries and `SHA256SUMS`.

The Docker build uses `$BUILDPLATFORM` for build stages and cross-compiles to `$TARGETOS/$TARGETARCH` in Go, so no QEMU emulation is needed.

## Formatting and security

- Run `gofmt` on Go files; Prettier config is in `web/.prettierrc`; `go vet`, ESLint and `tsc --noEmit` should pass.
- Never commit real credentials, tokens, private repositories or personal data. Tests use temporary directories and loopback addresses.
- Security reports should use GitHub private advisories; see [SECURITY.md](../SECURITY.md).
