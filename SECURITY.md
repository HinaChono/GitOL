# Security Policy

## Supported versions

| Version | Supported |
| :--- | :--- |
| 0.0.x | Best-effort security fixes |

## Reporting a vulnerability

Please report vulnerabilities privately via GitHub Security Advisories
("Report a vulnerability" on the repository Security tab). Do not open public
issues for security problems. Include reproduction steps, affected version,
and impact. We aim to acknowledge within 72 hours.

## Security model and post-quantum policy (0.0.1)

Full details, threat model and hardening checklist: [docs/security.md](docs/security.md).

- **Transport:** built-in TLS uses TLS 1.3 only and, by default
  (`tls_require_pq = true`), restricts key exchange to the hybrid post-quantum
  group `X25519MLKEM768` (ML-KEM-768 + X25519). Classical-only fallback requires
  explicitly setting `tls_require_pq = false`; a warning is logged and reported
  by the UI and `gitol doctor`.
- **Certificates:** GitOL can generate self-signed ML-DSA-65 (FIPS 204)
  certificates (`gitol tls generate`, or automatically when `tls_enabled`
  is true without a configured certificate). Standard ECDSA/RSA certificates are
  still accepted, but their signatures are not post-quantum; hybrid PQ key
  exchange still protects confidentiality. For a fully post-quantum handshake
  use ML-DSA certificates or a TLS terminator that supports them.
- **Reverse proxies:** TLS terminated outside GitOL is outside GitOL's control.
  Operators must configure TLS 1.3 with `X25519MLKEM768` (and ML-DSA
  certificates where supported) and verify with
  `openssl s_client -tls1_3 -groups X25519MLKEM768` or curl.
- **Passwords and tokens:** admin passwords use Argon2id memory-hard hashing
  (`m=64 MiB, t=2, p=1`, random 16-byte salt); personal access tokens
  are 256-bit random values stored only as SHA-512 hashes; sessions and CSRF
  tokens are 256-bit random; all comparisons are constant time. No default
  credentials exist. Login failures are rate limited.
- **Sessions and CSRF:** in-memory sessions in an `HttpOnly`/`SameSite=Lax`
  cookie (`Secure` on HTTPS); every mutating API request requires the
  per-session `X-GitOL-CSRF` header and a matching `Origin`. PATs cannot access
  admin endpoints; Git endpoints accept only Basic auth with PATs.
- **Data at rest — explicit boundary:** GitOL 0.0.1 does **not** apply
  application-level encryption to repository objects stored in WebDAV/S3.
  Anyone with storage credentials (including the storage provider) can read
  repository data. Encryption at rest is delegated to the storage provider.
  This is required for the "connect any instance to the same folder" property
  and plaintext portable repository files. Do not deploy GitOL for secrets that must
  be hidden from your storage provider.
- **Web hardening:** strict CSP on the SPA, sanitized Markdown raw HTML,
  raw files as `nosniff` (HTML/JS/CSS as attachments, inline SVG sandboxed with
  CSP), strictly validated names/paths, shell-free Git invocations with `--`
  separators, request size and concurrency limits.
- **Out of scope:** Git client-side SSH keys, Git LFS, multi-tenant RBAC
  (single admin only), built-in repository issues/pull requests/Actions,
  automatic PAT expiry, and protection against a storage operator with valid
  write credentials.
- **Maintenance policy:** the project accepts issues only; pull requests and
  other contributions are not accepted. GitOL is developed entirely with AI
  and maintained on a best-effort basis by a maintainer with limited time.
