# Cloud storage format (format_version = 2)

GitOL stores repositories in an ordinary WebDAV or S3 folder using a small,
versioned **flat-file** format. Repository files are content-addressed blobs,
loose Git metadata objects, recursive tree indexes and JSON snapshots. Browsing reads `state.json`, the current snapshot, one tree
index and, when a file is opened, only that file's blob.

## Directory layout

```text
<storage-root>/.gitol/
  manifest.json                              immutable root manifest (no owner binding)
  repos/<name>/
    state.json                               ONLY mutable object: metadata + snapshot pointer + generation + inline lease
    snapshots/<gen:06d>-<rand:8hex>.json     immutable snapshot manifests (generation >= 1)
    trees/<treeOID>.json                     immutable recursive flat tree index for a root tree
    blobs/<blobOID>                          immutable raw Git blob content (one repository file)
    objects/<oid>                            immutable loose Git objects for commits, trees and tags
```

- Cloud connection configuration is **not bound to an owner**. Ownership is
  stored per repository in `state.json` (and in GitOL's local repository
  metadata) and can be changed at any time; every connected copy converges to
  the new owner.
- A repository's cloud copy is identified by `repos/<name>` plus `repo_id` in
  `state.json`. Multiple storage connections may hold copies with the same
  `repo_id`, forming one logical repository.
- **A copy exists if and only if a valid `state.json` exists.** Prefixes without
  one are residue and are never auto-cleaned.
- All JSON is UTF-8 without BOM; times are RFC 3339 UTC; keys are `snake_case`.
  Unknown fields are ignored on read.

## `manifest.json`

```json
{
  "schema": "gitol.manifest",
  "format_version": 2,
  "created_at": "2026-12-30T00:00:00Z"
}
```

Initialization and attach use the same exclusive-claim rules; the manifest no
longer binds an owner. A manifest with a newer `format_version` is rejected with
`unsupported_format_version`.

## `state.json`

```json
{
  "schema": "gitol.state",
  "format_version": 2,
  "repo_id": "ab15a0266162b0ac",
  "owner": "acme",
  "name": "aurora-notes",
  "description": "Offline-first notes",
  "default_branch": "main",
  "object_format": "sha1",
  "created_at": "2026-12-30T00:00:00Z",
  "generation": 1,
  "snapshot": "snapshots/000001-1a2b3c4d.json",
  "updated_at": "2026-12-30T00:05:00Z",
  "lock": null
}
```

| Field | Rules |
| :--- | :--- |
| `repo_id` | Random 16-hex logical repository identifier shared by all cloud copies. |
| `owner`, `name` | Per-repository owner slug and repository name; `name` equals the `repos/<name>` segment and never contains the owner. |
| `description`, `default_branch`, `object_format` | Description is at most 500 characters; default branch follows Git ref rules; object format is `sha1` or `sha256` and cannot change after creation. |
| `generation` | Incremented by one per state/snapshot commit; metadata-only updates do not change it. |
| `snapshot` | `null` for generation 0, otherwise the chain-tip snapshot path. |
| `lock` | Inline CAS lease (or diagnostic for server-lock mode) using the lease/fencing protocol below. |

## Snapshots

Snapshots list the complete reachable inventory of the repository so every
cloud copy is self-describing and garbage collection can find reachable files directly:

```json
{
  "schema": "gitol.snapshot",
  "format_version": 2,
  "generation": 1,
  "parent": null,
  "created_at": "2026-12-30T00:05:00Z",
  "writer": "inst_3f2c...",
  "reason": "push",
  "refs": { "refs/heads/main": "4aa55..." },
  "ref_commits": { "refs/heads/main": "4aa55..." },
  "commit_trees": { "4aa55...": "5e250..." },
  "objects": [
    { "oid": "4aa55...", "type": "commit", "size": 147 },
    { "oid": "5e250...", "type": "tree", "size": 141 }
  ],
  "blobs": [
    { "oid": "560460...", "size": 23 }
  ]
}
```

- `parent` is the previous committed snapshot; `reason` is `push`, `web` or
  `restore`. OID format rules and committed-chain/orphan semantics are described below.
- `objects` is the sorted unique set of non-blob Git objects reachable from
  `refs`; `type` is `commit`, `tree` or `tag`. They are stored zlib-compressed
  as standard loose objects at `objects/<oid>`.
- `blobs` is the sorted unique set of blob OIDs and raw sizes reachable from
  `refs`; each is stored as raw content at `blobs/<oid>`.
- `ref_commits` maps each ref to its peeled commit; `commit_trees` maps every
  reachable commit to its root tree OID. Tree indexes exist for each unique root
  tree at `trees/<treeOID>.json`.

### Tree indexes

`trees/<treeOID>.json` is a flat recursive list of every blob/gitlink path in
that tree: `{path, mode, type, oid, size}`. Directory listings are derived by
filtering paths under the requested prefix; GitHub-style ordering (directories
first, case-insensitive name A–Z) is applied by the API. A file request reads
only that file's `blobs/<oid>`.

## Local cache, multi-cloud copies and per-file upload queue

GitOL keeps a durable local bare working repository per logical `repo_id`
(`data/repos/<repo_id>/repo.git`) and a canonical metadata file
(`data/repos/<repo_id>/meta.json`, including the connection list and current
owner). Git pushes are received into this local repository and acknowledged
only after the changed files have been copied from Git into the durable local
cache and recorded in `data/queue/<repo_id>/queue.json`.

Each connected cloud copy has its own target queue:

1. Changed blobs (`blobs/<oid>`), loose metadata objects (`objects/<oid>`) and
   tree indexes (`trees/<oid>.json`) are staged **one file at a time** under
   `data/queue/<repo_id>/staging/<storage-id>/` with a SHA-256 digest.
2. A background worker uploads pending files individually to that cloud with
   retry/backoff, then reads each object back from cloud storage and compares
   size and digest.
3. Only after read-back verification succeeds is that staged file deleted and
   removed from the queue.
4. Once no pending files remain, the worker acquires the cloud write lease via
   the existing CAS/WebDAV-lock protocol, writes a snapshot, and commits
   `state.json` (including owner/description/default-branch propagation). If
   the snapshot content is unchanged, a metadata-only state commit is made.

Failed uploads leave the staged files and queue state intact so a restart or a
retry resumes without losing accepted Git content. Local Git clone/fetch/browse
continues to work from the cached repository while a cloud is unavailable.
Adding a cloud connection copies the current desired repository files to a new
empty cloud state and enrolls it in the queue; removing a connection deletes
the cloud copy and its queue/staging state. At least one connection must remain.

## Write protocols

Repository create/delete, branch/tag deletion from the web UI, snapshot restore,
metadata edits and lease/fencing follow the transaction/lease rules described
above. Cloud state and snapshot commits are performed by the queue worker;
local web edits and ref deletions enqueue a new desired revision and converge
all targets in the background.

## Retention and garbage collection

Retention is the latest **100** snapshots plus snapshots newer than **7 days**
(instance-configurable in `txn.Manager`). GC under a `gc` lease:

1. Deletes chain snapshots outside the retention set.
2. Deletes orphan snapshot files older than the 24-hour grace period.
3. Deletes `objects/*`, `blobs/*` and `trees/*.json` not referenced by any
   retained snapshot once older than 24 hours. Unreliable timestamps are
   skipped conservatively.

## Failure matrix

| Failure | Cloud copy | Local cache/queue | Visible result |
| :--- | :--- | :--- | :--- |
| Git push while cloud unreachable | unchanged | push accepted; staged files and pending queue persisted | push succeeds; repo shows pending/error sync; retry/background worker converges |
| Upload verification fails | possibly partial/orphan files | staged file retained | connection status error with pending count; safe retry |
| Crash after upload before queue update | file may already exist | queue still pending | worker verifies existing object by digest and cleans without duplicate PUT |
| Crash after local ref update before queue enqueue | old snapshot | local Git has commit; startup repair re-enqueues | commit preserved locally and reconciled |
| Lease expiry/concurrent instance commit | newer writer state | worker retries commit/conflict | cloud snapshot is linearized by lease/CAS |
| Remove cloud / delete repo fails mid-way | partial copies | logical repo retained | error returned; missing copies are treated as already deleted on retry |

## Versioning and backup

GitOL 0.0.1 reads and writes `format_version = 2` only. Back up the cloud
folder and `data/repos`/`data/queue` if losing pending local pushes matters.
Local cache directories (`data/cache`) are disposable. Repositories can always
be exported via ZIP/tar.gz archives or a normal Git clone.
