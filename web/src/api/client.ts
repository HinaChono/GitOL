import type { ApiErrorEnvelope } from './types'

export class ApiError extends Error {
  status: number
  code: string
  details?: unknown

  constructor(status: number, code: string, message: string, details?: unknown) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.details = details
  }
}

let csrfToken = ''

export function setCsrfToken(token: string) {
  csrfToken = token
}

export function getCsrfToken() {
  return csrfToken
}

export interface FetchOptions {
  method?: string
  body?: unknown
  signal?: AbortSignal
  headers?: Record<string, string>
  skipAuthEvent?: boolean
  raw?: boolean
}

export async function apiFetch<T>(path: string, opts: FetchOptions = {}): Promise<T> {
  const method = (opts.method ?? 'GET').toUpperCase()
  const headers: Record<string, string> = { Accept: 'application/json', ...(opts.headers ?? {}) }
  let body: BodyInit | undefined
  if (opts.body !== undefined) {
    headers['Content-Type'] = 'application/json'
    body = JSON.stringify(opts.body)
  }
  if (method !== 'GET' && method !== 'HEAD' && csrfToken) {
    headers['X-GitOL-CSRF'] = csrfToken
  }
  let res: Response
  try {
    res = await fetch(path, { method, headers, body, credentials: 'same-origin', signal: opts.signal })
  } catch (err) {
    if ((err as Error).name === 'AbortError') throw err
    throw new ApiError(0, 'network_error', 'Network request failed')
  }
  if (res.status === 204) return undefined as T
  const text = await res.text()
  if (!res.ok) {
    let code = `http_${res.status}`
    let message = res.statusText || 'Request failed'
    let details: unknown
    try {
      const parsed = JSON.parse(text) as ApiErrorEnvelope
      if (parsed?.error?.code) {
        code = parsed.error.code
        message = parsed.error.message || message
        details = parsed.error.details
      }
    } catch {
      if (text.trim()) message = text.trim().slice(0, 200)
    }
    if (res.status === 401 && !opts.skipAuthEvent && !path.endsWith('/auth/login')) {
      window.dispatchEvent(new CustomEvent('gitol:unauthorized'))
    }
    throw new ApiError(res.status, code, message, details)
  }
  if (text === '') return undefined as T
  try {
    return JSON.parse(text) as T
  } catch {
    return text as unknown as T
  }
}

export async function apiDownload(path: string, opts: FetchOptions = {}): Promise<{ blob: Blob; filename: string; contentType: string }> {
  const res = await fetch(path, { method: opts.method ?? 'GET', credentials: 'same-origin', headers: opts.headers })
  if (!res.ok) {
    let code = `http_${res.status}`
    let message = res.statusText || 'Download failed'
    try {
      const parsed = (await res.json()) as ApiErrorEnvelope
      if (parsed?.error?.code) {
        code = parsed.error.code
        message = parsed.error.message || message
      }
    } catch {
      // ignore
    }
    if (res.status === 401) window.dispatchEvent(new CustomEvent('gitol:unauthorized'))
    throw new ApiError(res.status, code, message)
  }
  const cd = res.headers.get('Content-Disposition') ?? ''
  let filename = 'download'
  const utf8 = /filename\*=UTF-8''([^;]+)/i.exec(cd)
  const plain = /filename="?([^";]+)"?/i.exec(cd)
  if (utf8) {
    try {
      filename = decodeURIComponent(utf8[1])
    } catch {
      filename = utf8[1]
    }
  } else if (plain) {
    filename = plain[1]
  }
  return { blob: await res.blob(), filename, contentType: res.headers.get('Content-Type') ?? 'application/octet-stream' }
}
