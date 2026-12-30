# Changelog

## [0.0.1] - 2026-12-30

First public release of GitOL.

### Included

- Git Smart HTTP (`clone`, `fetch`, `pull`, `push`, ref updates/deletes) backed by the system `git` binary; SHA-1 and SHA-256 repositories.
- Flat cloud storage layout (`format_version = 2`) with raw blobs, loose metadata objects, recursive tree indexes, JSON snapshots and one mutable `state.json` per cloud copy.
- Cloud-direct web browsing that reads only the state, snapshot, tree index, commit object and the single requested blob.
- Local durable working repository and per-cloud background file queue: per-file staging, upload, read-back SHA-256 verification, retry and restart recovery.
- Multi-cloud repository connections: create on several clouds, add a connection with background copy, remove a copy, and per-connection queue status/errors/retry.
- Per-repository owner editable at any time and synchronized to all connected clouds.
- Snapshot history, restore, garbage collection, storage capability probes, access tokens, jobs, system status and SSE events.
- Black-and-white shadcn web interface with GitOL mark, GitHub-style repository pages, directories-first case-insensitive sorting, README/Markdown Preview and Code modes, English/Chinese UI, light/dark themes and stable scrollbar layout.
- Built-in TLS 1.3 with post-quantum hybrid key exchange by default, self-signed ML-DSA-65 certificates, Argon2id password hashing and SHA-512 personal access token hashes.
- Single GitHub Actions workflow that cross-compiles single-file binaries for Windows x64/arm64, Linux x64/arm64 and macOS Intel/Apple Silicon, publishes a multi-architecture container image to GHCR, and updates the GitHub Release on every push to `main`.

### Scope and limitations

- Single administrator only; no multi-user roles or teams.
- No built-in repository issues, pull requests, Actions or Git LFS.
- No application-level encryption for repository data at rest.
- Does not accept contributions or pull requests; issues only. The project is developed entirely with AI and maintained on a best-effort basis.
