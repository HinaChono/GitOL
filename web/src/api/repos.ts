import { apiFetch } from './client'
import type {
  BlobResponse,
  BranchesResponse,
  CommitSummary,
  CommitsResponse,
  DiffResponse,
  Job,
  RepoDetail,
  RepoListItem,
  RepoTreeResponse,
  SnapshotsResponse,
  TagsResponse,
} from './types'

export interface RepoKey {
  owner: string
  repo: string
}

export function repoBasePath(k: RepoKey): string {
  return `/api/v1/repos/${encodeURIComponent(k.owner)}/${encodeURIComponent(k.repo)}`
}

export async function listRepos(opts: { q?: string } = {}): Promise<{ items: RepoListItem[] }> {
  const q = new URLSearchParams()
  if (opts.q) q.set('q', opts.q)
  const qs = q.toString()
  return apiFetch<{ items: RepoListItem[] }>(`/api/v1/repos${qs ? `?${qs}` : ''}`)
}

export interface CreateRepoInput {
  storages: string[]
  owner?: string
  name: string
  description?: string
  default_branch?: string
  object_format?: string
}

export async function createRepo(input: CreateRepoInput): Promise<RepoDetail> {
  return apiFetch<RepoDetail>('/api/v1/repos', { method: 'POST', body: input })
}

export async function getRepo(k: RepoKey): Promise<RepoDetail> {
  return apiFetch<RepoDetail>(repoBasePath(k))
}

export async function patchRepo(k: RepoKey, patch: { owner?: string; description?: string; default_branch?: string }): Promise<RepoDetail> {
  return apiFetch<RepoDetail>(repoBasePath(k), { method: 'PATCH', body: patch })
}

export async function deleteRepo(k: RepoKey): Promise<void> {
  const confirm = `${k.owner}/${k.repo}`
  await apiFetch<void>(`${repoBasePath(k)}?confirm=${encodeURIComponent(confirm)}`, { method: 'DELETE' })
}

export async function addRepoConnection(k: RepoKey, storage: string): Promise<RepoDetail> {
  return apiFetch<RepoDetail>(`${repoBasePath(k)}/connections`, { method: 'POST', body: { storage } })
}

export async function removeRepoConnection(k: RepoKey, storage: string): Promise<RepoDetail> {
  return apiFetch<RepoDetail>(`${repoBasePath(k)}/connections/${encodeURIComponent(storage)}`, { method: 'DELETE' })
}

export async function retryRepoConnection(k: RepoKey, storage: string): Promise<RepoDetail> {
  return apiFetch<RepoDetail>(`${repoBasePath(k)}/connections/${encodeURIComponent(storage)}/sync`, { method: 'POST' })
}

export async function getTree(k: RepoKey, ref: string, path: string, signal?: AbortSignal): Promise<RepoTreeResponse> {
  const q = new URLSearchParams()
  if (ref) q.set('ref', ref)
  if (path) q.set('path', path)
  return apiFetch<RepoTreeResponse>(`${repoBasePath(k)}/tree?${q.toString()}`, { signal })
}

export async function getBlob(k: RepoKey, ref: string, path: string, signal?: AbortSignal): Promise<BlobResponse> {
  const q = new URLSearchParams({ ref, path })
  return apiFetch<BlobResponse>(`${repoBasePath(k)}/blob?${q.toString()}`, { signal })
}

export function rawURL(k: RepoKey, ref: string, path: string): string {
  const q = new URLSearchParams({ ref, path })
  return `${repoBasePath(k)}/raw?${q.toString()}`
}

export function archiveURL(k: RepoKey, ref: string, format: 'zip' | 'tar.gz'): string {
  const q = new URLSearchParams({ ref, format })
  return `${repoBasePath(k)}/archive?${q.toString()}`
}

export async function getCommits(
  k: RepoKey,
  opts: { ref: string; path?: string; limit?: number; cursor?: string | null },
  signal?: AbortSignal,
): Promise<CommitsResponse> {
  const q = new URLSearchParams({ ref: opts.ref })
  if (opts.path) q.set('path', opts.path)
  if (opts.limit) q.set('limit', String(opts.limit))
  if (opts.cursor) q.set('cursor', opts.cursor)
  return apiFetch<CommitsResponse>(`${repoBasePath(k)}/commits?${q.toString()}`, { signal })
}

export async function getCommit(k: RepoKey, sha: string): Promise<CommitSummary> {
  return apiFetch<CommitSummary>(`${repoBasePath(k)}/commits/${encodeURIComponent(sha)}`)
}

export async function getDiff(k: RepoKey, sha: string): Promise<DiffResponse> {
  return apiFetch<DiffResponse>(`${repoBasePath(k)}/commits/${encodeURIComponent(sha)}/diff`)
}

export async function getBranches(k: RepoKey): Promise<BranchesResponse> {
  return apiFetch<BranchesResponse>(`${repoBasePath(k)}/branches`)
}

export async function deleteBranch(k: RepoKey, name: string): Promise<RepoDetail> {
  const encoded = name.split('/').map(encodeURIComponent).join('/')
  return apiFetch<RepoDetail>(`${repoBasePath(k)}/branches/${encoded}`, { method: 'DELETE' })
}

export async function getTags(k: RepoKey): Promise<TagsResponse> {
  return apiFetch<TagsResponse>(`${repoBasePath(k)}/tags`)
}

export async function deleteTag(k: RepoKey, name: string): Promise<RepoDetail> {
  const encoded = name.split('/').map(encodeURIComponent).join('/')
  return apiFetch<RepoDetail>(`${repoBasePath(k)}/tags/${encoded}`, { method: 'DELETE' })
}

export async function getSnapshots(k: RepoKey): Promise<SnapshotsResponse> {
  return apiFetch<SnapshotsResponse>(`${repoBasePath(k)}/snapshots`)
}

export async function restoreSnapshot(k: RepoKey, generation: number): Promise<RepoDetail> {
  return apiFetch<RepoDetail>(`${repoBasePath(k)}/snapshots/${generation}/restore`, { method: 'POST' })
}

export async function runGC(k: RepoKey): Promise<Job> {
  return apiFetch<Job>(`${repoBasePath(k)}/gc`, { method: 'POST' })
}
