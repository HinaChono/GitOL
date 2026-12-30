# Storage providers and compatibility

GitOL never assumes that an S3-compatible or WebDAV endpoint implements the primitives it claims. Every connection is probed with real writes and **negative tests**, and the results determine how — or whether — GitOL will write to it.

## Capability probing

`internal/core/storage.Probe` exercises the backend under a unique temporary prefix `<root>/.gitol-probe/<uuid>/` and cleans up afterwards:

1. **Basic operations:** `Put` → immediate `Get` (content must match) → `Stat` (non-empty ETag if supported) → `List` → `Delete`.
2. **Conditional writes (CAS candidate):** `Put(If-None-Match: *)` must succeed once and fail on retry; `Put(If-Match: wrong)` must fail; `Put(If-Match: correct)` must succeed and verify. Servers that ignore conditional headers are reported as `conditional_put = false`.
3. **Exclusive directory (WebDAV):** first `MKCOL` succeeds, repeated `MKCOL` fails, existing members survive a repeated `MKCOL`.
4. **Server lock (WebDAV):** exclusive `LOCK` succeeds; a conflicting second `LOCK` fails; `PUT` without/with the wrong token fails; correct token succeeds; refresh works; unlock releases.
5. **Read-after-write:** an immediate re-read must see the written object. Failure sets `read_after_write = false` with a warning (CAS/LOCK remain the atomicity authority, but reads on eventually consistent stores may fail intermittently).
6. **Large uploads (conformance tests, not part of every interactive probe):** `Probe` reports adapter-level large-upload support (`multipart = true` for S3, `false` for WebDAV when the >16 MiB option is not exercised). S3 multipart uploads and WebDAV streaming PUTs are covered by the storage conformance tests and the live S3 suite. This flag is informational and does not downgrade the tier.

Results are cached in `<data_dir>/probe-cache.json` for 24 hours keyed by a SHA-256 fingerprint of the resolved connection config (credentials included; only the hash is stored). Any credential or endpoint change invalidates the cache. The **write gate** used by push, repo create/delete, metadata edits, restore and GC requires a fresh verified record or performs a synchronous probe (default 20 s timeout) before the transaction.

| Probed capability | Needed for |
| :--- | :--- |
| `conditional_put` | `cas` mode (true `If-Match` + `If-None-Match`) |
| `server_lock` + `exclusive_dir` | `server-lock` mode |
| `read_after_write` | reliability of reads immediately after commits; warning only |
| `multipart` | adapter-level large-upload flag (S3 true); informational, warning only |

### Tiers and coordination modes

| Tier | Condition | Preferred mode | `coordination = "auto"` | `coordination = "single-writer"` |
| :--- | :--- | :--- | :--- | :--- |
| `full` | `conditional_put` | `cas` | allowed | forced `single-writer` (warned) |
| `full` | `server_lock && exclusive_dir` (without conditional PUT) | `server-lock` | allowed | forced `single-writer` (warned) |
| `limited` | neither | `single-writer` | **writes refused** (`storage_not_writable`) | allowed (explicit opt-in, warned) |

`POST /api/v1/storages/test` (unsaved candidate), `POST /api/v1/storages/{id}/test` (saved connection, refreshes cache) and the UI's **Test connection** button run the probe synchronously and return the full report: tier, preferred mode, capabilities, warnings, and error details. `GET /api/v1/storages` reports the cached probe state (`unverified`, `verified`, `unreachable`).

## Verified in this repository

The following combinations are exercised automatically by the test suite:

| Backend | How it is tested | Result |
| :--- | :--- | :--- |
| **VersityGW v1.12.0** (S3 API, POSIX backend) | `internal/core/storage/s3` live tests; `TestS3LiveTwoInstancesGitHosting` (two GitOL instances sharing one prefix over real HTTP + git push/clone/pull); local integration test suite | ✅ `conditional_put`, `read_after_write`, `multipart`; tier `full`, mode `cas` |
| **GitOL WebDAV test server** — conditional PUT + server LOCK | `internal/core/storage` conformance + `TestTwoInstancesWebDAVCAS` | ✅ tier `full`, mode `cas` |
| **GitOL WebDAV test server** — LOCK + exclusive MKCOL, no conditional PUT | `TestTwoInstancesWebDAVServerLock` | ✅ tier `full`, mode `server-lock` |
| **GitOL WebDAV test server** — basic operations only | `TestTwoInstancesWebDAVSingleWriterFallback` | ✅ tier `limited`, auto rejected, explicit `single-writer` works |

To run the live S3 tests yourself, start a gateway (VersityGW example):

```bash
mkdir -p /tmp/vgw/gitolbucket
ROOT_ACCESS_KEY=testaccess ROOT_SECRET_KEY=testsecret \
  versitygw --port 127.0.0.1:7070 posix /tmp/vgw &

export GITOL_TEST_S3_ENDPOINT=http://127.0.0.1:7070
export GITOL_TEST_S3_REGION=us-east-1
export GITOL_TEST_S3_BUCKET=gitolbucket
export GITOL_TEST_S3_PREFIX=gitol-test
export GITOL_TEST_S3_ACCESS_KEY=testaccess
export GITOL_TEST_S3_SECRET_KEY=testsecret

go test -tags=integration ./tests/integration/... -run TestS3Live -v
go test ./internal/core/storage/s3/ -run TestS3Live -v
```

## S3-compatible storage

**Configuration fields:** `endpoint`, `region`, `bucket`, `prefix` (optional), `path_style` (default `true`; set `false` for virtual-hosted style on AWS), `access_key`, `secret_key`, optional `session_token`.

- Uses AWS SDK for Go v2; objects larger than 16 MiB are uploaded with multipart upload (sequential 16 MiB parts). Conditional `If-Match` values are sent as quoted HTTP entity tags. No bucket is created and no bucket policy/ACL is modified.
- Required object permissions (scope to the configured prefix):

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": ["s3:ListBucket", "s3:GetBucketLocation"],
      "Resource": "arn:aws:s3:::my-gitol-bucket",
      "Condition": { "StringLike": { "s3:prefix": ["gitol/*", "gitol"] } }
    },
    {
      "Effect": "Allow",
      "Action": [
        "s3:GetObject", "s3:PutObject", "s3:DeleteObject",
        "s3:AbortMultipartUpload", "s3:ListMultipartUploadParts"
      ],
      "Resource": "arn:aws:s3:::my-gitol-bucket/gitol/*"
    }
  ]
}
```

> Multipart permission names vary slightly by provider (`ListMultipartUploadParts` maps to `s3:ListMultipartUploadParts` on AWS; some S3-compatible services accept `s3:ListBucketMultipartUploads`). GitOL only needs the actions listed above.

**Expected compatibility (not automatically verified here — always click Test connection):**

| Provider | Notes |
| :--- | :--- |
| AWS S3 | Modern S3 supports conditional writes (`If-None-Match`/`If-Match` on PutObject). Use the real region, optionally `path_style = false`, and session tokens for assumed roles. |
| MinIO | Typically supports conditional PUT and multipart; probe decides. |
| Cloudflare R2 | Probe decides; if `conditional_put` is missing, the connection reports `limited` — either use an endpoint/version with conditional writes or explicitly choose `single-writer` with one writing instance. |
| Backblaze B2 S3 API | Probe decides; check `path_style` and multipart availability. |
| Alibaba Cloud OSS / others | Probe decides; region and signing details must match the provider's S3 API documentation. |

Warnings from the probe (`read_after_write = false`, missing conditional writes, or S3 adapters reporting `multipart = false` if capability probing is extended) appear on the Storage page and in `GET /api/v1/system/status`. Do not ignore them: writes to an eventually consistent store may fail transiently and are retried by the background upload queue; on S3-compatible services without multipart support, individual blobs larger than the single-PUT limit will fail to upload (retry remains queued); WebDAV servers may impose per-file body limits.

**S3-specific failure:** a limited backend saved with `coordination = "single-writer"` bypasses conditional writes; you must guarantee that exactly one GitOL instance writes to that folder at a time (second instance should use `attach`/read-only or not run).

## WebDAV storage

**Configuration fields:** `url` (root collection URL), `username`, `password`, optional `ca_cert` (PEM file path on the GitOL host for private/self-signed CAs). TLS verification is always enabled; there is no insecure toggle. Authentication is HTTP Basic.

The client (`internal/core/storage/webdav`) uses only widely-supported methods: `PROPFIND` (Depth: 1, parsing `getetag`, `getcontentlength`, `getlastmodified`, `resourcetype`), `GET`, `HEAD`, `PUT` (with known `Content-Length` and `If-Match` / `If-None-Match` / `If: (<lock-token>)` as appropriate), `DELETE`, `MKCOL` and `LOCK`/`UNLOCK`. It does not rely on `MOVE`/`COPY`, `Depth: infinity`, quotas or ETags being SHA-1 hashes. Idempotent requests (no body or replayable body: GET/HEAD/DELETE/PROPFIND/MKCOL/LOCK and small PUTs) retry 429/503 responses up to twice with bounded backoff, honoring `Retry-After` when it is at most 5 seconds.

**Expected compatibility (probe before trusting):**

| Server | Notes |
| :--- | :--- |
| **GitOL `webdavtest`** | Verified in all three modes (requires `ConditionalPut`, `ServerLock`, optional auth). Used in the test suites and the E2E demo harness. |
| Apache `mod_dav` | Usually supports `LOCK` and `MKCOL`; whether `If-Match` is enforced consistently must be confirmed by the probe (`server-lock` if only LOCK/MKCOL are reliable). |
| Nginx WebDAV modules | `MKCOL`/`PUT` are common; most builds lack `LOCK` → expect `limited` unless conditional PUT is reliably enforced. |
| Nextcloud / ownCloud WebDAV | Common choice for personal hosting; depends on server version and locking configuration. Attach the target folder as the storage root URL and folder-level credentials/app password. |
| `wsgidav`, `rclone serve webdav`, SabreDAV | Can provide LOCK and MKCOL; semantics differ by version/configuration — rely on the probe result. |
| Reverse proxies in front of WebDAV | Must pass `LOCK`/`UNLOCK`, `If`, and `Destination`/`Timeout` headers; buffering is fine for PUT with Content-Length. |

A WebDAV server that accepts conditional headers in ways the probe rejects (e.g. ignores `If-Match` or does not exclude concurrent locks with `423 Locked`) is classified `limited`. Choose `single-writer` only if you are certain no other GitOL instance writes to the folder. Never run `auto` against a limited server: GitOL will refuse all writes with `storage_not_writable`.

### Common WebDAV pitfalls

- **Base URL:** must point at an existing collection/folder (GitOL creates `.gitol/` inside it, not the collection itself). Trailing slash is normalized.
- **Self-signed certificates:** provide the PEM CA file path in Advanced options; otherwise the probe fails with a certificate error.
- **Case sensitivity & encoding:** object names are lowercase ASCII; paths with spaces/UTF-8 belong to repository contents, not storage keys.
- **Quota / file size limits:** check that the server accepts 16 MiB+ PUT requests or configure `cache`/probe accordingly.

## Running a probe from the command line

With an admin session cookie and CSRF token:

```bash
curl -sS -X POST http://127.0.0.1:7280/api/v1/storages/test \
  -H 'Content-Type: application/json' \
  -H "X-GitOL-CSRF: $CSRF" \
  -b cookies.txt \
  -d '{"id":"probe-s3","type":"s3","endpoint":"http://127.0.0.1:7070","region":"us-east-1","bucket":"gitolbucket","prefix":"test","path_style":true,"access_key":"testaccess","secret_key":"testsecret","coordination":"auto"}'
```

The response is synchronous:

```json
{
  "ok": true,
  "probe": {
    "tier": "full",
    "mode": "cas",
    "capabilities": {
      "conditional_put": true,
      "exclusive_dir": false,
      "server_lock": false,
      "read_after_write": true,
      "multipart": true
    }
  }
}
```

Probe failures return `{"ok":false,"error":{"code":"...","message":"..."}}` with HTTP 200 (see [docs/api/openapi.yaml](api/openapi.yaml)). Log in via `POST /api/v1/auth/login` to obtain the cookie and CSRF token.
