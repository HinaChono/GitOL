import * as React from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  Clock,
  Cpu,
  Database,
  HardDrive,
  ListChecks,
  RefreshCw,
  ShieldCheck,
  Terminal,
  Timer,
  XCircle,
} from 'lucide-react'
import { toast } from 'sonner'
import { PageHeader } from '@/components/layout/PageHeader'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { getSystemStatus, rebuildCache } from '@/api/system'
import type { Job, StorageView } from '@/api/types'
import { useI18n, useErrorMessage } from '@/i18n'
import { waitForJob } from '@/lib/jobs'
import { cn, formatBytes, formatDate } from '@/lib/utils'

function jobTypeLabel(t: (key: string) => string, type: string): string {
  const key = `system.jobType.${type}`
  const label = t(key)
  return label === key ? type : label
}

function jobStatusBadge(status: string): 'success' | 'signal' | 'destructive' | 'secondary' {
  if (status === 'succeeded') return 'success'
  if (status === 'failed') return 'destructive'
  if (status === 'running') return 'signal'
  return 'secondary'
}

function jobResultSummary(t: (key: string, vars?: Record<string, string | number>) => string, result: unknown): string {
  if (!result || typeof result !== 'object') return ''
  const r = result as Record<string, unknown>
  if ('removed_chain_snapshots' in r || 'removed_objects' in r) {
    return t('system.gcSummary', {
      retained: Number(r.retained_snapshots ?? 0),
      snapshots: Number(r.removed_chain_snapshots ?? 0),
      orphans: Number(r.removed_orphan_snapshots ?? 0),
      objects: Number(r.removed_objects ?? 0) + Number(r.removed_blobs ?? 0) + Number(r.removed_trees ?? 0),
    })
  }
  if ('rebuilt' in r) return t('system.cacheRebuildDone')
  try {
    return JSON.stringify(result)
  } catch {
    return ''
  }
}

function InfoRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5 py-2.5 sm:flex-row sm:items-baseline sm:justify-between sm:gap-4">
      <dt className="shrink-0 text-xs text-muted-foreground">{label}</dt>
      <dd className="min-w-0 break-words text-sm font-medium sm:text-right">{children}</dd>
    </div>
  )
}

function Panel({
  icon: Icon,
  title,
  accent,
  children,
  action,
}: {
  icon: React.ComponentType<{ className?: string }>
  title: string
  accent?: boolean
  children: React.ReactNode
  action?: React.ReactNode
}) {
  return (
    <section className="overflow-hidden rounded-xl border border-border bg-card shadow-sm">
      <div className="flex items-center justify-between gap-2 border-b border-border px-4 py-3 sm:px-5">
        <h2 className="flex items-center gap-2.5 font-display text-sm font-semibold">
          <span className={cn('grid size-8 place-items-center rounded-lg border', accent ? 'border-primary/25 bg-primary/10 text-primary' : 'border-border bg-muted text-muted-foreground')}>
            <Icon className="size-4" />
          </span>
          {title}
        </h2>
        {action}
      </div>
      <div className="px-4 py-3 sm:px-5 sm:py-4">{children}</div>
    </section>
  )
}

function StorageHealth({ storages }: { storages: StorageView[] }) {
  const { t } = useI18n()
  if (storages.length === 0) {
    return (
      <div className="flex flex-col items-start justify-between gap-2 rounded-lg border border-dashed border-border px-4 py-4 text-sm text-muted-foreground sm:flex-row sm:items-center">
        {t('dashboard.noStorages')}
        <Button size="sm" variant="outline" asChild>
          <Link to="/storages">{t('storages.add')}</Link>
        </Button>
      </div>
    )
  }
  return (
    <ul className="divide-y divide-border">
      {storages.map((s) => {
        const Icon = s.type === 'webdav' ? Database : HardDrive
        const p = s.probe
        const variant = p.state === 'verified' ? (p.tier === 'full' ? 'success' : 'signal') : p.state === 'unreachable' ? 'destructive' : 'outline'
        const label = p.state === 'verified'
          ? p.mode === 'cas'
            ? t('storages.modeCas')
            : p.mode === 'server-lock'
              ? t('storages.modeServerLock')
              : t('storages.modeSingleWriter')
          : p.state === 'unreachable'
            ? t('storages.probeUnreachable')
            : t('storages.probeUnverified')
        return (
          <li key={s.id} className="flex flex-col gap-2 py-3 first:pt-0 last:pb-0 sm:flex-row sm:items-center sm:justify-between">
            <div className="flex min-w-0 items-start gap-3">
              <span className="grid size-9 shrink-0 place-items-center rounded-lg border border-border bg-muted text-foreground/80">
                <Icon className="size-4" />
              </span>
              <div className="min-w-0">
                <p className="flex flex-wrap items-center gap-2 text-sm font-semibold">
                  <span className="break-all">{s.description || s.id}</span>
                  <Badge variant="outline" className="font-mono">{s.id}</Badge>
                  <Badge variant={variant}>{label}</Badge>
                </p>
                <p className="mt-0.5 text-xs text-muted-foreground">
                  {s.type.toUpperCase()} · {t('storages.repoCount', { count: s.repo_count ?? 0 })}
                  {p.error ? ` · ${p.error}` : ''}
                </p>
                {p.warnings && p.warnings.length > 0 && (
                  <ul className="mt-1 space-y-0.5">
                    {p.warnings.slice(0, 2).map((w, i) => (
                      <li key={i} className="flex items-start gap-1.5 break-words text-[11px] leading-snug text-muted-foreground">
                        <AlertTriangle className="mt-0.5 size-3 shrink-0 text-[hsl(var(--signal))]" />
                        {w}
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            </div>
            <Button variant="ghost" size="sm" asChild className="shrink-0 self-start sm:self-auto">
              <Link to="/storages">{t('storages.title')}</Link>
            </Button>
          </li>
        )
      })}
    </ul>
  )
}

export function SystemPage() {
  const { t, lang } = useI18n()
  const errorMessage = useErrorMessage()
  const qc = useQueryClient()
  const query = useQuery({ queryKey: ['system'], queryFn: getSystemStatus, refetchInterval: 15_000 })

  const rebuildMutation = useMutation({
    mutationFn: async () => {
      toast.info(t('system.cacheRebuildStarted'))
      const job = await rebuildCache()
      return waitForJob(job.id)
    },
    onSuccess: () => {
      toast.success(t('system.cacheRebuildDone'))
      void qc.invalidateQueries({ queryKey: ['system'] })
    },
    onError: (err) => toast.error(errorMessage(err)),
  })

  if (query.isLoading) {
    return (
      <div>
        <PageHeader title={t('system.title')} subtitle={t('system.subtitle')} />
        <div className="grid gap-4 lg:grid-cols-2">
          {[0, 1, 2, 3].map((i) => (
            <Skeleton key={i} className="h-56 rounded-xl" />
          ))}
        </div>
      </div>
    )
  }
  if (query.isError || !query.data) {
    return (
      <div>
        <PageHeader title={t('system.title')} subtitle={t('system.subtitle')} />
        <Alert variant="destructive">
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
            <span>{t('system.loadFailed')}: {errorMessage(query.error)}</span>
            <Button size="sm" variant="outline" onClick={() => void query.refetch()}>{t('common.retry')}</Button>
          </AlertDescription>
        </Alert>
      </div>
    )
  }

  const s = query.data
  const cachePct = s.cache.max_bytes > 0 ? Math.min(100, Math.round((s.cache.used_bytes / s.cache.max_bytes) * 100)) : 0
  let uptime = t('system.seconds', { count: Math.max(0, Math.floor(s.uptime_seconds)) })
  if (s.uptime_seconds >= 3600) {
    uptime = t('system.hours', { count: Math.floor(s.uptime_seconds / 3600), rest: Math.floor((s.uptime_seconds % 3600) / 60) })
  } else if (s.uptime_seconds >= 60) {
    uptime = t('system.minutes', { count: Math.floor(s.uptime_seconds / 60) })
  }

  return (
    <div>
      <PageHeader
        title={t('system.title')}
        subtitle={t('system.subtitle')}
        actions={
          <Button variant="outline" size="icon" onClick={() => void query.refetch()} aria-label={t('common.refresh')} title={t('common.refresh')}>
            <RefreshCw className={cn('size-4', query.isFetching && 'animate-spin')} />
          </Button>
        }
      />

      {s.incomplete.length > 0 && (
        <Alert variant="warning" className="mb-5">
          <AlertTriangle />
          <div className="min-w-0 flex-1">
            <AlertTitle>{t('system.incompleteTitle')}</AlertTitle>
            <AlertDescription>
              <ul className="mt-2 space-y-1">
                {s.incomplete.map((item) => (
                  <li key={item} className="break-all font-mono text-xs">{item}</li>
                ))}
              </ul>
              <Button size="sm" variant="outline" asChild className="mt-3">
                <Link to="/">{t('dashboard.cleanup')}</Link>
              </Button>
            </AlertDescription>
          </div>
        </Alert>
      )}

      <div className="grid gap-4 lg:grid-cols-2">
        <Panel icon={Cpu} title={t('system.runtimeTitle')} accent>
          <dl className="divide-y divide-border/70">
            <InfoRow label={t('system.versionLabel')}>
              <span className="font-mono">{s.version}</span>
              {s.commit && s.commit !== 'dev' && s.commit !== 'unknown' && <span className="ml-1.5 font-mono text-xs text-muted-foreground">({s.commit})</span>}
            </InfoRow>
            <InfoRow label={t('system.goVersion')}><span className="font-mono">{s.go_version}</span></InfoRow>
            <InfoRow label={t('system.gitVersion')}><span className="break-all font-mono text-xs">{s.git_version}</span></InfoRow>
            <InfoRow label={t('system.bindAddress')}><span className="font-mono">{s.bind}</span></InfoRow>
            <InfoRow label={t('system.publicUrl')}><span className="break-all font-mono text-xs">{s.public_url}</span></InfoRow>
            <InfoRow label={t('system.uptime')}>
              <span className="inline-flex items-center gap-1.5">
                <Timer className="size-3.5 text-muted-foreground" />
                {uptime}
              </span>
            </InfoRow>
          </dl>
        </Panel>

        <Panel icon={ShieldCheck} title={t('system.cryptoTitle')} accent>
          <dl className="divide-y divide-border/70">
            <InfoRow label={t('system.cryptoPolicy')}>
              <span className="text-xs font-normal leading-relaxed text-muted-foreground sm:max-w-sm sm:text-right">{s.crypto.policy}</span>
            </InfoRow>
            <InfoRow label={t('system.requirePQ')}>
              {s.crypto.require_pq ? (
                <Badge variant="success" className="gap-1"><CheckCircle2 className="size-3" />{t('system.enabled')}</Badge>
              ) : (
                <Badge variant="signal" className="gap-1"><AlertTriangle className="size-3" />{t('common.none')}</Badge>
              )}
            </InfoRow>
            <InfoRow label={t('system.tlsBuiltIn')}>
              <span className="inline-flex items-center gap-1.5">
                {s.crypto.tls_enabled ? <CheckCircle2 className="size-3.5 text-primary" /> : <XCircle className="size-3.5 text-muted-foreground" />}
                <span className="text-xs">{s.crypto.tls_enabled ? t('system.tlsActive') : t('system.tlsInactive')}</span>
              </span>
            </InfoRow>
            <InfoRow label="TLS">
              <span className="font-mono text-xs">{s.crypto.min_tls_version}</span>
            </InfoRow>
            <InfoRow label={t('system.curves')}>
              <span className="flex flex-wrap justify-start gap-1 sm:justify-end">
                {s.crypto.curves.map((c) => (
                  <Badge key={c} variant="outline" className="font-mono text-[11px]">{c}</Badge>
                ))}
              </span>
            </InfoRow>
            <InfoRow label={t('system.certAlgo')}>
              {s.crypto.cert_key_algorithm ? (
                <span className="inline-flex flex-wrap items-center justify-end gap-1.5">
                  <span className="font-mono text-xs">{s.crypto.cert_key_algorithm}</span>
                  <Badge variant={s.crypto.is_pq_cert ? 'success' : 'outline'}>{s.crypto.is_pq_cert ? 'post-quantum' : 'classical'}</Badge>
                </span>
              ) : (
                <span className="text-xs font-normal text-muted-foreground">{t('system.certMissing')}</span>
              )}
            </InfoRow>
          </dl>
          {s.crypto.warnings && s.crypto.warnings.length > 0 && (
            <ul className="mt-3 space-y-1.5 rounded-lg border border-signal/30 bg-signal/[0.07] px-3 py-2.5">
              {s.crypto.warnings.map((w, i) => (
                <li key={i} className="flex items-start gap-2 break-words text-xs leading-relaxed">
                  <AlertTriangle className="mt-0.5 size-3.5 shrink-0 text-[hsl(var(--signal))]" />
                  {w}
                </li>
              ))}
            </ul>
          )}
        </Panel>

        <Panel
          icon={Activity}
          title={t('system.cacheTitle')}
          action={
            <Button variant="outline" size="sm" onClick={() => rebuildMutation.mutate()} disabled={rebuildMutation.isPending}>
              <RefreshCw className={cn('size-3.5', rebuildMutation.isPending && 'animate-spin')} />
              <span className="hidden sm:inline">{rebuildMutation.isPending ? t('common.loading') : t('system.cacheRebuild')}</span>
              <span className="sm:hidden">{t('system.cacheRebuild')}</span>
            </Button>
          }
        >
          <div className="space-y-2.5">
            <div className="flex items-baseline justify-between gap-2">
              <span className="text-sm font-semibold">{t('system.cacheUsage', { used: formatBytes(s.cache.used_bytes, lang), max: formatBytes(s.cache.max_bytes, lang) })}</span>
              <span className="font-mono text-xs text-muted-foreground">{cachePct}%</span>
            </div>
            <div className="h-2.5 w-full overflow-hidden rounded-full bg-muted">
              <div
                className={cn('h-full rounded-full transition-[width]', cachePct >= 90 ? 'bg-destructive' : cachePct >= 70 ? 'bg-signal' : 'bg-primary')}
                style={{ width: `${Math.max(2, cachePct)}%` }}
              />
            </div>
            <p className="text-xs leading-relaxed text-muted-foreground">{t('system.cacheDesc')}</p>
          </div>
        </Panel>

        <Panel icon={Database} title={t('system.storageTitle')}>
          <StorageHealth storages={s.storages} />
        </Panel>

        <Panel icon={ListChecks} title={t('system.jobsTitle')} accent>
          {s.jobs.length === 0 ? (
            <div className="flex flex-col items-center gap-2 px-4 py-8 text-center">
              <ListChecks className="size-6 text-muted-foreground/70" />
              <p className="text-sm text-muted-foreground">{t('system.jobsEmpty')}</p>
              <p className="text-xs text-muted-foreground/80">{t('system.noJobsDescription')}</p>
            </div>
          ) : (
            <div className="-mx-4 overflow-x-auto sm:-mx-5">
              <Table>
                <TableHeader>
                  <TableRow className="hover:bg-transparent">
                    <TableHead className="pl-4 sm:pl-5">{t('common.status')}</TableHead>
                    <TableHead>{t('common.actions')}</TableHead>
                    <TableHead className="pr-4 sm:pr-5">{t('common.createdAt')}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {s.jobs.slice(0, 12).map((job: Job) => (
                    <TableRow key={job.id}>
                      <TableCell className="pl-4 align-top sm:pl-5">
                        <Badge variant={jobStatusBadge(job.status)}>
                          {(() => {
                            const key = `system.jobStatus.${job.status}`
                            const label = t(key)
                            return label === key ? job.status : label
                          })()}
                        </Badge>
                      </TableCell>
                      <TableCell className="min-w-[160px] align-top">
                        <p className="text-sm font-medium">{jobTypeLabel(t, job.type)}</p>
                        {job.error ? (
                          <p className="mt-0.5 break-words text-xs text-destructive">{t('errors.job_failed', { message: job.error })}</p>
                        ) : job.result !== undefined && job.status === 'succeeded' ? (
                          <p className="mt-0.5 break-words font-mono text-[11px] text-muted-foreground">{jobResultSummary(t, job.result)}</p>
                        ) : (
                          <p className="mt-0.5 inline-flex items-center gap-1 text-[11px] text-muted-foreground">
                            <Clock className="size-3" />
                            {job.finished_at ? formatDate(job.finished_at, lang) : job.started_at ? t('system.jobStatus.running') : t('system.jobStatus.pending')}
                          </p>
                        )}
                      </TableCell>
                      <TableCell className="whitespace-nowrap pr-4 align-top text-xs text-muted-foreground sm:pr-5">{formatDate(job.created_at, lang)}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>
          )}
        </Panel>
      </div>

      {s.incomplete.length === 0 && (
        <p className="mt-5 flex items-center gap-2 text-xs text-muted-foreground">
          <Terminal className="size-3.5" />
          {t('system.incompleteTitle')}: {t('system.incompleteEmpty')}
        </p>
      )}
    </div>
  )
}
