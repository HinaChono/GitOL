# Deployment guide

GitOL ships as a single binary with the web interface embedded. This guide covers Linux, Windows, Docker, TLS/reverse proxies, storage connections, backup, moving hosts and troubleshooting.

## Requirements

| Component | Requirement |
| :--- | :--- |
| OS | Linux (amd64/arm64), Windows (amd64), Docker. macOS builds work from source. |
| GitOL binary | Release artifact or `make build`. Contains the web UI. |
| System Git | **2.40 or newer** available as `git` on `PATH` (or `git.binary` in config). On Windows use Git for Windows — its bundled `sh` executes the push hooks. |
| Hosting | A bucket/prefix on S3-compatible storage or a WebDAV folder (Nextcloud, Apache mod_dav, etc.), created beforehand. GitOL does not create buckets. |
| Build only | Go 1.27+, Node.js 22+, pnpm 12+. |

GitOL listens on `127.0.0.1:7280` by default. Exposing it publicly requires HTTPS (built-in TLS or a post-quantum-capable reverse proxy).

## Install and initialize

### From source

```bash
git clone https://github.com/HinaChono/GitOL.git
cd gitol
make bootstrap   # go mod download + pnpm install (first time)
make build       # builds web/dist, embeds it, produces bin/gitol
./bin/gitol version
```

### First-time setup

```bash
./bin/gitol init --config gitol.toml \
  --public-url http://127.0.0.1:7280 \
  --owner admin
```

`gitol init` creates the config file, the data directory (`./data` relative to the config file unless `--data-dir` is given), `auth.json` with the admin password hash (Argon2id) and an instance ID. It prompts for the password twice unless one is supplied through `GITOL_ADMIN_PASSWORD` or `--password-stdin` (length 12–256). There are **no default credentials**. Options:

| Flag | Default | Meaning |
| :--- | :--- | :--- |
| `--config` | `./gitol.toml` | Config path to write. |
| `--data-dir` | `./data` | Local data directory (relative to config or absolute). |
| `--owner` | `gitol` | Default per-repository owner slug used for new repositories (`/<owner>/<repo>.git`). Can be changed later per repository. Reserved slugs (`ui`, `api`, `healthz`, `readyz`, `assets`) are rejected. |
| `--bind` | `127.0.0.1:7280` | Listen address. |
| `--public-url` | `http://127.0.0.1:7280` | External origin, **must have no path prefix**. Drives clone URLs, CSRF origin checks and cookie `Secure`. |
| `--password-stdin` | false | Read the password from stdin (single line). |
| `--force` | false | Overwrite existing config/auth. |

Then start the service:

```bash
./bin/gitol serve --config gitol.toml
```

Open `http://127.0.0.1:7280/ui/`, sign in, add a storage connection and create a repository. `gitol serve` refuses to start if `auth.json` is missing — run `gitol init` first.

### Configuration file

TOML. Keys are documented in `configs/gitol.example.toml`. Relative paths (other than `${ENV_VAR}` values) are resolved relative to the config file's directory; only `GITOL_SERVER_BIND`, `GITOL_PUBLIC_URL` and `GITOL_DATA_DIR` environment overrides are applied on load, while string values in the file support `${ENV_VAR}` interpolation (missing variables are an error).

```toml
[server]
bind = "127.0.0.1:7280"
public_url = "https://git.example.com"   # origin root only
default_owner = "acme"
data_dir = "./data"
allowed_origins = []                     # extra origins allowed for CSRF (e.g. Vite dev server)
tls_enabled = false                      # true: built-in TLS 1.3 (see TLS section)
tls_cert = ""                            # optional PEM cert; empty + tls_enabled => auto ML-DSA-65 in data_dir/tls
tls_key = ""                             # optional PKCS#8 PEM key
tls_require_pq = true                    # restrict TLS key exchange to X25519MLKEM768
max_push_bytes = 2147483648              # 2 GiB (bounded for both compressed and decompressed push bodies)
max_archive_bytes = 1073741824           # 1 GiB cap for archive downloads
max_concurrent_pushes = 4

[git]
binary = "git"
min_version = "2.40"

[cache]
max_bytes = 1073741824                   # 1 GiB soft LRU limit for disposable mirrors
```

Storage connections can be managed in the WebUI/API (written back to the config file atomically) or pre-declared:

```toml
[[storages]]
id = "s3-home"                 # lowercase letters/digits/dashes, <= 32 chars, used in repo API paths
type = "s3"
endpoint = "https://s3.example.com"
region = "us-east-1"
bucket = "my-gitol"
prefix = "gitol"               # optional key prefix
path_style = true              # true for most self-hosted gateways; false for AWS virtual-hosted style
access_key = "${GITOL_S3_ACCESS_KEY}"
secret_key = "${GITOL_S3_SECRET_KEY}"
# session_token = "${GITOL_S3_SESSION_TOKEN}"   # optional
# coordination = "auto"        # auto | single-writer

[[storages]]
id = "dav-home"
type = "webdav"
url = "https://dav.example.com/dav/gitol/"   # existing folder used as storage root
username = "${GITOL_WEBDAV_USERNAME}"
password = "${GITOL_WEBDAV_PASSWORD}"
# ca_cert = "/etc/gitol/dav-ca.pem"            # optional PEM CA on the GitOL host
# description = "Home NAS"
# coordination = "auto"
```

`server`, `git` and `cache` changes require a restart. Storage connections added or edited through the UI take effect immediately; connection edits re-probe the candidate config synchronously before saving, and secrets are write-only (leave blank to keep the existing secret). Two connections may not point at the same canonical storage root (duplicate WebDAV URL or S3 endpoint/bucket/prefix) — such duplicates are rejected at startup, on add and on edit.

Local data directory layout (safe to inspect):

```text
data_dir/
  auth.json          admin hash + PAT hashes (0600) - back this up
  instance-id        instance identifier used in lease owners
  instance.lock      process lock (one GitOL process per data_dir)
  probe-cache.json   probe results keyed by connection fingerprint (disposable)
  repos/<repo_id>/   meta.json (owner, connections) + durable working repo.git
  queue/<repo_id>/   durable per-cloud file queue, staging cache and local revisions
  cache/             disposable mirrors, markers, temp files
  tls/               auto-generated ML-DSA-65 cert/key when TLS is enabled
```

### Adding storage from the WebUI

1. **Storage → Add storage**. Choose S3 compatible or WebDAV and fill the connection fields.
2. Pick **Initialize a new storage folder** for an empty folder (creates `.gitol/manifest.json` with an exclusive claim) or **Attach existing GitOL storage** to adopt an existing v2 folder. Cloud connections are not bound to an owner; the repository owner is set per repository (defaulting to `default_owner`) and can be changed later.
3. Click **Test connection** — a synchronous probe (up to ~20 s) returns tier, preferred mode, capability list and warnings. See [providers.md](providers.md).
4. Leave **Write coordination** on `Auto` for full multi-writer backends. If the probe reports **Limited** (no conditional writes, no usable server lock), saving with `Auto` is refused; explicitly choose `Single-writer` only after reading the warning and confirming that only one GitOL instance will write to that folder.
5. Save. The connection is stored in `gitol.toml` and its probe result in `probe-cache.json`.

## TLS and post-quantum transport

### Option A — built-in TLS (recommended for self-hosting)

Set `tls_enabled = true` and keep `tls_require_pq = true`. With empty `tls_cert`/`tls_key`, GitOL generates a self-signed **ML-DSA-65** certificate and private key in `<data_dir>/tls/` on first start (SANs: host from `public_url`, `localhost`, `127.0.0.1`; 365 days). To use your own pair:

```bash
./bin/gitol tls generate --cert /etc/gitol/tls.crt --key /etc/gitol/tls.key --days 365
# or bring an ACME/CA certificate (ECDSA/RSA are accepted with a PQ-cert warning)
```

Then set `public_url = "https://git.example.com"`, `tls_cert`, `tls_key` and start the service. Bring your own certificate into client trust stores (self-signed certificates are not trusted by browsers/Git by default).

Clients must negotiate TLS 1.3 with `X25519MLKEM768`; Go clients (1.24+), modern curl/OpenSSL builds and current browsers support the hybrid group. Clients limited to classical curves are rejected until `tls_require_pq = false` is set (not recommended; a warning is logged and shown in the UI).

### Option B — reverse proxy termination

Keep GitOL on loopback (`bind = "127.0.0.1:7280"`, `tls_enabled = false`) and terminate TLS at a proxy configured for TLS 1.3 + `X25519MLKEM768`. Proxy samples:

- **Caddy:** `deploy/caddy/Caddyfile` (TLS 1.3, `flush_interval -1` for streaming Git responses).
- **Nginx:** `deploy/nginx/gitol.conf` (`client_max_body_size 0`, `proxy_buffering off`, `proxy_request_buffering off`, long timeouts, TLS 1.3 + curves setting — requires an OpenSSL build that supports the hybrid group; verify with `openssl s_client -groups X25519MLKEM768`).

Set `public_url` to the external HTTPS origin. GitOL does not read `X-Forwarded-*` for security decisions (cookie `Secure`, CSRF origin). Reverse proxies must pass the original `Host`/`Origin` unchanged and must not buffer Git request/response bodies. Verify the negotiated group:

```bash
openssl s_client -connect git.example.com:443 -tls1_3 -groups X25519MLKEM768 </dev/null 2>/dev/null | grep -E 'Protocol|Negotiated TLS1.3 group'
```

If your proxy cannot do PQ key exchange, terminate TLS directly in GitOL instead (Option A).

## Docker and Compose

The Dockerfile is multi-stage: Node 22 builds the UI, Go 1.27 cross-compiles the static binary for `TARGETOS/TARGETARCH`, and the runtime is Debian slim with `git` and CA certificates, running as unprivileged user `gitol` (UID 10001) with `/data` as the data volume. Prebuilt images for `linux/amd64` and `linux/arm64` are published to `ghcr.io/hinachono/gitol`.

```bash
# Build
docker build -t gitol:0.0.1 .

# Initialize config + admin account inside the data volume (interactive password prompt;
# alternatively pass -e GITOL_ADMIN_PASSWORD=... for non-interactive init)
docker run --rm -it -v gitol-data:/data gitol:0.0.1 \
  init --config /data/gitol.toml --data-dir /data \
  --public-url http://127.0.0.1:7280 --owner acme

# Run (config and data both live in the named volume)
docker run -d --name gitol --restart unless-stopped -p 127.0.0.1:7280:7280 \
  -v gitol-data:/data -e GITOL_DATA_DIR=/data \
  -e GITOL_S3_ACCESS_KEY=... -e GITOL_S3_SECRET_KEY=... \
  gitol:0.0.1 serve --config /data/gitol.toml
```

Because containers are unprivileged (UID 10001), keep `data_dir = "/data"` in the config or always pass `GITOL_DATA_DIR=/data`. To customize `gitol.toml` (TLS, storage connections, environment placeholders), edit it inside the volume, e.g. `docker cp gitol:/data/gitol.toml ./gitol.toml`, edit, then `docker cp ./gitol.toml gitol:/data/gitol.toml && docker restart gitol`. Storage connections can also be added from the WebUI at runtime. The runtime image is based on Debian 13 (trixie) so the bundled Git satisfies the ≥ 2.40 requirement.

For Compose:

```bash
# 1. Initialize config/auth in the gitol-data volume
docker compose run --rm gitol init --config /data/gitol.toml --data-dir /data \
  --public-url http://localhost:7280 --owner acme
# 2. Start GitOL (the service uses --config /data/gitol.toml and GITOL_DATA_DIR=/data)
docker compose up -d
```

The optional `storage` profile starts MinIO and an rclone WebDAV container on loopback for local experiments (`docker compose --profile storage up -d`). Credentials are not hardcoded: export `MINIO_ROOT_USER`/`MINIO_ROOT_PASSWORD` (for MinIO) and `DAV_USER`/`DAV_PASS` (for rclone) in your shell or `.env` before starting the profile; ports are bound to `127.0.0.1`.

**Password reset in Docker** (stops the service first):

```bash
docker compose stop gitol
docker compose run --rm --no-deps gitol passwd --config /data/gitol.toml
docker compose start gitol
```

Resetting the password revokes all PATs.

## systemd (Linux)

An example unit is provided in `deploy/systemd/gitol.service` (user `gitol`, `ProtectSystem=strict`, `ReadWritePaths=/var/lib/gitol`). Adapt paths and install:

```bash
sudo useradd --system --home /var/lib/gitol --shell /usr/sbin/nologin gitol
sudo install -m 0755 bin/gitol /usr/local/bin/gitol
sudo mkdir -p /etc/gitol /var/lib/gitol && sudo chown gitol:gitol /etc/gitol /var/lib/gitol
sudo -u gitol /usr/local/bin/gitol init --config /etc/gitol/config.toml --data-dir /var/lib/gitol --public-url https://git.example.com
sudo install -m 0644 deploy/systemd/gitol.service /etc/systemd/system/gitol.service
sudo systemctl daemon-reload && sudo systemctl enable --now gitol
```

`gitol serve` logs to stderr (visible in `journalctl -u gitol`). It handles `SIGTERM` gracefully, cancels in-flight work, rolls back uncommitted pushes and releases the data-directory lock.

## Windows

1. Install Git for Windows (includes `git` and `sh`) and add it to `PATH`.
2. Download `gitol_<version>_windows_amd64.zip`, extract `gitol.exe` (e.g. to `C:\Program Files\GitOL`).
3. Initialize from PowerShell:

```powershell
& "C:\Program Files\GitOL\gitol.exe" init `
  --config "C:\ProgramData\GitOL\config.toml" `
  --data-dir "C:\ProgramData\GitOL\data" `
  --public-url "https://git.example.com"
```

4. Register the service (elevated PowerShell) using `deploy\windows\install-service.ps1` (uses `New-Service`; or run `gitol.exe serve --config ...` under NSSM / Task Scheduler):

```powershell
.\deploy\windows\install-service.ps1 -InstallDir "C:\Program Files\GitOL" -ConfigPath "C:\ProgramData\GitOL\config.toml"
```

5. Allow inbound access only through your TLS reverse proxy or configure built-in TLS. Firewall the listen port appropriately.

## First repository and push

1. **Repository → New repository**: choose a storage connection, name, optional description, default branch (`main`) and object format (`SHA-1` default, or `SHA-256` for modern clients).
2. Create a token under **Access tokens** (`repo:read` + `repo:write` needed for push). Copy the one-time secret.
3. Push:

```bash
git remote add origin https://git.example.com/<owner>/<repo>.git
git push -u origin main
# username: anything (e.g. owner); password: gitol_pat_...
```

Git Credential Manager / `git credential-store` / CI `http.extraHeader` all work with normal HTTPS credentials. For read-only access use a `repo:read` token. With public-key TLS (self-signed ML-DSA certificate) configure `git config http.sslCAInfo /path/to/ca.pem` or your OS trust store.

## Backup, restore and moving hosts

**Cloud folder is the source of truth.** Back it up with your provider's tools (S3 versioning/replication, WebDAV snapshot/rsync of the folder). Back up `data_dir/auth.json` (and `gitol.toml` or its secret sources) separately and securely.

- **Restore** a cloud folder to an earlier copy and attach any instance: the `state.json` pointer selects the committed snapshot chain; GitOL never trusts uncommitted objects. Restoring individual repositories is easier via **Snapshot restore** in the UI (creates a new generation) than by copying raw objects.
- **Move to a new host / instance:** install GitOL, copy `gitol.toml` and `auth.json` (or run `gitol init` and add storage via the UI), start — mirrors and `probe-cache.json` are rebuilt automatically. Both instances can run side by side against the same folder in `cas` or `server-lock` mode; update `public_url` to the new origin so clone URLs and CSRF checks match.
- **Change storage provider:** copy the `.gitol/` folder to the new bucket/folder (keeping paths), attach it with `mode = "attach"`, then switch instances. Owners are stored inside each repository state, not in the manifest.
- **Pending local pushes:** if you need to preserve accepted-but-not-yet-uploaded commits when moving hosts, also copy `data_dir/repos` and `data_dir/queue`; otherwise push again or wait for connections to show synced first.
- **Hard deletes are permanent:** deleting a repository removes `state.json` and then its objects from the folder. Keep external backups of anything you may need to restore.
- **Updating the binary:** stop the service, replace `bin/gitol`, and start again. Keep `data_dir`, `data_dir/repos` and `data_dir/queue` so local repositories and pending uploads are preserved. The current release uses flat `format_version = 2`; folders written by a newer format version are refused with `unsupported_format_version` instead of being modified. Run `gitol doctor --config gitol.toml` after updating.

## Diagnostics and troubleshooting

`gitol doctor --config gitol.toml [--json]` checks the Go runtime, Git version, config validity, `data_dir` writability and lock status, storage list, and post-quantum TLS policy/certificate algorithm, returning a non-zero exit code when something needs attention. Storage probe details are on the **Storage** page (Test connection) and in `GET /api/v1/system/status`.

| Symptom | Likely cause / fix |
| :--- | :--- |
| `gitol serve` refuses to start: instance already running | Another process uses the same `data_dir` (`instance.lock`) or `auth.json` is missing (run `gitol init`). |
| Login says `Incorrect password` / `rate_limited` | Rate limit after repeated failures: wait, or reset with `gitol passwd` (service stopped). |
| Push succeeded but cloud status shows pending/error | GitOL accepted the push into its durable local queue; the background worker is retrying uploads/verification (weak network, credentials, capability or lease busy). Check the connection card in repository settings and logs; use **Retry now** after fixing connectivity. |
| Push itself fails with HTTP 5xx | Local staging or Git receive-pack failed before acceptance (disk full, corrupt local repo, ref policy). Check logs; retry after fixing. |
| `storage_not_writable` | Backend probed as limited; enable `single-writer` explicitly or use a backend with conditional PUT / WebDAV LOCK. |
| `repo_incomplete` / `repo_corrupt` | Leftover from an interrupted create/delete or external modification. Confirm no instance is writing, then delete the residue via `DELETE /api/v1/repos/{owner}/{repo}?confirm=owner/name` or remove the whole cloud prefix manually. Never reuse residue automatically. |
| Probe fails certificate error (WebDAV) | Set the `ca_cert` PEM path or fix the server certificate; TLS verification cannot be disabled. |
| Clone URL wrong / CSRF `origin_forbidden` | `public_url` does not match the browser origin (scheme/host/port) or has a path prefix. |
| Push rejected: default branch deletion | Deleting `default_branch` via Git is blocked by hooks; change the default branch in repository settings first. |
| `unsupported_format_version` | The folder or repository state was written by a newer GitOL version; update GitOL. Do not write with an older binary. |
| `storage_root_exists` | Another configured connection already points to the same WebDAV URL or S3 endpoint/bucket/prefix. Remove the duplicate connection or edit it to a different folder. |
| `storage_incomplete` / `storage_invalid` (add/edit storage) | `.gitol` exists without a valid manifest. Inspect the folder; if no instance is initializing it, remove the `.gitol` prefix (or fix `manifest.json`) and attach/initialize again. |
| Browser rejects built-in TLS | Self-signed ML-DSA certificate is untrusted and/or the browser lacks support for the strict PQ group; use a reverse proxy with a publicly trusted certificate (still enable TLS 1.3 + `X25519MLKEM768`). |
| `gitol doctor` warns about classical certificate | You supplied an ECDSA/RSA certificate; key exchange is still hybrid PQ. Issue an ML-DSA certificate for a fully post-quantum handshake. |
| Large push fails, probe warns `multipart=false` | Backend cannot upload large objects; fix S3 multipart permissions / WebDAV body limits or lower push size. |
