export interface ApiErrorEnvelope {
  error: { code: string; message: string; details?: unknown }
}

export interface LoginResponse {
  user: { name: string; role: string }
  csrf_token: string
}

export type MeResponse = LoginResponse

export interface StorageCapabilities {
  conditional_put: boolean
  exclusive_dir: boolean
  server_lock: boolean
  read_after_write: boolean
  multipart: boolean
}

export type ProbeState = 'verified' | 'unverified' | 'unreachable'

export interface ProbeView {
  state: ProbeState
  tier?: 'full' | 'limited'
  mode?: 'cas' | 'server-lock' | 'single-writer'
  capabilities?: StorageCapabilities
  warnings?: string[]
  probed_at?: string
  expires_at?: string
  error?: string
}

export interface StorageView {
  id: string
  type: 's3' | 'webdav' | string
  description?: string
  coordination: 'auto' | 'single-writer' | string
  config: Record<string, unknown>
  probe: ProbeView
  repo_count: number
}

export interface ProbeHTTPResponse {
  ok: boolean
  probe?: {
    tier: 'full' | 'limited'
    mode: 'cas' | 'server-lock' | 'single-writer'
    capabilities?: StorageCapabilities
    warnings?: string[]
  }
  error?: { code: string; message: string; details?: unknown }
}

export interface StorageInput {
  id: string
  type: 's3' | 'webdav'
  description?: string
  coordination?: 'auto' | 'single-writer'
  mode?: 'attach' | 'initialize'
  endpoint?: string
  region?: string
  bucket?: string
  prefix?: string
  path_style?: boolean
  access_key?: string
  secret_key?: string
  session_token?: string
  url?: string
  username?: string
  password?: string
  ca_cert?: string
}

export interface StoragePatch {
  description?: string
  coordination?: string
  endpoint?: string
  region?: string
  bucket?: string
  prefix?: string
  path_style?: boolean
  access_key?: string
  secret_key?: string
  session_token?: string
  url?: string
  username?: string
  password?: string
  ca_cert?: string
}

export interface ConnectionView {
  storage: string
  type?: string
  storage_description?: string
  coordination?: string
  tier?: string
  mode?: string
  probe_state?: string
  status: 'idle' | 'queued' | 'uploading' | 'error' | 'unknown' | string
  pending_files: number
  pending_bytes: number
  last_error?: string
  attempts?: number
  desired_revision: number
  synced_revision: number
  generation: number
  updated_at?: string
  last_synced_at?: string
}

export interface RepoListItem {
  repo_id: string
  owner: string
  name: string
  description: string
  default_branch: string
  object_format: string
  connections: ConnectionView[]
  sync_status: 'synced' | 'pending' | 'error' | 'unconfigured' | string
  generation: number
  empty: boolean
  updated_at: string
}

export interface RepoDetail {
  repo_id: string
  owner: string
  name: string
  description: string
  default_branch: string
  object_format: string
  connections: ConnectionView[]
  sync_status: string
  generation: number
  empty: boolean
  created_at: string
  updated_at: string
  clone_url: string
}

export interface TreeEntry {
  name: string
  path: string
  type: 'file' | 'dir' | 'commit' | string
  mode: string
  oid: string
  size: number
}

export interface CommitSummary {
  sha: string
  short_sha: string
  subject: string
  author_name: string
  author_email: string
  author_date: string
  committer_name: string
  committer_email: string
  committer_date: string
  parents: string[]
  body?: string
}

export interface RepoTreeResponse {
  ref: string
  path: string
  empty: boolean
  commit: CommitSummary | null
  entries: TreeEntry[]
  readme: { name: string; path: string; oid: string } | null
}

export interface BlobResponse {
  path: string
  name: string
  oid: string
  mode: string
  size: number
  binary: boolean
  truncated: boolean
  content?: string
  download_url: string
}

export interface CommitsResponse {
  items: CommitSummary[]
  next_cursor: string | null
}

export interface DiffFile {
  path: string
  additions: number
  deletions: number
  binary?: boolean
}

export interface DiffResponse {
  sha: string
  files: DiffFile[]
  patch: string
  truncated: boolean
}

export interface RefInfo {
  name: string
  ref: string
  commit: string
  tag_oid?: string
  annotated?: boolean
  subject?: string
  date?: string
  is_default?: boolean
}

export interface BranchesResponse {
  default_branch: string
  items: RefInfo[]
}

export interface TagsResponse {
  items: RefInfo[]
}

export interface SnapshotItem {
  generation: number
  snapshot: string
  created_at: string
  writer: string
  reason: string
  refs_count: number
  objects_count?: number
  blobs_count?: number
  size_bytes: number
}

export interface SnapshotsResponse {
  items: SnapshotItem[]
  current_generation: number
  retention: { keep_snapshots: number; keep_days: number }
}

export interface Job {
  id: string
  type: string
  status: 'pending' | 'running' | 'succeeded' | 'failed' | string
  created_at: string
  started_at?: string
  finished_at?: string
  result?: unknown
  error?: string
}

export interface TokenView {
  id: string
  label: string
  scopes: string[]
  created_at: string
  last_used_at?: string
}

export interface CryptoStatus {
  go_version: string
  tls_enabled: boolean
  require_pq: boolean
  min_tls_version: string
  curves: string[]
  cert_key_algorithm?: string
  is_pq_cert: boolean
  policy: string
  warnings?: string[]
}

export interface SystemStatus {
  version: string
  commit: string
  default_owner?: string
  go_version: string
  git_version: string
  public_url: string
  bind: string
  uptime_seconds: number
  cache: { max_bytes: number; used_bytes: number }
  storages: StorageView[]
  jobs: Job[]
  incomplete: string[]
  crypto: CryptoStatus
}
