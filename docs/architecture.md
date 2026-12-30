# Architecture

GitOL is a **modular monolith**: one Go binary embeds the React web interface, the REST API, Git Smart HTTP, the cloud transaction engine, a durable local working-repository cache and per-file upload queues. Cloud storage (WebDAV or S3) holds repositories as **flat files**.

## Design goals

1. **Flat cloud repository.** A repository consists of individual blobs, loose metadata objects, recursive tree indexes and JSON snapshots. Browsing reads only a tree index and (when a file is opened) that single blob; clone/fetch still uses real Git via a local mirror.
2. **Durable, fault-tolerant uploads.** A Git push is received into GitOL's local working repository and individual files are staged into a persistent queue. A background worker uploads one file at a time to each connected cloud, verifies by read-back and deletes staged files only after verification. Pushes survive weak cloud connections and restarts.
3. **Logical multi-cloud repositories.** One repository (`repo_id`) can connect to several clouds. Users choose connections at creation or add/remove them later; adding copies current content to the new cloud, removing deletes that cloud copy. Owner belongs to each repository, never to a storage connection, and can be changed at any time.
4. **Safe concurrent writers.** One mutable cloud object per repository (`state.json`), inline leases with fencing in CAS mode, WebDAV `LOCK` in server-lock mode, opt-in single-writer fallback for limited providers.
5. **Operational simplicity.** Single binary, no external database, system Git only; disposable caches under `data/cache`.
6. **Post-quantum by default.** See [security.md](security.md).

## Packages

```text
cmd/gitol                      CLI entrypoint
internal/cli                   init, serve, passwd, tls generate, doctor, version
internal/config                TOML config, ${ENV}, validation, atomic store
internal/instance              data_dir layout, instance-id, process lock
internal/server                HTTP, REST API, Git Smart HTTP, embedded UI,
                               logical repository registry, owner/connections,
                               queue worker, cloud-direct browser
internal/server/auth           Argon2id passwords, SHA-512 PATs, sessions, rate limit
internal/server/tlsutil        TLS 1.3 + post-quantum policy, ML-DSA-65 certs
internal/core/format           flat storage format types, snapshots, tree indexes, chain
internal/core/storage          Backend, optional DirLister/Locker, probe, cache, mem
internal/core/storage/s3       AWS SDK v2 adapter
internal/core/storage/webdav   WebDAV adapter + webdavtest server
internal/core/gitx             Git runner, hooks, loose object helpers, snapshot inventory
internal/core/repo             Mirror materialization from flat cloud layout + Git read models
internal/core/cache            Disposable cache layout, LRU, markers, rebuild
internal/core/txn              Leases/CAS, create/delete, CommitSnapshot, restore, GC
web                            Embedded React 19 + Vite + Tailwind + shadcn/ui SPA
tests/integration              Real Git + HTTP integration tests (tag: integration)
tests/e2e, tests/tools/e2ed    Playwright suite and seeded demo harness
```

## Local data layout

```text
<data_dir>/
  auth.json                admin hash, PAT hashes, scopes (0600)
  instance-id / instance.lock
  probe-cache.json         storage capability probe cache (24h TTL)
  repos/<repo_id>/meta.json  canonical logical metadata: owner, connections, branch, format
  repos/<repo_id>/repo.git   durable local bare working repository
  queue/<repo_id>/
    queue.json             desired revision + per-cloud target queues and pending files
    revisions/NNNNNN.json  locally accepted snapshot history for restore/list
    staging/<storage>/...  one immutable file per pending upload (deleted after verification)
  cache/                   disposable mirrors, hooks, temp files, git home
  tls/                     optional auto-generated ML-DSA-65 certificate/key
```

Local logical state is keyed by random `repo_id`, so changing the repository owner does not move working data or queue files. Cloud copies are still addressed as `repos/<name>/`; `owner` is stored independently inside each cloud's `state.json`.

## HTTP surface

| Prefix | Handler | Auth |
| :--- | :--- | :--- |
| `/` | redirect to `/ui/` | none |
| `/ui/` | Embedded SPA: hashed assets, SPA fallback, CSP, `nosniff`, frame deny | none (SPA shows login) |
| `/healthz`, `/readyz` | Liveness/readiness | none |
| `/api/v1/*` | REST API; logical repository paths `/api/v1/repos/{owner}/{repo}` | admin session + CSRF/Origin, or PAT (`repo:read`/`repo:write`) |
| `/<owner>/<repo>.git/...` | Git Smart HTTP (`info/refs`, `git-upload-pack`, `git-receive-pack`) | HTTP Basic, password = PAT with required scope |

API routes include logical repository CRUD and owner/metadata PATCH, cloud connection add/remove/retry (`/connections`, `/connections/{storage}`, `/connections/{storage}/sync`), browsing (`tree`, `blob`, `raw`, `commits`, `commits/{sha}`, `diff`, `archive`), branches/tags, local snapshot history/restore, GC, storage connections (no owner), tokens, auth, jobs, SSE and system status. The contract lives in [docs/api/openapi.yaml](api/openapi.yaml).

## Repository discovery and logical registry

- `Repos.Resolve(owner, name)` first checks GitOL's local registry (`meta.json`) and on a miss scans configured clouds (`DiscoverAll`, using `ListDir` when available so WebDAV does one PROPFIND instead of walking every blob) to import valid cloud `state.json` copies.
- Copies sharing `repo_id` merge into one logical repository with a union of cloud connections. Local `meta.json` is canonical for desired owner/description/default branch; cloud copies converge via the queue.
- Cloud metadata-only changes use the same write lease and update `state.json` fields without bumping `generation`.

## Git read path

1. `info/refs`/`git-upload-pack` resolve the logical repository and acquire its in-process lock.
2. If this instance has no pending local changes, it checks connected cloud states for a newer committed generation made by another instance; if found, it materializes the local mirror from the flat cloud files (objects + raw blobs converted to loose Git blobs) and updates metadata/queue baseline. Read-only cloud browsing is unaffected.
3. If no local mirror exists, `MaterializeMirror` builds a fresh bare mirror in a temp directory from `objects/*` and `blobs/*`, validates every hash, swaps it in atomically, and runs real `git upload-pack`.
4. Browsing never materializes a full mirror when a local working repo is absent: `cloudView` reads `state.json`, snapshot, one tree JSON and one commit object. Opening a text file additionally reads only that file's raw blob. Web browsing never downloads a whole repository.

## Push and background queue

```text
POST /<owner>/<repo>.git/git-receive-pack
  1. Authenticate PAT (repo:write), resolve logical repo, acquire local repo lock.
  2. Ensure local working repo exists; baseline queue if repo was discovered from cloud.
  3. Run real git receive-pack into local repo with controlled hooks; buffer output.
  4. Build desired snapshot inventory from local Git (refs, ref_commits, commit_trees,
     reachable objects and blobs). For each connected cloud, stage only newly needed
     files individually into queue/<repo_id>/staging/<storage>/ and persist queue.json.
  5. Reply success to the Git client. Cloud uploads proceed in background per target.
  6. Worker loop per target: upload staged file -> GET and verify SHA-256/size ->
     delete staged file and remove queue entry (persisted after each file).
  7. When pending is empty, acquire cloud write lease, write snapshot with
     generation+1 and commit state.json (owner/description/default branch + snapshot).
     If metadata changed without ref changes, only state.json is committed.
```

- Retries use exponential backoff and are persisted; transient failures mark the connection `error` with pending file count/bytes and last error. The UI can retry immediately.
- Local clone/fetch/branches/commits/tree browsing read the durable local working repo and remain available while clouds are down.
- Startup `RepairQueues` compares local Git refs/meta with persisted queue desired revisions, re-enqueues interrupted pushes, and baselines discovered repositories without overwriting non-empty cloud snapshots with an empty local mirror.
- Web ref deletion, restore and metadata edits update the local working repo/meta and enqueue a new desired revision for the worker.
- Multiple instances: when a fetch sees a newer cloud snapshot and there are no local pending uploads, the local mirror refreshes from cloud; subsequent pushes commit on top with lease fencing.

## Multi-cloud connection operations

- **Create:** create empty cloud `state.json` with the same random `repo_id` on every selected storage (roll back all created copies on any failure), initialize local bare repo/meta/queue.
- **Add connection:** verify storage exists; if target has same `repo_id` link it, if absent create empty state, if different repo reject; enqueue all current desired files for the new target and let the worker copy, verify and commit. Existing clouds are untouched.
- **Remove connection:** reject removing the last connection; cancel the target worker, delete cloud `state.json` + prefix objects (and WebDAV collection), clear staging/queue target, update meta.
- **Delete repository:** cancel all targets, delete all cloud copies, remove local repo/meta/queue/cache markers. Missing copies are treated as already deleted for retry safety.
- **Owner edit:** validate owner slug and uniqueness among local logical repos, update local meta immediately (clone URL changes), enqueue metadata-only revision to every cloud.

## Coordination and storage probes

Coordination uses `cas` (conditional PUT + inline lease + ETag fencing), `server-lock` (WebDAV `LOCK`/`UNLOCK` + exclusive `MKCOL`), or explicit `single-writer`. `coordination=auto` requires full multi-writer capability; limited providers must opt into `single-writer`. Probe results are cached 24h per fingerprint and every write re-validates through the gate. Saved connection probes also verify a readable compatible manifest.

## Web interface

- React 19, TypeScript, Vite, Tailwind, shadcn/ui Radix primitives, TanStack Query, react-router, highlight.js, react-markdown + rehype-sanitize.
- **Theme:** black/white shadcn monochrome tokens with light/dark/system modes; rounded pill controls, thin borders, generous whitespace and a centered top navigation bar. Brand mark/favicon are a custom monochrome GitOL glyph.
- **Routes:** `/ui/login`, `/ui/` dashboard, `/ui/repos/new`, `/ui/repos/:owner/:repo` (code `?ref=&path=`, commits, commit detail, branches, tags, settings), `/ui/storages`, `/ui/tokens`, `/ui/system`.
- **File browsing:** GitHub-style repository header and tabs; directories first, then files A–Z case-insensitive (server and client). Markdown files and READMEs open in **Preview** mode by default with a **Preview / Code** toggle; other text files open as highlighted code. The directory page renders README preview with the same toggle and copy action.
- **Connections & owner:** repository settings contain editable owner, description, default branch, clone URL, per-cloud connection cards (status, generation, revision, pending files/bytes, error, retry, remove with confirmation) and an add-cloud selector. Storage dialogs no longer have an owner field.
- **SSE:** `/api/v1/events` invalidates repository, tree/blob/commits, snapshots and system queries; pending repository details also poll while syncing.
- **Safety:** sanitized Markdown raw HTML; raw HTML/JS/CSS served as attachments; inline SVG sandbox CSP; `nosniff`.
- **Stable layout:** `html` uses `overflow-y: scroll` with `scrollbar-gutter: stable`, keeping content aligned when a scrollbar appears, a route changes height, or a dialog locks background scrolling.
- **Responsive:** tested at 320–2560 px; top nav at md+, sheet menu below; no horizontal overflow across routes, dialogs and languages.

## Non-goals for 0.0.1

Single admin only (no teams or roles), no built-in repository issues, pull requests or CI, no Git LFS, no sub-path hosting, no application-level encryption at rest, and no automatic cleanup of incomplete repository residue. The project does not accept code contributions or cooperation; issues are the only feedback channel.
