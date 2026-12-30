import { apiFetch } from './client'
import type { Job, SystemStatus } from './types'

export async function getSystemStatus(): Promise<SystemStatus> {
  return apiFetch<SystemStatus>('/api/v1/system/status')
}

export async function rebuildCache(): Promise<Job> {
  return apiFetch<Job>('/api/v1/system/cache/rebuild', { method: 'POST' })
}

export async function getJob(id: string): Promise<Job> {
  return apiFetch<Job>(`/api/v1/jobs/${encodeURIComponent(id)}`)
}
