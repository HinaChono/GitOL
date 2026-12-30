import * as React from 'react'
import { BrowserRouter, Navigate, Outlet, Route, Routes, useLocation } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { AuthProvider, useAuth } from '@/auth/AuthProvider'
import { EventBridge } from '@/app/EventBridge'
import { AppShell } from '@/components/layout/AppShell'
import { BrandMark } from '@/components/layout/Brand'
import { Toaster } from '@/components/ui/sonner'
import { ApiError } from '@/api/client'
import { LoginPage } from '@/pages/LoginPage'
import { DashboardPage } from '@/pages/DashboardPage'
import { NewRepoPage } from '@/pages/NewRepoPage'
import { StoragesPage } from '@/pages/StoragesPage'
import { TokensPage } from '@/pages/TokensPage'
import { SystemPage } from '@/pages/SystemPage'
import { NotFoundPage } from '@/pages/NotFoundPage'
import { RepoLayout } from '@/pages/repo/RepoLayout'
import { CodePage } from '@/pages/repo/CodePage'
import { CommitsPage } from '@/pages/repo/CommitsPage'
import { CommitDetailPage } from '@/pages/repo/CommitDetailPage'
import { BranchesPage } from '@/pages/repo/BranchesPage'
import { TagsPage } from '@/pages/repo/TagsPage'
import { SettingsPage } from '@/pages/repo/SettingsPage'

export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 15_000,
        refetchOnWindowFocus: false,
        retry: (failureCount, error) => {
          if (error instanceof ApiError && error.status >= 400 && error.status < 500) return false
          return failureCount < 2
        },
      },
    },
  })
}

function Splash() {
  return (
    <div className="grid min-h-dvh place-items-center bg-background">
      <div className="flex flex-col items-center gap-4">
        <BrandMark className="size-12 animate-rise" />
        <span className="relative flex size-1.5">
          <span className="absolute inline-flex size-full animate-pulse-dot rounded-full bg-primary" />
        </span>
      </div>
    </div>
  )
}

function RequireAuth() {
  const { status } = useAuth()
  const location = useLocation()
  if (status === 'loading') return <Splash />
  if (status === 'guest') return <Navigate to="/login" replace state={{ from: location }} />
  return <Outlet />
}

export function AppRoutes() {
  return (
    <Routes>
      <Route path="/login" element={<LoginPage />} />
      <Route element={<RequireAuth />}>
        <Route element={<AppShell />}>
          <Route index element={<DashboardPage />} />
          <Route path="repos/new" element={<NewRepoPage />} />
          <Route path="repos/:owner/:repo" element={<RepoLayout />}>
            <Route index element={<CodePage />} />
            <Route path="commits" element={<CommitsPage />} />
            <Route path="commits/:sha" element={<CommitDetailPage />} />
            <Route path="branches" element={<BranchesPage />} />
            <Route path="tags" element={<TagsPage />} />
            <Route path="settings" element={<SettingsPage />} />
          </Route>
          <Route path="storages" element={<StoragesPage />} />
          <Route path="tokens" element={<TokensPage />} />
          <Route path="system" element={<SystemPage />} />
          <Route path="*" element={<NotFoundPage />} />
        </Route>
      </Route>
    </Routes>
  )
}

export function AppProviders({ children, queryClient }: { children: React.ReactNode; queryClient: QueryClient }) {
  return (
    <QueryClientProvider client={queryClient}>
      <AuthProvider>{children}</AuthProvider>
    </QueryClientProvider>
  )
}

export function App({ queryClient }: { queryClient?: QueryClient }) {
  const client = React.useMemo(() => queryClient ?? createQueryClient(), [queryClient])
  return (
    <AppProviders queryClient={client}>
      <BrowserRouter basename="/ui">
        <EventBridge />
        <AppRoutes />
      </BrowserRouter>
      <Toaster />
    </AppProviders>
  )
}

export default App
