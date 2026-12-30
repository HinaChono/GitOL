<p align="center">
  <img src="docs/assets/banner.svg" alt="GitOL — Your Git, your cloud." width="100%">
</p>

<h1 align="center">GitOL</h1>

<p align="center"><strong>Your Git, your cloud.</strong> Self-hosted Git hosting on top of your own WebDAV or S3 storage.</p>

<p align="center">
  <a href="https://gitol.chono.vip/"><img src="https://img.shields.io/badge/website-gitol.chono.vip-111111" alt="Website"></a>
  <a href="https://github.com/HinaChono/GitOL/actions/workflows/release.yml"><img src="https://github.com/HinaChono/GitOL/actions/workflows/release.yml/badge.svg" alt="Build and Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-111111.svg" alt="License: MIT"></a>
  <img src="https://img.shields.io/badge/release-v0.0.1-111111" alt="Release v0.0.1">
  <img src="https://img.shields.io/badge/Go-1.27%2B-111111?logo=go&logoColor=white" alt="Go 1.27+">
  <img src="https://img.shields.io/badge/Git-2.40%2B-111111?logo=git&logoColor=white" alt="Git 2.40+">
</p>

<p align="center">
  <a href="README.zh-CN.md">简体中文</a> · <a href="https://gitol.chono.vip/">官网</a> · <a href="docs/architecture.md">Architecture</a> · <a href="docs/storage-format.md">Storage format</a> · <a href="docs/api/openapi.yaml">API</a>
</p>

GitOL is a small Go service that gives you a GitHub-like web interface and standard Git Smart HTTP on top of a WebDAV or S3 folder. There is no database and no separate server cluster. Git repositories, snapshots and metadata live in your own storage folder, and the web UI and API are embedded in the binary. The official website is [gitol.chono.vip](https://gitol.chono.vip/).

<p align="center">
  <img src="docs/assets/screenshots/repo-code-desktop.png" alt="GitOL repository browser" width="100%">
</p>

<p align="center">
  <img src="docs/assets/screenshots/dashboard-mobile.png" width="18%" alt="Mobile dashboard">
  &nbsp;
  <img src="docs/assets/screenshots/repo-code-mobile.png" width="18%" alt="Mobile repository browser">
  &nbsp;
  <img src="docs/assets/screenshots/dashboard-zh-CN.png" width="26%" alt="Chinese dashboard">
  &nbsp;
  <img src="docs/assets/screenshots/dashboard-dark.png" width="26%" alt="Dark dashboard">
</p>

## Current version: 0.0.1

This is the first public release. What is included:

- Git Smart HTTP (`clone`, `fetch`, `pull`, `push`, branches, tags, force push and ref deletion) using the system `git` binary; SHA-1 and SHA-256 repositories both work.
- Cloud storage format `format_version = 2`: each repository is stored as plain files in the cloud folder — raw blobs at `blobs/<oid>`, loose metadata objects at `objects/<oid>`, recursive tree indexes at `trees/<oid>.json`, JSON snapshots at `snapshots/*.json`, and one mutable `state.json`.
- Fast web browsing directly from the flat cloud index. A directory listing reads the state, snapshot, tree index and commit object; opening a file reads only that file's blob.
- A durable local working repository and a per-cloud file upload queue. Git pushes are cached locally first, uploaded one file at a time, read back and verified before the staged file is removed. Uploads retry in the background and resume after a restart.
- Repositories can be attached to several clouds at once. You choose the connections when creating a repository, add or remove them later, and each connection shows its own sync status and errors. Removing a cloud deletes the repository copy on that cloud.
- The repository owner belongs to each repository rather than to the storage connection. It can be changed in repository settings and is synced to all connected clouds.
- Snapshots, restore, garbage collection, access tokens, storage capability probes, job history, system status and SSE updates.
- A black-and-white shadcn interface with a custom GitOL mark, centered top navigation, GitHub-style repository pages, directories-first A–Z sorting and README/Markdown Preview/Code switching. English and Simplified Chinese, light and dark themes, responsive down to 320 px.
- Built-in TLS 1.3 restricted to hybrid post-quantum key exchange by default, self-signed ML-DSA-65 certificates, Argon2id password hashing and SHA-512 PAT hashes.

## Project policy and maintenance

- **No contributions or cooperation.** GitOL does not accept pull requests, patches, co-development or other forms of cooperation. Issues are the only accepted feedback channel.
- **Developed entirely with AI.** The project is developed completely with AI tools. The maintainer has limited time and maintains GitOL on a best-effort, as-time-permits basis. Issues may not be answered or fixed promptly.
- Please report bugs and feature suggestions through [GitHub Issues](https://github.com/HinaChono/GitOL/issues). For security reports use [private security advisories](https://github.com/HinaChono/GitOL/security/advisories/new).

## Quick start

Requirements: Git ≥ 2.40. Building from source also needs Go ≥ 1.27.

```bash
git clone https://github.com/HinaChono/GitOL.git
cd GitOL
make build

./bin/gitol init --config gitol.toml --public-url http://127.0.0.1:7280
./bin/gitol serve --config gitol.toml
```

Open <http://127.0.0.1:7280/ui/> and sign in.

1. Add a WebDAV or S3-compatible storage connection under **Storage**. Use `initialize` for an empty folder or `attach` for an existing GitOL root.
2. Create a repository under **New repository**, select one or more clouds, and set its owner and name.
3. Create a personal access token under **Access tokens**.
4. Push with Git:

```bash
git remote add origin http://127.0.0.1:7280/<owner>/<repo>.git
git push -u origin main
# Username: any non-empty value
# Password: your personal access token
```

The push finishes as soon as GitOL has stored the files locally and queued them. Cloud uploads continue in the background; see the connection cards in repository settings for progress and retry controls.

Forgot the admin password? Stop the service and run `./bin/gitol passwd --config gitol.toml` (this also revokes all tokens). Run `./bin/gitol doctor --config gitol.toml` to check Git, storage roots, manifests, config and TLS.

### Docker

```bash
docker build -t gitol:0.0.1 .
docker run --rm -it -v gitol-data:/data gitol:0.0.1 \
  init --config /data/gitol.toml --data-dir /data --public-url http://127.0.0.1:7280
docker run -d --name gitol -p 127.0.0.1:7280:7280 \
  -v gitol-data:/data -e GITOL_DATA_DIR=/data gitol:0.0.1 \
  serve --config /data/gitol.toml
```

Prebuilt container images for `linux/amd64` and `linux/arm64` are published to `ghcr.io/hinachono/gitol`. See [docs/deployment.md](docs/deployment.md) for Compose, systemd, Windows service, reverse proxy and TLS setup.

## How it works

```text
Browser / Git client
        │ HTTPS (TLS 1.3, post-quantum hybrid key exchange)
        ▼
┌─────────────────────────── gitol (single binary) ───────────────────────────┐
│  web UI (/ui)       REST API (/api/v1)       Git Smart HTTP                 │
│  auth · CSRF · sessions · PATs · SSE · probes · jobs                        │
│                                                                             │
│  logical repository registry (repo_id, owner, cloud connections)            │
│  durable local bare repo + per-file upload queue worker                     │
│  cloud browser: state → snapshot → tree index → one blob                    │
│  transaction engine: leases, snapshots, restore, garbage collection         │
└───────────────┬─────────────────────────────────────────────┬───────────────┘
                │ S3 API                                      │ WebDAV
                ▼                                             ▼
┌───────────────────────── cloud folder · format_version = 2 ──────────────────┐
│  .gitol/manifest.json                                                        │
│  repos/<name>/state.json          repository metadata, owner, snapshot ptr   │
│  repos/<name>/snapshots/*.json    committed snapshots                        │
│  repos/<name>/trees/<oid>.json    flat recursive directory indexes           │
│  repos/<name>/blobs/<oid>         raw file content                           │
│  repos/<name>/objects/<oid>       loose commit / tree / tag objects         │
└──────────────────────────────────────────────────────────────────────────────┘
```

### Reading repositories

The web UI uses the flat cloud index directly. Listing a directory fetches `state.json`, the snapshot, the corresponding tree index and the commit object; opening a file fetches only that file's blob. Git `clone` and `fetch` build a local bare repository from the flat files and serve it with real `git upload-pack`. If another GitOL instance has committed a newer snapshot and this instance has no pending local uploads, the local mirror is refreshed before serving.

### Pushing changes

1. `git receive-pack` writes accepted objects into the local working repository (`data/repos/<repo_id>/repo.git`).
2. GitOL builds the snapshot inventory and stages each changed file separately under `data/queue/<repo_id>/staging/<storage-id>/`, recording its SHA-256 in `queue.json`.
3. Once staging is complete, the push succeeds for the Git client.
4. For every connected cloud, a background worker uploads each staged file, reads it back to check size and SHA-256, deletes the staged copy, and moves on. When nothing is pending, it acquires the cloud write lease, writes the snapshot and commits `state.json`.
5. On startup, local Git state is compared with persisted queues to recover interrupted pushes.

### Cloud connections

- Creating a repository writes an empty `state.json` with the same `repo_id` on every selected cloud.
- Adding a connection initializes the target (or reuses an existing copy with the same `repo_id`) and queues all current repository files for per-file copy and verification.
- Removing a connection cancels its uploads, deletes its cloud copy and clears its queue and staging files. The last connection cannot be removed.
- Changing owner, description or default branch updates local metadata immediately and queues a metadata update to all connected clouds.
- Deleting a repository removes every cloud copy as well as local metadata, the working repository and queue files.

## Storage support

Each storage connection is checked with real probe operations before it can be used.

| Backend | Verified | Coordination |
| :--- | :--- | :--- |
| S3-compatible with conditional PUT | VersityGW POSIX (unit tests, live S3 tests, two-instance Git) | `cas` with an inline lease in `state.json` |
| WebDAV with conditional writes | built-in test server | `cas` |
| WebDAV with exclusive `LOCK`/`UNLOCK` and `MKCOL` | built-in test server | `server-lock` |
| WebDAV without conditional writes or locks, or with unreliable behavior | built-in test server | explicit `single-writer` (uploads still retry in the background) |

## Configuration

```toml
[server]
bind = "127.0.0.1:7280"
public_url = "http://127.0.0.1:7280"
default_owner = "gitol"
data_dir = "./data"
tls_enabled = false
tls_require_pq = true

[cache]
max_bytes = 1073741824
```

Storage connections can be added from the Web UI or written in `[[storages]]` blocks. See [`configs/gitol.example.toml`](configs/gitol.example.toml) and [docs/deployment.md](docs/deployment.md). Secrets can use `${ENV_VAR}` placeholders so they are not stored in the file.

## Security notes

- Built-in TLS uses TLS 1.3 only and restricts key exchange to hybrid post-quantum algorithms when `tls_require_pq = true`. Auto-generated certificates use ML-DSA-65.
- Admin passwords use Argon2id (`m = 64 MiB, t = 2, p = 1`); PATs are stored only as SHA-512 hashes; session and CSRF tokens are random and compared in constant time.
- GitOL does not encrypt repository files at rest. Blobs, objects, snapshots and JSON are stored as plain files so the folder stays portable; anyone with access to the storage bucket or folder can read them. Use storage-side encryption and restrict credentials if that matters.
- Raw HTML/JS/CSS files are served as attachments; inline SVG is sandboxed with CSP; README raw HTML is sanitized.
- PATs cannot call admin APIs. Push/pull use HTTP Basic with a PAT. Cookie-authenticated mutations require the CSRF token and an allowed `Origin`.

Details are in [SECURITY.md](SECURITY.md) and [docs/security.md](docs/security.md).

## Builds and releases

The repository has one GitHub Actions workflow: [`.github/workflows/release.yml`](.github/workflows/release.yml). Every push to `main` builds the web UI and cross-compiles single-file binaries for:

- Windows x64 (`windows/amd64`) and Windows arm64 (`windows/arm64`)
- Linux x64 (`linux/amd64`) and Linux arm64 (`linux/arm64`)
- macOS Intel (`darwin/amd64`) and Apple Silicon (`darwin/arm64`)

It also builds and pushes a multi-architecture Docker image (`linux/amd64`, `linux/arm64`) to `ghcr.io/hinachono/gitol`, then publishes the binaries and `SHA256SUMS` to the GitHub Release for the version in `internal/version/version.go` (currently `v0.0.1`). All builds run in one job without QEMU or a platform matrix.

## Documentation

| Document | Contents |
| :--- | :--- |
| [Architecture](docs/architecture.md) | Components, read/write paths, upload queue, cloud connections, API and UI |
| [Storage format](docs/storage-format.md) | Cloud folder layout, snapshots, tree indexes, queue staging, leases, GC, failure cases |
| [Deployment](docs/deployment.md) | Configuration, TLS, reverse proxies, Docker, systemd, Windows service, backup and diagnostics |
| [Storage providers](docs/providers.md) | Capability probes, coordination modes and provider notes |
| [Security](docs/security.md) | Threat model, post-quantum TLS, auth, data-at-rest boundary, hardening checklist |
| [API reference](docs/api/openapi.yaml) | OpenAPI 3.1 contract for `/api/v1` |
| [Development](docs/development.md) | Local setup, tests, live S3 setup, release workflow |
| [Tests guide](tests/README.md) | Unit, integration and Playwright test details |
| [Changelog](CHANGELOG.md) | Release history |

## Development and tests

```bash
make bootstrap     # install Go modules and pnpm dependencies
make web-test      # Vitest (19 tests)
make test          # Go unit tests
make test-race     # Go race detector
make lint          # go vet + ESLint + TypeScript
make integration   # two-instance WebDAV, SHA-256, TLS, optional live S3
make e2e           # Playwright (24 tests, responsive matrix, screenshots)
make build         # build web/dist and bin/gitol
```

The code is organized under `cmd/gitol` (CLI), `internal/core` (format, storage adapters, Git helpers, repo read models, cache, transactions), `internal/server` (HTTP, API, Git, web UI, upload queue), `internal/config`, `internal/instance`, `web/` (React 19, Vite, Tailwind, shadcn/ui) and `tests/`.

## Scope

GitOL 0.0.1 is a single-admin personal Git host. It does not provide Issues inside repositories, pull requests, Actions, multi-user roles, Git LFS or federation. It also does not provide application-level encryption for repository data at rest.

## License

MIT License © 2026 HinaChono. See [LICENSE](LICENSE).
