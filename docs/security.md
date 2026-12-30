# Security and post-quantum policy

GitOL 0.0.1 is a single-admin, self-hosted Git host. This document describes the threat model, the cryptographic policy, and — just as importantly — the security boundaries you must understand before trusting it with data.

For vulnerability reporting, see [SECURITY.md](../SECURITY.md).

## Trust boundaries

```text
┌─────────────┐   HTTPS (TLS 1.3)    ┌────────────────────────────┐   WebDAV/S3 API    ┌─────────────────┐
│ Git client  │ ───────────────────▶ │ GitOL instance (data_dir)  │ ─────────────────▶ │ Cloud folder    │
│ Browser     │ ◀─────────────────── │ auth, cache, config        │ ◀───────────────── │ (flat files, JSON) │
└─────────────┘                      └────────────────────────────┘                    └─────────────────┘
      operator-controlled                     operator-controlled                     storage provider /
                                                                                       anyone with keys
```

1. **Clients (browser, Git):** untrusted input. Authenticated with admin password (browser sessions) or personal access tokens (Git and API read scopes).
2. **GitOL instance:** trusted. Holds admin password hash, PAT hashes, sessions in memory, config with `${ENV}` placeholders resolved at startup, the durable local working repositories, per-file upload queue staging and disposable caches.
3. **Cloud folder:** the data plane. Anyone with write access can modify repository objects; integrity/consistency relies on the [storage format](storage-format.md) and Git's own object hashing. There is no application-level encryption — see "Data at rest" below.

## Post-quantum cryptography

All cryptographic operations use Go 1.27+ standard library primitives (`crypto/tls`, `crypto/mldsa`, `crypto/sha512`, `crypto/rand`, `crypto/subtle`, TLS's built-in ML-KEM-768 hybrid) plus `golang.org/x/crypto/argon2` for password hashing. GitOL does not invent cryptographic algorithms.

### Transport (built-in TLS)

When `server.tls_enabled = true`:

- **Protocols:** TLS 1.3 only.
- **Key exchange:** with `server.tls_require_pq = true` (the default), `CurvePreferences` is restricted to `tls.X25519MLKEM768` — the hybrid **ML-KEM-768 (FIPS 203) + X25519** group. Classical-only clients fail the handshake by design.
- **Certificates:** standard PEM certificate + PKCS#8 private key are accepted. If both paths are empty while TLS is enabled, GitOL generates a self-signed **ML-DSA-65 (FIPS 204)** certificate and key under `<data_dir>/tls/` (SANs: `public_url` host, `localhost`, `127.0.0.1`; 365 days; key file `0600`). `gitol tls generate --cert … --key … --days …` creates a deployable ML-DSA-65 pair without overwriting existing files.
- **Non-PQ certificates:** ECDSA/RSA certificates are still accepted. Hybrid PQ key exchange protects session confidentiality (harvest-now-decrypt-later resistance), but the certificate signature and `CertificateVerify` are not post-quantum. The System page, `gitol doctor` and `/api/v1/system/status` report the certificate key algorithm and a warning. For a fully post-quantum handshake use an ML-DSA certificate or a TLS terminator that supports ML-DSA.
- **Classical fallback:** `tls_require_pq = false` adds `X25519`/`P-256` for older clients. GitOL logs a warning, reports it via API/`doctor`, and does not recommend it.
- **Reverse-proxy TLS termination:** supported and common (browser compatibility with ML-DSA certificates varies). The proxy must enforce TLS 1.3 and `X25519MLKEM768`. GitOL cannot verify the proxy's parameters; verify externally.

```bash
# Expect "Protocol: TLSv1.3" and "Negotiated TLS1.3 group: X25519MLKEM768" (OpenSSL 3.5+)
openssl s_client -connect git.example.com:443 -tls1_3 -groups X25519MLKEM768 </dev/null 2>/dev/null \
  | grep -E 'Protocol|Cipher|Negotiated TLS1.3 group|Peer signature type'
# Or check the server's TLS configuration summary:
curl -sS https://git.example.com/api/v1/system/status ...
```

The System page shows: policy, `tls_enabled`, `require_pq`, minimum version, curve list, certificate algorithm and warnings. Reverse-proxy samples are in `deploy/caddy/` and `deploy/nginx/`.

### Passwords, tokens and sessions

| Secret | Protection |
| :--- | :--- |
| Admin password | Argon2id memory-hard password hashing (`m = 64 MiB`, `t = 2`, `p = 1`, 32-byte output, random 16-byte salt; encoded `argon2id$v=19$m=65536,t=2,p=1$<salt>$<hash>`). Length 12–256 characters, Unicode allowed, no forced composition rules. Verified with constant-time comparison. |
| Personal access tokens (PAT) | 256-bit random secret (`base64url`, 43 chars) with 64-bit random hex ID; plaintext format `gitol_pat_<id16>_<secret>`. Server stores only **SHA-512(secret)** as 128 hex chars. Shown once at creation and never returned again. Scopes: `repo:read`, `repo:write` (write includes read for Git operations). Compared in constant time. |
| Browser session | 256-bit random token in cookie `gitol_session`: `HttpOnly`, `SameSite=Lax`, `Path=/`, `Secure` when the request is TLS or `public_url` is `https://`. Stored in memory only (all sessions end on restart). Idle timeout 7 days, absolute lifetime 30 days. |
| CSRF token | 256-bit random per-session token returned by login and `/api/v1/auth/me`; required in the `X-GitOL-CSRF` header on every mutating `/api/v1` request (login excluded). The `Origin` header, when present, must match `public_url`'s scheme+host+port; login also enforces this to prevent login CSRF. |
| Storage credentials | Write-only through the API/UI; responses expose only `has_*` booleans. Stored in the instance config file, resolved from `${ENV_VAR}` placeholders at startup. Never written to cloud storage or returned by the API. |
| Probe cache | Keyed by fingerprint = SHA-256 of normalized connection config including credentials; only the digest is persisted, never credentials. `probe-cache.json` is `0600`. |

- Login rate limiting is in-memory per source IP (5 failures per 10 minutes, exponential backoff up to 15 minutes, minimum delay per attempt). A global limiter also caps login attempts.
- Changing the password (`POST /api/v1/auth/password` with current password + CSRF) atomically rewrites the hash and **revokes all sessions**; PATs remain valid until revoked. After changing the password, sign in again.
- Offline reset (`gitol passwd`) requires the service to be stopped (process lock), rewrites the hash, and **clears all PATs**.
- PATs cannot access admin APIs (storage management, token management, system status, password change); those require an admin session. PATs have no automatic expiry in 0.0.1 — revoke tokens you no longer use.
- Git Smart HTTP authenticates only with HTTP Basic (username ignored, password = PAT); session cookies are never accepted for Git routes, avoiding CSRF there.

### Data at rest — explicit boundary

**GitOL 0.0.1 does not encrypt repository objects stored in WebDAV/S3.** Raw blobs, loose Git objects, tree indexes, snapshots, manifests and `state.json` are stored as plaintext files and JSON:

- Anyone with storage credentials — including the storage provider — can read all repository contents and history.
- Working repositories and queue staging in `data_dir/repos`/`data_dir/queue`, disposable caches in `data_dir/cache`, and backups/copies of the cloud folder are also plaintext.
- Transport encryption (TLS to clients and to the storage endpoint) protects data in transit only.
- This is a deliberate architectural trade-off: application-level encryption would break "attach any instance to the same folder" and plaintext portable repository files, and would require key distribution/recovery. Do not store secrets in GitOL repositories unless you accept that the storage provider can read them.
- Use provider-side encryption at rest, restrict bucket/WebDAV credentials, enable TLS on the storage endpoint (`https://`), encrypt the host disk holding `data_dir`, and keep backups protected.

## Web application hardening

- **Security headers:** every response gets `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Referrer-Policy: same-origin`, `Permissions-Policy: camera=(), microphone=(), geolocation=()`. Direct TLS adds `Strict-Transport-Security` (one year). The SPA HTML adds:
  `default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'`.
  There are no inline scripts; `'unsafe-inline'` for styles is needed by React style attributes.
- **README / Markdown:** rendered with `react-markdown` + `remark-gfm` + `rehype-raw` + `rehype-sanitize` (GitHub-style default schema). Raw HTML is sanitized after parsing: scripts, event handlers, `javascript:` URLs and similar are removed. Relative links/images are resolved against the repository directory and rewritten to `/ui/repos/...` or the raw endpoint; links escaping the repository are dropped. External links open with `rel="noopener noreferrer nofollow"`.
- **Raw file responses:** all raw blobs are sent with `X-Content-Type-Options: nosniff`. Text and images are served inline with `Content-Security-Policy: default-src 'none'; sandbox`; SVG is served as `image/svg+xml` inline under the same CSP so README logos work while direct navigation cannot execute embedded scripts. HTML/XHTML/XML/JS/CSS/WASM and unknown binaries are served as `application/octet-stream` attachments. Archive downloads use `Content-Disposition: attachment`.
- **UI assets:** hashed asset files under `/ui/assets/` are immutable; `index.html` is `no-cache`. Missing static files return 404; client routes fall back to the SPA shell.
- **Input validation:** owner/repo/storage IDs and refs follow strict regexes (reserved owner slugs include `ui`, `api`, `healthz`, `readyz`, `assets`); commit SHAs must be 4–64 lowercase hex characters and resolve to commits inside the repository; tree/blob paths are normalized and must not contain `..` or leading slashes; Git commands use argument arrays with `--` separators (no shell), and `GIT_PROTOCOL` is whitelisted.
- **Resource limits:** JSON API bodies are capped at 2 MiB; push request streams are capped by `server.max_push_bytes` (default 2 GiB) for **both** the compressed body and the gzip-decompressed stream; fetch (upload-pack) request bodies are capped at 16 MiB; push concurrency is capped by `server.max_concurrent_pushes` (default 4); per-repository operations are serialized in-process; receive-pack output is buffered with an 8 MiB limit; archive downloads are capped by `server.max_archive_bytes` (default 1 GiB) and raw/archive streams share a concurrency semaphore (8); cache growth is bounded by `cache.max_bytes` with LRU eviction that never removes a mirror in use. Login attempts are rate limited in-memory per IP and globally; Git routes rely on authentication, body limits, push concurrency and per-repository serialization — put a reverse proxy in front for connection/request-rate limits on untrusted networks.
- **Logging:** structured logs (`log/slog`) go to stderr. Request bodies, Authorization headers, cookies, passwords, PATs and storage secrets are never logged. Cloud storage error messages are surfaced after redaction of credentials where applicable.

## Threats and mitigations

| Threat | Mitigation |
| :--- | :--- |
| Password guessing / credential stuffing | Argon2id hashing (64 MiB per guess), per-IP and global login rate limits with backoff, no default credentials, minimum length 12. |
| Stolen PAT | SHA-512 storage means the plaintext is unrecoverable from `auth.json`; revocable with immediate effect; scoped (`repo:read`/`repo:write`); admin APIs reject PATs. |
| Stolen session / XSS | `HttpOnly` cookie, CSP without inline scripts, README sanitization, React escaping, CSRF token required for mutations. Sessions live only in memory. |
| CSRF from another site | `SameSite=Lax` cookie + `X-GitOL-CSRF` header + strict `Origin` check against `public_url`. |
| Malicious repository content (XSS via README/SVG/HTML) | Sanitized Markdown pipeline; raw HTML/JS/CSS as attachments; SVG inline only with `sandbox` CSP; CSP on SPA. |
| Path traversal / option injection in Git commands | Strict name/path validation, normalization, `--` separators, no shell, isolated Git environment (`GIT_CONFIG_NOSYSTEM=1`, empty global config, hooks path fixed to generated directory). |
| Concurrent writers corrupting history | Single mutable `state.json`, conditional writes with ETags or WebDAV server locks, lease fencing; stale writers cannot commit. |
| Push acknowledged before durable commit | Push is accepted only after Git objects are durably committed to the local working repository and staged file-by-file into the persistent queue; cloud uploads verify SHA-256/size read-back before deleting staging and commit snapshots under a write lease. Local queue survives restart and weak connectivity. |
| Storage tampering (malicious or buggy backend) | Every flat file is staged with a SHA-256 digest and verified by read-back after upload; materialized blobs/loose objects are re-hashed against Git OIDs; snapshot chains, refs and tree indexes are validated. A storage operator with write access can delete or roll back data — protect storage credentials and back up the folder. |
| Incomplete residue / failed initialization | Incomplete or corrupt prefixes are never auto-reused or auto-deleted; reported for explicit administrator cleanup. |
| Eventual consistency | Probe reports `read_after_write=false`; mirror download retries then errors instead of serving partial state; conditional commit remains authoritative. |
| DoS via huge pushes / many repos | `max_push_bytes`, `max_concurrent_pushes`, per-repo mutex, cache size limit, login rate limit; deploy behind a reverse proxy with connection limits if exposed to the internet. |

## Hardening checklist

- [ ] Serve GitOL over HTTPS. Prefer built-in TLS (`tls_enabled = true`, `tls_require_pq = true`) or a reverse proxy enforcing TLS 1.3 + `X25519MLKEM768`; verify with `openssl s_client`.
- [ ] Set `public_url` to the exact external origin (no path prefix, no trailing path); clone URLs, CSRF origin checks and cookie `Secure` depend on it. GitOL does not trust `X-Forwarded-*` headers for security decisions.
- [ ] Keep `gitol.toml`, `auth.json`, `probe-cache.json` and TLS keys readable only by the service account (`0600`/`0700`). Inject storage secrets with `${ENV_VAR}` rather than committing them.
- [ ] Back up `auth.json` (encrypted) and the cloud folder; remember that both contain plaintext-equivalent access (PAT hashes / repo data).
- [ ] Restrict storage credentials to the configured bucket/prefix/folder and require TLS to the storage endpoint. Never reuse the admin password as a storage secret.
- [ ] Revoke unused PATs; use `repo:read` for read-only automation.
- [ ] Do not expose `/api/v1` or Git routes without TLS on untrusted networks; HTTP is acceptable only on loopback or a trusted private network.
- [ ] Monitor `GET /api/v1/system/status` (probe warnings, incomplete repositories) and run `gitol doctor` after changing configuration or updating the binary.

## Out of scope for 0.0.1

Application-level encryption at rest, multi-tenant isolation/RBAC, audit log persistence, automatic PAT expiry, external identity providers/SSO, protection against a malicious storage operator with valid write credentials, and client-side Git security (SSH keys, commit signing).
