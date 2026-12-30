import { apiFetch } from './client'
import type { MeResponse, TokenView } from './types'

export async function fetchMe(): Promise<MeResponse> {
  return apiFetch<MeResponse>('/api/v1/auth/me', { skipAuthEvent: true })
}

export async function changePassword(currentPassword: string, newPassword: string): Promise<void> {
  await apiFetch<void>('/api/v1/auth/password', {
    method: 'POST',
    body: { current_password: currentPassword, new_password: newPassword },
    skipAuthEvent: true,
  })
}

export async function listTokens(): Promise<{ items: TokenView[] }> {
  return apiFetch<{ items: TokenView[] }>('/api/v1/tokens')
}

export async function createToken(label: string, scopes: string[]): Promise<{ token: TokenView; secret: string }> {
  return apiFetch<{ token: TokenView; secret: string }>('/api/v1/tokens', { method: 'POST', body: { label, scopes } })
}

export async function revokeToken(id: string): Promise<void> {
  await apiFetch<void>(`/api/v1/tokens/${encodeURIComponent(id)}`, { method: 'DELETE' })
}
