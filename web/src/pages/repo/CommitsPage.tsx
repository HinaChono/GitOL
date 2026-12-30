import * as React from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useInfiniteQuery } from '@tanstack/react-query'
import { AlertCircle, FileClock, GitCommitHorizontal, History, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import { getCommits } from '@/api/repos'
import { RefSelect } from '@/components/repo/RefSelect'
import { useRepoContext } from './RepoLayout'
import { useI18n, useErrorMessage } from '@/i18n'
import { formatDate } from '@/lib/utils'

function authorInitials(name: string): string {
  const parts = name.trim().split(/\s+/).filter(Boolean)
  if (parts.length === 0) return '?'
  if (parts.length === 1) return parts[0].slice(0, 2).toUpperCase()
  return (parts[0][0] + parts[parts.length - 1][0]).toUpperCase()
}

export function CommitsPage() {
  const { t, lang } = useI18n()
  const errorMessage = useErrorMessage()
  const { repo, k } = useRepoContext()
  const [params, setParams] = useSearchParams()
  const refName = params.get('ref') || repo.default_branch
  const pathFilter = params.get('path') || ''
  const storageKey = `${k.owner}/${k.repo}`
  const empty = repo.empty

  const commitsQuery = useInfiniteQuery({
    queryKey: ['commits', storageKey, k.owner, k.repo, refName, pathFilter],
    queryFn: ({ pageParam, signal }) => getCommits(k, { ref: refName, path: pathFilter, limit: 30, cursor: pageParam }, signal),
    initialPageParam: null as string | null,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    enabled: !empty,
  })

  const commits = commitsQuery.data?.pages.flatMap((p) => p.items) ?? []

  const setRef = (nextRef: string) => {
    const q = new URLSearchParams()
    if (nextRef && nextRef !== repo.default_branch) q.set('ref', nextRef)
    if (pathFilter) q.set('path', pathFilter)
    setParams(q, { replace: false })
  }
  const clearPath = () => {
    const q = new URLSearchParams()
    if (refName && refName !== repo.default_branch) q.set('ref', refName)
    setParams(q, { replace: false })
  }

  return (
    <div className="min-w-0">
      <div className="mb-5 flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <div>
          <h2 className="font-display text-xl font-semibold tracking-tight">{t('commits.title')}</h2>
          <p className="mt-1 text-sm text-muted-foreground">{t('commits.subtitle', { ref: refName })}</p>
        </div>
        {!empty && <RefSelect repoKey={k} value={refName} onChange={setRef} className="h-9 w-[190px] max-w-full" />}
      </div>

      {pathFilter && (
        <div className="mb-4 flex flex-wrap items-center gap-2">
          <Badge variant="outline" className="max-w-full gap-1.5 py-1">
            <History className="size-3" />
            <span className="break-all font-mono text-[11px]">{t('commits.filteredBy', { path: pathFilter })}</span>
            <button type="button" onClick={clearPath} className="ml-1 rounded-full p-0.5 hover:bg-muted" aria-label={t('commits.clearFilter')}>
              <X className="size-3" />
            </button>
          </Badge>
          <Link to={`/repos/${k.owner}/${k.repo}/commits${refName !== repo.default_branch ? `?ref=${encodeURIComponent(refName)}` : ''}`} className="text-xs text-primary hover:underline">
            {t('commits.clearFilter')}
          </Link>
        </div>
      )}

      {empty ? (
        <div className="rounded-xl border border-dashed border-border bg-card/50 px-6 py-12 text-center text-sm text-muted-foreground">{t('commits.noCommits')}</div>
      ) : commitsQuery.isLoading ? (
        <div className="overflow-hidden rounded-xl border border-border bg-card">
          {[0, 1, 2, 3].map((i) => (
            <div key={i} className="flex items-center gap-3 border-b border-border px-4 py-4 last:border-0">
              <Skeleton className="size-8 rounded-full" />
              <div className="flex-1 space-y-1.5">
                <Skeleton className="h-4 w-2/3" />
                <Skeleton className="h-3 w-1/3" />
              </div>
            </div>
          ))}
        </div>
      ) : commitsQuery.isError ? (
        <Alert variant="destructive">
          <AlertCircle />
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
            <span>{t('commits.loadFailed')}: {errorMessage(commitsQuery.error)}</span>
            <Button size="sm" variant="outline" onClick={() => void commitsQuery.refetch()}>{t('common.retry')}</Button>
          </AlertDescription>
        </Alert>
      ) : commits.length === 0 ? (
        <div className="flex flex-col items-center gap-3 rounded-xl border border-dashed border-border bg-card/50 px-6 py-12 text-center">
          <FileClock className="size-6 text-muted-foreground" />
          <p className="text-sm text-muted-foreground">{t('commits.noCommits')}</p>
        </div>
      ) : (
        <div className="overflow-hidden rounded-xl border border-border bg-card shadow-sm">
          {commits.map((c, idx) => (
            <div key={c.sha} className={`flex min-w-0 items-start gap-3 px-4 py-4 sm:items-center ${idx !== commits.length - 1 ? 'border-b border-border' : ''}`}>
              <span className="mt-0.5 grid size-8 shrink-0 place-items-center rounded-full border border-primary/20 bg-primary/10 font-display text-[11px] font-bold text-primary sm:mt-0">{authorInitials(c.author_name)}</span>
              <div className="min-w-0 flex-1">
                <Link to={`/repos/${k.owner}/${k.repo}/commits/${c.sha}?ref=${encodeURIComponent(refName)}${pathFilter ? `&path=${encodeURIComponent(pathFilter)}` : ''}`} className="line-clamp-2 break-words font-medium leading-snug hover:text-primary sm:line-clamp-1">
                  {c.subject}
                </Link>
                <p className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs text-muted-foreground">
                  <span className="font-medium text-foreground/75">{c.author_name}</span>
                  <span>{formatDate(c.author_date, lang)}</span>
                </p>
              </div>
              <Link
                to={`/repos/${k.owner}/${k.repo}/commits/${c.sha}?ref=${encodeURIComponent(refName)}`}
                className="hidden shrink-0 items-center gap-1 rounded-md border border-border bg-muted/40 px-2.5 py-1 font-mono text-[11px] text-muted-foreground transition-colors hover:border-primary/40 hover:text-primary sm:inline-flex"
                title={t('commits.viewCommit')}
              >
                <GitCommitHorizontal className="size-3.5" />
                {c.short_sha}
              </Link>
            </div>
          ))}
          {commitsQuery.hasNextPage && (
            <div className="flex justify-center border-t border-border p-4">
              <Button variant="outline" size="sm" onClick={() => void commitsQuery.fetchNextPage()} disabled={commitsQuery.isFetchingNextPage}>
                {commitsQuery.isFetchingNextPage ? t('common.loading') : t('commits.loadMore')}
              </Button>
            </div>
          )}
        </div>
      )}
    </div>
  )
}
