import * as React from 'react'
import { Link, useParams, useSearchParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { AlertCircle, ChevronLeft, GitCommitHorizontal, UserRound } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import { CopyButton } from '@/components/common/CopyButton'
import { DiffView } from '@/components/repo/DiffView'
import { getCommit, getDiff } from '@/api/repos'
import { useRepoContext } from './RepoLayout'
import { useI18n, useErrorMessage } from '@/i18n'
import { formatDate } from '@/lib/utils'

export function CommitDetailPage() {
  const { t, lang } = useI18n()
  const errorMessage = useErrorMessage()
  const { k } = useRepoContext()
  const { sha = '' } = useParams()
  const [params] = useSearchParams()
  const refName = params.get('ref') || ''
  const backLink = `/repos/${k.owner}/${k.repo}/commits${refName ? `?ref=${encodeURIComponent(refName)}` : ''}`

  const commitQuery = useQuery({ queryKey: ['commit', k.owner, k.repo, sha], queryFn: () => getCommit(k, sha), enabled: !!sha })
  const diffQuery = useQuery({ queryKey: ['diff', k.owner, k.repo, sha], queryFn: () => getDiff(k, sha), enabled: !!sha })

  return (
    <div className="min-w-0">
      <Link to={backLink} className="mb-4 inline-flex items-center gap-1.5 text-sm font-medium text-muted-foreground hover:text-foreground">
        <ChevronLeft className="size-4" />
        {t('commits.backToCommits')}
      </Link>

      {commitQuery.isLoading ? (
        <div className="space-y-3">
          <Skeleton className="h-28 rounded-xl" />
          <Skeleton className="h-64 rounded-xl" />
        </div>
      ) : commitQuery.isError || !commitQuery.data ? (
        <Alert variant="destructive">
          <AlertCircle />
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
            <span>{t('commits.commitNotFound')}: {errorMessage(commitQuery.error)}</span>
            <Button size="sm" variant="outline" asChild><Link to={backLink}>{t('commits.backToCommits')}</Link></Button>
          </AlertDescription>
        </Alert>
      ) : (
        <div className="space-y-5">
          <div className="overflow-hidden rounded-xl border border-border bg-card shadow-card">
            <div className="border-b border-border px-5 py-4 sm:px-6">
              <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="min-w-0">
                  <h2 className="break-words font-display text-xl font-semibold leading-snug tracking-tight">{commitQuery.data.subject}</h2>
                  {commitQuery.data.body && <pre className="mt-3 whitespace-pre-wrap break-words font-sans text-sm leading-relaxed text-muted-foreground">{commitQuery.data.body}</pre>}
                </div>
                <div className="flex shrink-0 items-center gap-1.5">
                  <span className="inline-flex items-center gap-1.5 rounded-md border border-border bg-muted/50 px-2.5 py-1 font-mono text-[11px] text-muted-foreground">
                    <GitCommitHorizontal className="size-3.5" />
                    {commitQuery.data.short_sha}
                  </span>
                  <CopyButton text={commitQuery.data.sha} iconOnly variant="ghost" />
                </div>
              </div>
            </div>
            <div className="grid gap-3 px-5 py-4 text-sm sm:grid-cols-2 sm:px-6">
              <div className="flex items-start gap-2.5">
                <span className="mt-0.5 grid size-7 shrink-0 place-items-center rounded-full border border-primary/20 bg-primary/10 text-primary"><UserRound className="size-3.5" /></span>
                <div className="min-w-0">
                  <p className="text-xs text-muted-foreground">{t('commits.authored', { date: formatDate(commitQuery.data.author_date, lang), name: commitQuery.data.author_name })}</p>
                  <p className="break-all font-mono text-[11px] text-muted-foreground/80">{commitQuery.data.author_email}</p>
                </div>
              </div>
              <div className="flex items-start gap-2.5">
                <span className="mt-0.5 grid size-7 shrink-0 place-items-center rounded-full border border-signal/30 bg-signal/15 text-[hsl(var(--signal))]"><GitCommitHorizontal className="size-3.5" /></span>
                <div className="min-w-0">
                  <p className="text-xs text-muted-foreground">{t('commits.committed', { date: formatDate(commitQuery.data.committer_date, lang), name: commitQuery.data.committer_name })}</p>
                  <p className="break-all font-mono text-[11px] text-muted-foreground/80">{commitQuery.data.committer_email}</p>
                </div>
              </div>
              {commitQuery.data.parents.length > 0 && (
                <div className="flex flex-wrap items-center gap-2 sm:col-span-2">
                  <span className="text-xs font-semibold text-muted-foreground">{t('commits.parents')}:</span>
                  {commitQuery.data.parents.map((p) => (
                    <Link key={p} to={`/repos/${k.owner}/${k.repo}/commits/${p}${refName ? `?ref=${encodeURIComponent(refName)}` : ''}`} className="rounded-md border border-border bg-muted/45 px-2 py-0.5 font-mono text-[11px] text-primary hover:border-primary/45">
                      {p.slice(0, 10)}
                    </Link>
                  ))}
                </div>
              )}
            </div>
          </div>

          <div>
            <h3 className="mb-3 flex items-center gap-2 font-display text-sm font-semibold">
              {diffQuery.data ? t('commits.filesChanged', { count: diffQuery.data.files.length }) : t('commits.title')}
            </h3>
            {diffQuery.isLoading ? (
              <Skeleton className="h-56 rounded-xl" />
            ) : diffQuery.isError ? (
              <Alert variant="destructive">
                <AlertCircle />
                <AlertDescription>{errorMessage(diffQuery.error)}</AlertDescription>
              </Alert>
            ) : diffQuery.data ? (
              <DiffView patch={diffQuery.data.patch} truncated={diffQuery.data.truncated} />
            ) : null}
          </div>
        </div>
      )}
    </div>
  )
}
