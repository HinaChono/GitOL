import * as React from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { ApiError, getCsrfToken, setCsrfToken } from '@/api/client'
import { fetchMe } from '@/api/auth'
import type { LoginResponse } from '@/api/types'

type AuthStatus = 'loading' | 'authed' | 'guest'

interface AuthContextValue {
  status: AuthStatus
  user: { name: string; role: string } | null
  login: (password: string) => Promise<void>
  logout: () => Promise<void>
  refresh: () => Promise<void>
}

const AuthContext = React.createContext<AuthContextValue | null>(null)

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const queryClient = useQueryClient()
  const [status, setStatus] = React.useState<AuthStatus>('loading')
  const [user, setUser] = React.useState<{ name: string; role: string } | null>(null)

  const applyMe = React.useCallback((me: { csrf_token: string; user: { name: string; role: string } }) => {
    setCsrfToken(me.csrf_token)
    setUser(me.user)
    setStatus('authed')
  }, [])

  const clearAuth = React.useCallback(() => {
    setCsrfToken('')
    setUser(null)
    setStatus('guest')
  }, [])

  const refresh = React.useCallback(async () => {
    try {
      applyMe(await fetchMe())
    } catch {
      clearAuth()
    }
  }, [applyMe, clearAuth])

  React.useEffect(() => {
    let active = true
    fetchMe().then(
      (me) => {
        if (active) applyMe(me)
      },
      () => {
        if (active) clearAuth()
      },
    )
    return () => {
      active = false
    }
  }, [applyMe, clearAuth])

  React.useEffect(() => {
    const onUnauthorized = () => clearAuth()
    window.addEventListener('gitol:unauthorized', onUnauthorized)
    return () => window.removeEventListener('gitol:unauthorized', onUnauthorized)
  }, [clearAuth])

  const login = React.useCallback(
    async (password: string) => {
      const res = await fetch('/api/v1/auth/login', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json', Accept: 'application/json' },
        body: JSON.stringify({ password }),
      })
      const text = await res.text()
      if (!res.ok) {
        let code = `http_${res.status}`
        let message = res.statusText
        try {
          const parsed = JSON.parse(text) as { error?: { code?: string; message?: string } }
          if (parsed.error?.code) {
            code = parsed.error.code
            message = parsed.error.message ?? message
          }
        } catch {
          // ignore
        }
        throw new ApiError(res.status, code, message)
      }
      const body = JSON.parse(text) as LoginResponse
      setCsrfToken(body.csrf_token)
      setUser(body.user)
      queryClient.clear()
      setStatus('authed')
    },
    [queryClient],
  )

  const logout = React.useCallback(async () => {
    try {
      await fetch('/api/v1/auth/logout', { method: 'POST', credentials: 'same-origin', headers: { 'X-GitOL-CSRF': getCsrfToken() } })
    } catch {
      // ignore network errors on logout
    }
    setCsrfToken('')
    setUser(null)
    queryClient.clear()
    setStatus('guest')
  }, [queryClient])

  const value = React.useMemo(() => ({ status, user, login, logout, refresh }), [status, user, login, logout, refresh])
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

export function useAuth(): AuthContextValue {
  const ctx = React.useContext(AuthContext)
  if (!ctx) throw new Error('useAuth must be used inside AuthProvider')
  return ctx
}
