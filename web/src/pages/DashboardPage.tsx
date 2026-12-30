import * as React from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { ChevronRight, Cloud, Database, GitBranch, HardDrive, Plus, RefreshCw, Search, Server } from 'lucide-react'
import { PageHeader } from '@/components/layout/PageHeader'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Badge } from '@/components/ui/badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { listRepos } from '@/api/repos'
import { listStorages } from '@/api/storages'
import type { RepoListItem, StorageView } from '@/api/types'
import { useI18n, useErrorMessage } from '@/i18n'
import { syncTone } from './repo/RepoLayout'
import { shortDate } from '@/lib/utils'

function probeBadgeVariant(s: StorageView): 'success' | 'signal' | 'destructive' | 'outline' {
  if (s.probe.state === 'verified' && s.probe.tier === 'full') return 'success'
  if (s.probe.state === 'verified') return 'signal'
  if (s.probe.state === 'unreachable') return 'destructive'
  return 'outline'
}

function StorageStrip({ storages }: { storages: StorageView[] }) {
  const { t } = useI18n()
  return (
    <section className="mb-10">
      <div className="mb-3 flex items-center justify-between">
        <h2 className="font-display text-sm font-semibold tracking-tight text-foreground">{t('dashboard.storageTitle')}</h2>
        <Button variant="ghost" size="sm" asChild>
          <Link to="/storages">{t('nav.storages')} <ChevronRight className="size-3.5" /></Link>
        </Button>
      </div>
      {storages.length === 0 ? (
        <div className="flex flex-col items-start justify-between gap-3 rounded-2xl border border-dashed border-border bg-card px-5 py-5 sm:flex-row sm:items-center">
          <p className="text-sm text-muted-foreground">{t('dashboard.noStorages')}</p>
          <Button size="sm" variant="outline" asChild>
            <Link to="/storages"><Plus className="size-4" />{t('dashboard.addStorage')}</Link>
          </Button>
        </div>
      ) : (
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          {storages.map((s) => {
            const Icon = s.type === 'webdav' ? Cloud : HardDrive
            return (
              <Link key={s.id} to="/storages" className="group flex min-w-0 items-center gap-3.5 rounded-2xl border border-border bg-card px-4 py-4 shadow-sm transition-all hover:-translate-y-0.5 hover:shadow-card">
                <span className="grid size-10 shrink-0 place-items-center rounded-xl border border-border bg-muted/50 text-foreground">
                  <Icon className="size-[18px]" />
                </span>
                <div className="min-w-0 flex-1">
                  <p className="truncate font-display text-sm font-semibold">{s.description || s.id}</p>
                  <div className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1">
                    <Badge variant={probeBadgeVariant(s)} className="shrink-0 rounded-full">
                      {s.probe.state === 'verified' ? (s.probe.mode === 'cas' ? t('storages.modeCas') : s.probe.mode === 'server-lock' ? t('storages.modeServerLock') : t('storages.modeSingleWriter')) : s.probe.state === 'unreachable' ? t('storages.probeUnreachable') : t('storages.probeUnverified')}
                    </Badge>
                    <p className="min-w-0 truncate text-xs text-muted-foreground">
                      <span className="font-mono">{s.id}</span> · {s.type} · {t('storages.repoCount', { count: s.repo_count ?? 0 })}
                    </p>
                  </div>
                </div>
                <ChevronRight className="size-4 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5" />
              </Link>
            )
          })}
        </div>
      )}
    </section>
  )
}

function SyncBadge({ repo }: { repo: RepoListItem }) {
  const { t } = useI18n()
  const pending = repo.connections.reduce((n, c) => n + c.pending_files, 0)
  const label = repo.sync_status === 'synced' ? t('repo.syncSynced') : repo.sync_status === 'error' ? t('repo.syncError') : t('repo.syncPending')
  return (
    <Badge variant={syncTone(repo.sync_status)} className="rounded-full">
      <Cloud className="mr-1 size-3" />
      {label}
      {pending > 0 ? ` · ${pending}` : ''}
    </Badge>
  )
}

export function DashboardPage() {
  const { t, lang } = useI18n()
  const errorMessage = useErrorMessage()
  const navigate = useNavigate()
  const [query, setQuery] = React.useState('')

  const reposQuery = useQuery({ queryKey: ['repos'], queryFn: () => listRepos({}) })
  const storagesQuery = useQuery({ queryKey: ['storages'], queryFn: listStorages })

  const allRepos = React.useMemo(() => reposQuery.data?.items ?? [], [reposQuery.data?.items])
  const filtered = React.useMemo(() => {
    const q = query.trim().toLowerCase()
    if (!q) return allRepos
    return allRepos.filter((r) => r.name.toLowerCase().includes(q) || r.description.toLowerCase().includes(q) || r.owner.toLowerCase().includes(q))
  }, [allRepos, query])

  return (
    <div>
      <PageHeader
        title={t('dashboard.title')}
        subtitle={t('dashboard.subtitle')}
        actions={
          <>
            <Button variant="outline" size="icon" onClick={() => { void reposQuery.refetch(); void storagesQuery.refetch() }} aria-label={t('common.refresh')} title={t('common.refresh')}>
              <RefreshCw className={reposQuery.isFetching || storagesQuery.isFetching ? 'size-4 animate-spin' : 'size-4'} />
            </Button>
            <Button asChild>
              <Link to="/repos/new"><Plus className="size-4" />{t('dashboard.newRepo')}</Link>
            </Button>
          </>
        }
      />

      {storagesQuery.isLoading ? (
        <div className="mb-10 grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          {[0, 1].map((i) => <Skeleton key={i} className="h-[76px] rounded-2xl" />)}
        </div>
      ) : storagesQuery.isError ? (
        <Alert variant="destructive" className="mb-10">
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
            <span>{errorMessage(storagesQuery.error)}</span>
            <Button size="sm" variant="outline" onClick={() => void storagesQuery.refetch()}>{t('common.retry')}</Button>
          </AlertDescription>
        </Alert>
      ) : (
        <StorageStrip storages={storagesQuery.data?.items ?? []} />
      )}

      <section>
        <div className="mb-3 flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
          <div className="flex items-baseline gap-2">
            <h2 className="font-display text-lg font-semibold tracking-tight">{t('nav.repositories')}</h2>
            <span className="text-xs text-muted-foreground">{t('dashboard.repoCount', { count: allRepos.length })}</span>
          </div>
          <div className="relative w-full sm:w-72">
            <Search className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input value={query} onChange={(e) => setQuery(e.target.value)} placeholder={t('dashboard.searchPlaceholder')} className="h-9 rounded-full pl-9" aria-label={t('common.search')} />
          </div>
        </div>

        {reposQuery.isLoading ? (
          <div className="space-y-2">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-[72px] rounded-2xl" />)}</div>
        ) : reposQuery.isError ? (
          <Alert variant="destructive">
            <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
              <span>{t('dashboard.loadFailed')}: {errorMessage(reposQuery.error)}</span>
              <Button size="sm" variant="outline" onClick={() => void reposQuery.refetch()}>{t('common.retry')}</Button>
            </AlertDescription>
          </Alert>
        ) : allRepos.length === 0 ? (
          <div className="rounded-[1.75rem] border border-dashed border-border bg-card px-6 py-14 text-center sm:py-20">
            <span className="mx-auto mb-4 grid size-12 place-items-center rounded-2xl border border-border bg-muted/50 text-foreground">
              {storagesQuery.data?.items.length ? <GitBranch className="size-5" /> : <Server className="size-5" />}
            </span>
            <h3 className="font-display text-xl font-semibold">{storagesQuery.data?.items.length ? t('dashboard.emptyTitle') : t('newRepo.noStorageTitle')}</h3>
            <p className="mx-auto mt-2 max-w-md text-sm leading-relaxed text-muted-foreground">{storagesQuery.data?.items.length ? t('dashboard.emptyBody') : t('newRepo.noStorageBody')}</p>
            <div className="mt-6 flex flex-wrap justify-center gap-2">
              {storagesQuery.data?.items.length === 0 && (
                <Button variant="outline" asChild><Link to="/storages"><Database className="size-4" />{t('dashboard.addStorage')}</Link></Button>
              )}
              <Button asChild><Link to="/repos/new"><Plus className="size-4" />{t('dashboard.newRepo')}</Link></Button>
            </div>
          </div>
        ) : filtered.length === 0 ? (
          <div className="rounded-2xl border border-dashed border-border bg-card px-6 py-10 text-center text-sm text-muted-foreground">{t('dashboard.noMatches')}</div>
        ) : (
          <>
            <div className="hidden overflow-hidden rounded-2xl border border-border bg-card shadow-card md:block">
              <Table>
                <TableHeader>
                  <TableRow className="bg-muted/30 hover:bg-muted/30">
                    <TableHead>{t('dashboard.columns.repository')}</TableHead>
                    <TableHead className="w-[210px]">{t('dashboard.columns.storage')}</TableHead>
                    <TableHead className="w-[140px]">{t('dashboard.columns.branch')}</TableHead>
                    <TableHead className="w-[150px]">{t('dashboard.columns.updated')}</TableHead>
                    <TableHead className="w-8" />
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {filtered.map((r) => (
                    <TableRow key={r.repo_id} className="group">
                      <TableCell className="min-w-0 py-3.5">
                        <div className="flex items-center gap-3">
                          <span className="grid size-9 shrink-0 place-items-center rounded-xl border border-border bg-muted/40 font-display text-xs font-bold uppercase">{r.name.slice(0, 1)}</span>
                          <div className="min-w-0">
                            <Link to={`/repos/${r.owner}/${r.name}`} className="block truncate font-display text-[15px] font-semibold group-hover:underline">
                              <span className="text-muted-foreground">{r.owner}/</span>{r.name}
                            </Link>
                            <p className="mt-0.5 line-clamp-1 text-xs text-muted-foreground">{r.description || '—'}</p>
                          </div>
                        </div>
                      </TableCell>
                      <TableCell>
                        <div className="flex flex-wrap items-center gap-1.5">
                          {r.connections.map((c) => (
                            <Badge key={c.storage} variant="outline" className="rounded-full font-mono text-[10.5px]">{c.storage}</Badge>
                          ))}
                          <SyncBadge repo={r} />
                        </div>
                      </TableCell>
                      <TableCell>
                        <span className="inline-flex items-center gap-1.5 font-mono text-xs text-muted-foreground"><GitBranch className="size-3.5" />{r.default_branch || '—'}</span>
                      </TableCell>
                      <TableCell className="whitespace-nowrap text-xs text-muted-foreground">{r.updated_at ? shortDate(r.updated_at, lang) : '—'}</TableCell>
                      <TableCell>
                        <Button variant="ghost" size="icon-sm" asChild>
                          <Link to={`/repos/${r.owner}/${r.name}`} aria-label={r.name}><ChevronRight className="size-4" /></Link>
                        </Button>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
            <div className="space-y-2.5 md:hidden">
              {filtered.map((r) => (
                <button key={r.repo_id} type="button" onClick={() => navigate(`/repos/${r.owner}/${r.name}`)} className="flex w-full min-w-0 items-start gap-3 rounded-2xl border border-border bg-card p-4 text-left shadow-sm active:bg-muted/40">
                  <span className="mt-0.5 grid size-9 shrink-0 place-items-center rounded-xl border border-border bg-muted/40 font-display text-xs font-bold uppercase">{r.name.slice(0, 1)}</span>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate font-display text-[15px] font-semibold"><span className="text-muted-foreground">{r.owner}/</span>{r.name}</span>
                    {r.description && <span className="mt-0.5 line-clamp-2 block text-xs leading-relaxed text-muted-foreground">{r.description}</span>}
                    <span className="mt-2 flex flex-wrap items-center gap-1.5 text-[11px] text-muted-foreground">
                      {r.connections.map((c) => <Badge key={c.storage} variant="outline" className="rounded-full font-mono text-[10.5px]">{c.storage}</Badge>)}
                      <SyncBadge repo={r} />
                      {r.updated_at && <span>{shortDate(r.updated_at, lang)}</span>}
                    </span>
                  </span>
                  <ChevronRight className="mt-1 size-4 shrink-0 text-muted-foreground" />
                </button>
              ))}
            </div>
          </>
        )}
      </section>
    </div>
  )
}
