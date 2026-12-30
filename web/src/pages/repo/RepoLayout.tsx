import * as React from 'react'
import { Link, NavLink, Outlet, useOutletContext, useParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { AlertCircle, BookMarked, ChevronLeft, Cloud, Code2, GitBranch, GitFork, History, LockKeyhole, Settings, Tag } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import { CloneDialog } from '@/components/repo/CloneDialog'
import { getRepo, type RepoKey } from '@/api/repos'
import type { RepoDetail } from '@/api/types'
import { useI18n, useErrorMessage } from '@/i18n'
import { cn, shortDate } from '@/lib/utils'

export interface RepoOutletContext {
  repo: RepoDetail
  k: RepoKey
}

export function useRepoContext() {
  return useOutletContext<RepoOutletContext>()
}

const tabs = [
  { segment: '', key: 'repo.tabCode', icon: Code2, end: true },
  { segment: '/commits', key: 'repo.tabCommits', icon: History, end: false },
  { segment: '/branches', key: 'repo.tabBranches', icon: GitBranch, end: false },
  { segment: '/tags', key: 'repo.tabTags', icon: Tag, end: false },
  { segment: '/settings', key: 'repo.tabSettings', icon: Settings, end: false },
] as const

export function syncTone(status: string): 'success' | 'signal' | 'destructive' | 'outline' {
  if (status === 'synced' || status === 'idle') return 'success'
  if (status === 'error') return 'destructive'
  if (status === 'pending' || status === 'queued' || status === 'uploading' || status === 'unknown') return 'signal'
  return 'outline'
}

export function RepoLayout() {
  const { t, lang } = useI18n()
  const errorMessage = useErrorMessage()
  const params = useParams()
  const k: RepoKey = { owner: params.owner ?? '', repo: params.repo ?? '' }
  const base = `/repos/${encodeURIComponent(k.owner)}/${encodeURIComponent(k.repo)}`
  const [cloneOpen, setCloneOpen] = React.useState(false)
  const repoQuery = useQuery({
    queryKey: ['repo', k.owner, k.repo],
    queryFn: () => getRepo(k),
    enabled: !!k.owner && !!k.repo,
    refetchInterval: (query) => (query.state.data && query.state.data.sync_status !== 'synced' ? 2000 : false),
  })

  if (repoQuery.isLoading) {
    return (
      <div className="space-y-4">
        <Skeleton className="h-8 w-56 rounded-full" />
        <Skeleton className="h-32 w-full rounded-2xl" />
        <Skeleton className="h-64 w-full rounded-2xl" />
      </div>
    )
  }
  if (repoQuery.isError || !repoQuery.data) {
    return (
      <div className="mx-auto max-w-xl py-12">
        <Alert variant="destructive">
          <AlertCircle />
          <AlertDescription className="space-y-3">
            <p>{errorMessage(repoQuery.error)}</p>
            <div className="flex gap-2">
              <Button size="sm" variant="outline" asChild><Link to="/">{t('common.backToRepos')}</Link></Button>
              <Button size="sm" variant="outline" onClick={() => void repoQuery.refetch()}>{t('common.retry')}</Button>
            </div>
          </AlertDescription>
        </Alert>
      </div>
    )
  }
  const repo = repoQuery.data
  const context: RepoOutletContext = { repo, k }
  const pendingFiles = repo.connections.reduce((n, c) => n + c.pending_files, 0)

  return (
    <div className="min-w-0">
      <Link to="/" className="mb-4 inline-flex items-center gap-1.5 text-xs font-medium text-muted-foreground transition-colors hover:text-foreground">
        <ChevronLeft className="size-3.5" />
        {t('common.backToRepos')}
      </Link>

      <div className="border-b border-border pb-1">
        <div className="flex flex-col gap-5 pb-5 lg:flex-row lg:items-start lg:justify-between">
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2.5">
              <span className="grid size-10 shrink-0 place-items-center rounded-2xl border border-border bg-muted/50 text-foreground">
                <BookMarked className="size-[19px]" />
              </span>
              <h1 className="min-w-0 break-all font-display text-[1.65rem] font-bold leading-tight tracking-[-0.03em] sm:text-[2rem]">
                <span className="font-normal text-muted-foreground">{repo.owner} / </span>
                {repo.name}
              </h1>
              <Badge variant="outline" className="gap-1 rounded-full font-normal"><LockKeyhole className="size-3" />{t('common.private')}</Badge>
            </div>
            {repo.description ? (
              <p className="mt-3 max-w-2xl text-sm leading-relaxed text-muted-foreground">{repo.description}</p>
            ) : (
              <p className="mt-3 text-sm italic text-muted-foreground/60">—</p>
            )}
            <div className="mt-4 flex flex-wrap items-center gap-x-4 gap-y-2 text-xs text-muted-foreground">
              <span className="inline-flex items-center gap-1.5">
                <GitFork className="size-3.5" />
                <span className="font-mono">{repo.default_branch}</span>
              </span>
              <span className="font-mono uppercase">{repo.object_format}</span>
              <span>{shortDate(repo.updated_at, lang)}</span>
              <Badge variant={syncTone(repo.sync_status)} className="rounded-full">
                <Cloud className="mr-1 size-3" />
                {repo.sync_status === 'synced' ? t('repo.syncSynced') : repo.sync_status === 'error' ? t('repo.syncError') : t('repo.syncPending')}
                {pendingFiles > 0 ? ` · ${t('repo.pendingFiles', { count: pendingFiles })}` : ''}
              </Badge>
              {repo.connections.map((c) => (
                <Link key={c.storage} to={`${base}/settings`} className="inline-flex items-center gap-1.5 rounded-full border border-border bg-muted/40 px-2.5 py-1 font-mono text-[11px] text-foreground/80 hover:bg-muted">
                  <span className={cn('size-1.5 rounded-full', c.status === 'idle' ? 'bg-foreground' : c.status === 'error' ? 'bg-destructive' : 'bg-muted-foreground animate-pulse-dot')} />
                  {c.storage}
                </Link>
              ))}
            </div>
          </div>
          <div className="flex shrink-0 flex-wrap gap-2">
            <Button variant="outline" asChild>
              <Link to={`${base}/settings`}>
                <Settings className="size-4" />
                {t('repo.manageConnections')}
              </Link>
            </Button>
            <Button onClick={() => setCloneOpen(true)}>
              <GitFork className="size-4 rotate-180" />
              {t('repo.clone')}
            </Button>
          </div>
        </div>

        <div className="scrollbar-thin -mx-1 overflow-x-auto">
          <nav className="flex min-w-max items-center gap-1 px-1" aria-label={t('repo.tabCode')}>
            {tabs.map((tab) => (
              <NavLink
                key={tab.segment}
                to={base + tab.segment}
                end={tab.end}
                className={({ isActive }) =>
                  cn(
                    'relative inline-flex h-10 items-center gap-2 whitespace-nowrap rounded-t-lg px-3.5 text-sm font-medium transition-colors',
                    isActive ? 'text-foreground' : 'text-muted-foreground hover:bg-muted/50 hover:text-foreground',
                  )
                }
              >
                {({ isActive }) => (
                  <>
                    <tab.icon className="size-4" />
                    {t(tab.key)}
                    {isActive && <span className="absolute inset-x-2 bottom-0 h-0.5 rounded-full bg-foreground" />}
                  </>
                )}
              </NavLink>
            ))}
          </nav>
        </div>
      </div>

      <div className="mt-6 min-w-0">
        <Outlet context={context} />
      </div>
      <CloneDialog open={cloneOpen} onOpenChange={setCloneOpen} url={repo.clone_url} />
    </div>
  )
}
