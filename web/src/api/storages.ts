import { apiFetch } from './client'
import type { ProbeHTTPResponse, StorageInput, StoragePatch, StorageView } from './types'

export async function listStorages(): Promise<{ items: StorageView[] }> {
  return apiFetch<{ items: StorageView[] }>('/api/v1/storages')
}

export async function getStorage(id: string): Promise<StorageView> {
  return apiFetch<StorageView>(`/api/v1/storages/${encodeURIComponent(id)}`)
}

export async function createStorage(input: StorageInput): Promise<StorageView> {
  return apiFetch<StorageView>('/api/v1/storages', { method: 'POST', body: input })
}

export async function updateStorage(id: string, patch: StoragePatch): Promise<StorageView> {
  return apiFetch<StorageView>(`/api/v1/storages/${encodeURIComponent(id)}`, { method: 'PATCH', body: patch })
}

export async function deleteStorage(id: string): Promise<void> {
  await apiFetch<void>(`/api/v1/storages/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export async function testStorageCandidate(input: StorageInput): Promise<ProbeHTTPResponse> {
  return apiFetch<ProbeHTTPResponse>('/api/v1/storages/test', { method: 'POST', body: input, skipAuthEvent: true })
}

export async function testStorageSaved(id: string): Promise<ProbeHTTPResponse> {
  return apiFetch<ProbeHTTPResponse>(`/api/v1/storages/${encodeURIComponent(id)}/test`, { method: 'POST', skipAuthEvent: true })
}

export async function refreshStorage(id: string): Promise<StorageView> {
  return apiFetch<StorageView>(`/api/v1/storages/${encodeURIComponent(id)}/refresh`, { method: 'POST' })
}
