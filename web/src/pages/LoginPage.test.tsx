import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { AuthProvider } from '@/auth/AuthProvider'
import { I18nProvider } from '@/i18n'
import { ThemeProvider } from '@/app/theme'
import { setCsrfToken } from '@/api/client'
import { LoginPage } from './LoginPage'

function jsonResponse(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

function renderLogin() {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <ThemeProvider>
      <I18nProvider>
        <QueryClientProvider client={client}>
          <AuthProvider>
            <MemoryRouter initialEntries={['/login']}>
              <Routes>
                <Route path="/login" element={<LoginPage />} />
                <Route path="/" element={<div>dashboard-home</div>} />
              </Routes>
            </MemoryRouter>
          </AuthProvider>
        </QueryClientProvider>
      </I18nProvider>
    </ThemeProvider>,
  )
}

describe('LoginPage', () => {
  beforeEach(() => {
    localStorage.clear()
    setCsrfToken('')
  })
  afterEach(() => {
    vi.restoreAllMocks()
    vi.unstubAllGlobals()
  })

  it('shows an error for invalid credentials', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.endsWith('/auth/me')) return jsonResponse(401, { error: { code: 'unauthorized', message: 'no session' } })
      if (url.endsWith('/auth/login')) return jsonResponse(401, { error: { code: 'invalid_credentials', message: 'invalid credentials' } })
      return jsonResponse(404, { error: { code: 'not_found', message: 'not found' } })
    })
    vi.stubGlobal('fetch', fetchMock)

    renderLogin()
    const user = userEvent.setup()
    const input = await screen.findByLabelText('Admin password')
    await user.type(input, 'wrong-password-0000')
    await user.click(screen.getByRole('button', { name: /sign in/i }))

    expect(await screen.findByRole('alert')).toHaveTextContent('Incorrect password.')
    expect(input).toHaveValue('')
  })

  it('logs in and navigates to the dashboard', async () => {
    const fetchMock = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.endsWith('/auth/me')) return jsonResponse(401, { error: { code: 'unauthorized', message: 'no session' } })
      if (url.endsWith('/auth/login')) return jsonResponse(200, { user: { name: 'admin', role: 'admin' }, csrf_token: 'csrf-token-123' })
      return jsonResponse(404, { error: { code: 'not_found', message: 'not found' } })
    })
    vi.stubGlobal('fetch', fetchMock)

    renderLogin()
    const user = userEvent.setup()
    const input = await screen.findByLabelText('Admin password')
    await user.type(input, 'correct-password-0000')
    await user.click(screen.getByRole('button', { name: /sign in/i }))

    await waitFor(() => expect(screen.getByText('dashboard-home')).toBeInTheDocument())
  })
})
