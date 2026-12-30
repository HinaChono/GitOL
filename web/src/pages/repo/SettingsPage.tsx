import * as React from 'react'
import { useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AlertTriangle,
  Clock,
  Cloud,
  Copy,
  GitBranch,
  History,
  Loader2,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Trash2,
  TrashIcon,
} from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { Label } from '@/components/ui/label'
import { Badge } from '@/components/ui/badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import { CopyButton } from '@/components/common/CopyButton'
import {
  addRepoConnection,
  deleteRepo,
  getSnapshots,
  patchRepo,
  removeRepoConnection,
  restoreSnapshot,
  retryRepoConnection,
  runGC,
} from '@/api/repos'
import { listStorages } from '@/api/storages'
import type { ConnectionView, Job, RepoDetail } from '@/api/types'
import { useRepoContext, syncTone } from './RepoLayout'
import { useI18n, useErrorMessage } from '@/i18n'
import { waitForJob } from '@/lib/jobs'
import { formatBytes, formatDate } from '@/lib/utils'

interface GCResultShape {
  removed_chain_snapshots?: number
  removed_orphan_snapshots?: number
  removed_objects?: number
  removed_blobs?: number
  removed_trees?: number
}

function reasonLabel(t: (key: string) => string, reason: string): string {
  const key = `settings.reason.${reason}`
  const label = t(key)
  return label === key ? reason : label
}

function snapshotsQueryKey(repo: RepoDetail) {
  return ['snapshots', repo.owner, repo.name]
}

function SnapshotSection() {
  const { t, lang } = useI18n()
  const errorMessage = useErrorMessage()
  const { repo } = useRepoContext()
  const qc = useQueryClient()
  const [restoreTarget, setRestoreTarget] = React.useState<number | null>(null)

  const snapshotsQuery = useQuery({
    queryKey: snapshotsQueryKey(repo),
    queryFn: () => getSnapshots({ owner: repo.owner, repo: repo.name }),
  })

  const restoreMutation = useMutation({
    mutationFn: (generation: number) => restoreSnapshot({ owner: repo.owner, repo: repo.name }, generation),
    onSuccess: (updated, generation) => {
      toast.success(t('settings.restored', { generation }))
      qc.setQueryData(['repo', updated.owner, updated.name], updated)
      void qc.invalidateQueries({ queryKey: ['snapshots', updated.owner, updated.name] })
      void qc.invalidateQueries({ queryKey: ['tree', `${updated.owner}/${updated.name}`] })
      void qc.invalidateQueries({ queryKey: ['blob', `${updated.owner}/${updated.name}`] })
      void qc.invalidateQueries({ queryKey: ['commits', `${updated.owner}/${updated.name}`] })
      void qc.invalidateQueries({ queryKey: ['branches', updated.owner, updated.name] })
      void qc.invalidateQueries({ queryKey: ['tags', updated.owner, updated.name] })
      setRestoreTarget(null)
    },
    onError: (err) => toast.error(errorMessage(err)),
  })

  const gcMutation = useMutation({
    mutationFn: async () => {
      const job = await runGC({ owner: repo.owner, repo: repo.name })
      return waitForJob(job.id)
    },
    onSuccess: (job: Job) => {
      const r = (job.result ?? {}) as GCResultShape | Record<string, GCResultShape>
      const first = (r as Record<string, GCResultShape>)[repo.connections[0]?.storage ?? ''] ?? (r as GCResultShape)
      toast.success(
        t('settings.gcDone', {
          snapshots: first.removed_chain_snapshots ?? 0,
          orphans: first.removed_orphan_snapshots ?? 0,
          objects: (first.removed_objects ?? 0) + (first.removed_blobs ?? 0) + (first.removed_trees ?? 0),
        }),
      )
      void qc.invalidateQueries({ queryKey: snapshotsQueryKey(repo) })
    },
    onError: (err) => toast.error(errorMessage(err)),
  })

  const data = snapshotsQuery.data

  return (
    <section className="overflow-hidden rounded-2xl border border-border bg-card shadow-card">
      <div className="flex flex-col gap-2 border-b border-border px-5 py-4 sm:flex-row sm:items-center sm:justify-between">
        <div className="flex items-start gap-3">
          <span className="mt-0.5 grid size-9 shrink-0 place-items-center rounded-xl border border-border bg-muted/40 text-foreground">
            <History className="size-[18px]" />
          </span>
          <div>
            <h2 className="font-display text-base font-semibold">{t('settings.snapshotTitle')}</h2>
            <p className="mt-0.5 max-w-2xl text-xs leading-relaxed text-muted-foreground">{t('settings.snapshotDesc')}</p>
          </div>
        </div>
        <Button variant="outline" size="sm" onClick={() => void snapshotsQuery.refetch()} disabled={snapshotsQuery.isFetching}>
          <RefreshCw className={`size-4 ${snapshotsQuery.isFetching ? 'animate-spin' : ''}`} />
          {t('common.refresh')}
        </Button>
      </div>
      <div className="px-5 py-4">
        {snapshotsQuery.isLoading ? (
          <div className="space-y-2">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-14 rounded-xl" />)}</div>
        ) : snapshotsQuery.isError ? (
          <Alert variant="destructive">
            <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
              <span>{errorMessage(snapshotsQuery.error)}</span>
              <Button size="sm" variant="outline" onClick={() => void snapshotsQuery.refetch()}>{t('common.retry')}</Button>
            </AlertDescription>
          </Alert>
        ) : !data || data.items.length === 0 ? (
          <p className="rounded-xl border border-dashed border-border bg-muted/20 px-4 py-6 text-center text-sm text-muted-foreground">{t('settings.snapshotEmpty')}</p>
        ) : (
          <>
            <ul className="space-y-2">
              {data.items.map((snap) => {
                const isCurrent = snap.generation === data.current_generation
                return (
                  <li key={`${snap.generation}-${snap.snapshot}`} className="flex flex-col gap-3 rounded-xl border border-border bg-background px-3.5 py-3 sm:flex-row sm:items-center sm:justify-between">
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-display text-sm font-semibold">{t('settings.generation', { generation: snap.generation })}</span>
                        {isCurrent && <Badge variant="success" className="rounded-full">{t('settings.current')}</Badge>}
                        <Badge variant="outline" className="rounded-full">{reasonLabel(t, snap.reason)}</Badge>
                      </div>
                      <p className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                        <span className="font-mono">{snap.snapshot.slice(0, 12)}</span>
                        <span className="inline-flex items-center gap-1"><Clock className="size-3" />{formatDate(snap.created_at, lang)}</span>
                        <span className="font-mono">{snap.writer}</span>
                        <span>
                          {snap.refs_count} refs · {snap.objects_count ?? 0} objects · {snap.blobs_count ?? 0} files · {formatBytes(snap.size_bytes, lang)}
                        </span>
                      </p>
                    </div>
                    {!isCurrent && (
                      <Button variant="outline" size="sm" className="shrink-0 self-start sm:self-auto" onClick={() => setRestoreTarget(snap.generation)}>
                        <RotateCcw className="size-3.5" />
                        {t('settings.restore')}
                      </Button>
                    )}
                  </li>
                )
              })}
            </ul>
            {data.retention && (
              <p className="mt-3 text-xs text-muted-foreground">{t('settings.retention', { keep: data.retention.keep_snapshots, days: data.retention.keep_days })}</p>
            )}
          </>
        )}
      </div>

      <div className="flex flex-col gap-3 border-t border-border bg-muted/20 px-5 py-4 sm:flex-row sm:items-center sm:justify-between">
        <div className="flex items-start gap-3">
          <span className="mt-0.5 grid size-9 shrink-0 place-items-center rounded-xl border border-border bg-card text-muted-foreground">
            <TrashIcon className="size-[18px]" />
          </span>
          <div>
            <h3 className="font-display text-sm font-semibold">{t('settings.gcTitle')}</h3>
            <p className="mt-0.5 max-w-2xl text-xs leading-relaxed text-muted-foreground">{t('settings.gcDesc')}</p>
          </div>
        </div>
        <Button variant="outline" size="sm" className="shrink-0 self-start sm:self-auto" onClick={() => gcMutation.mutate()} disabled={gcMutation.isPending || repo.empty}>
          <TrashIcon className={`size-4 ${gcMutation.isPending ? 'animate-pulse' : ''}`} />
          {gcMutation.isPending ? t('common.loading') : t('settings.runGc')}
        </Button>
      </div>

      <Dialog open={restoreTarget !== null} onOpenChange={(open) => !open && setRestoreTarget(null)}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>{t('settings.restoreTitle', { generation: restoreTarget ?? '' })}</DialogTitle>
            <DialogDescription>{t('settings.restoreDesc')}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setRestoreTarget(null)} disabled={restoreMutation.isPending}>{t('common.cancel')}</Button>
            <Button disabled={restoreMutation.isPending || restoreTarget === null} onClick={() => restoreTarget !== null && restoreMutation.mutate(restoreTarget)}>
              <RotateCcw className="size-4" />
              {restoreMutation.isPending ? t('common.saving') : t('settings.restoreConfirm')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </section>
  )
}

function ConnectionCard({ conn, repo, canRemove }: { conn: ConnectionView; repo: RepoDetail; canRemove: boolean }) {
  const { t, lang } = useI18n()
  const errorMessage = useErrorMessage()
  const qc = useQueryClient()
  const [removeOpen, setRemoveOpen] = React.useState(false)
  const k = { owner: repo.owner, repo: repo.name }
  const retryMutation = useMutation({
    mutationFn: () => retryRepoConnection(k, conn.storage),
    onSuccess: (updated) => {
      toast.success(t('settings.retryQueued'))
      qc.setQueryData(['repo', updated.owner, updated.name], updated)
      void qc.invalidateQueries({ queryKey: ['repos'] })
    },
    onError: (err) => toast.error(errorMessage(err)),
  })
  const removeMutation = useMutation({
    mutationFn: () => removeRepoConnection(k, conn.storage),
    onSuccess: (updated) => {
      toast.success(t('settings.connectionRemoved', { storage: conn.storage }))
      qc.setQueryData(['repo', updated.owner, updated.name], updated)
      void qc.invalidateQueries({ queryKey: ['repos'] })
      void qc.invalidateQueries({ queryKey: ['storages'] })
      setRemoveOpen(false)
    },
    onError: (err) => toast.error(errorMessage(err)),
  })
  const statusLabel =
    conn.status === 'idle' ? t('settings.connIdle')
      : conn.status === 'error' ? t('settings.connError')
        : conn.status === 'uploading' ? t('settings.connUploading')
          : conn.status === 'unknown' ? t('settings.connUnknown')
            : t('settings.connQueued')
  return (
    <div className="rounded-2xl border border-border bg-background p-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-2">
            <Cloud className="size-4 shrink-0 text-muted-foreground" />
            <span className="font-mono text-sm font-semibold">{conn.storage}</span>
            {conn.storage_description && <span className="truncate text-sm text-muted-foreground">· {conn.storage_description}</span>}
            <Badge variant="outline" className="rounded-full uppercase">{conn.type || '—'}</Badge>
            <Badge variant={syncTone(conn.status)} className="rounded-full">{statusLabel}</Badge>
          </div>
          <p className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
            {conn.mode && <span className="font-mono">{conn.mode}</span>}
            <span className="font-mono">gen {conn.generation}</span>
            <span className="font-mono">rev {conn.synced_revision} / {conn.desired_revision}</span>
            {conn.last_synced_at && <span>{t('settings.lastSynced')}: {formatDate(conn.last_synced_at, lang)}</span>}
          </p>
          {conn.pending_files > 0 && (
            <p className="mt-2 inline-flex items-center gap-1.5 rounded-full border border-border bg-muted/40 px-2.5 py-1 text-xs text-muted-foreground">
              <Loader2 className="size-3 animate-spin" />
              {t('settings.pendingProgress', { files: conn.pending_files, size: formatBytes(conn.pending_bytes, lang) })}
            </p>
          )}
          {conn.last_error && (
            <Alert variant="destructive" className="mt-3 py-2.5">
              <AlertDescription className="break-words font-mono text-[11px]">{conn.last_error}</AlertDescription>
            </Alert>
          )}
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-1.5">
          {(conn.status === 'error' || conn.status === 'queued' || conn.status === 'unknown') && (
            <Button variant="outline" size="sm" onClick={() => retryMutation.mutate()} disabled={retryMutation.isPending}>
              <RefreshCw className={`size-3.5 ${retryMutation.isPending ? 'animate-spin' : ''}`} />
              {t('settings.syncNow')}
            </Button>
          )}
          <Button variant="outline" size="sm" onClick={() => setRemoveOpen(true)} disabled={!canRemove}>
            <Trash2 className="size-3.5" />
            {t('settings.removeConnection')}
          </Button>
        </div>
      </div>
      <Dialog open={removeOpen} onOpenChange={setRemoveOpen}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>{t('settings.removeConnectionTitle', { storage: conn.storage })}</DialogTitle>
            <DialogDescription>{t('settings.removeConnectionDesc', { name: repo.name, storage: conn.storage })}</DialogDescription>
          </DialogHeader>
          {removeMutation.isError && <Alert variant="destructive"><AlertDescription>{errorMessage(removeMutation.error)}</AlertDescription></Alert>}
          <DialogFooter>
            <Button variant="outline" onClick={() => setRemoveOpen(false)} disabled={removeMutation.isPending}>{t('common.cancel')}</Button>
            <Button variant="destructive" onClick={() => removeMutation.mutate()} disabled={removeMutation.isPending}>
              <Trash2 className="size-4" />
              {removeMutation.isPending ? t('common.deleting') : t('settings.removeConnection')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}

function ConnectionsSection() {
  const { t } = useI18n()
  const errorMessage = useErrorMessage()
  const { repo } = useRepoContext()
  const qc = useQueryClient()
  const storagesQuery = useQuery({ queryKey: ['storages'], queryFn: listStorages })
  const [selectedStorage, setSelectedStorage] = React.useState('')
  const connected = new Set(repo.connections.map((c) => c.storage))
  const available = (storagesQuery.data?.items ?? []).filter((s) => !connected.has(s.id))
  const effectiveStorage = selectedStorage && available.some((s) => s.id === selectedStorage) ? selectedStorage : available[0]?.id ?? ''
  const addMutation = useMutation({
    mutationFn: (storage: string) => addRepoConnection({ owner: repo.owner, repo: repo.name }, storage),
    onSuccess: (updated, storage) => {
      toast.success(t('settings.connectionAdded', { storage }))
      qc.setQueryData(['repo', updated.owner, updated.name], updated)
      void qc.invalidateQueries({ queryKey: ['repos'] })
      void qc.invalidateQueries({ queryKey: ['storages'] })
      setSelectedStorage('')
    },
    onError: (err) => toast.error(errorMessage(err)),
  })

  return (
    <section className="rounded-2xl border border-border bg-card p-5 shadow-card sm:p-6">
      <div className="flex items-start gap-3">
        <span className="mt-0.5 grid size-9 shrink-0 place-items-center rounded-xl border border-border bg-muted/40 text-foreground">
          <Cloud className="size-[18px]" />
        </span>
        <div>
          <h2 className="font-display text-base font-semibold">{t('settings.storageTitle')}</h2>
          <p className="mt-0.5 max-w-2xl text-xs leading-relaxed text-muted-foreground">{t('settings.storageDesc')}</p>
        </div>
      </div>
      <div className="mt-5 space-y-3">
        {repo.connections.map((conn) => (
          <ConnectionCard key={conn.storage} conn={conn} repo={repo} canRemove={repo.connections.length > 1} />
        ))}
        {repo.connections.length <= 1 && <p className="text-xs text-muted-foreground">{t('settings.lastConnectionHint')}</p>}
      </div>
      <div className="mt-5 border-t border-border pt-4">
        <Label htmlFor="add-connection-storage">{t('settings.addConnectionLabel')}</Label>
        {available.length === 0 ? (
          <p className="mt-2 rounded-xl border border-dashed border-border bg-muted/20 px-3.5 py-3 text-xs text-muted-foreground">
            {storagesQuery.isLoading ? t('common.loading') : t('settings.allConnectionsAttached')}
          </p>
        ) : (
          <div className="mt-2 flex flex-col gap-2 sm:flex-row">
            <Select value={effectiveStorage} onValueChange={setSelectedStorage}>
              <SelectTrigger id="add-connection-storage" className="min-w-0 flex-1 rounded-full">
                <SelectValue placeholder={t('settings.selectStorage')} />
              </SelectTrigger>
              <SelectContent>
                {available.map((s) => (
                  <SelectItem key={s.id} value={s.id}>
                    <span className="font-medium">{s.description || s.id}</span>
                    <span className="ml-2 font-mono text-xs text-muted-foreground">{s.id} · {s.type}</span>
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button onClick={() => effectiveStorage && addMutation.mutate(effectiveStorage)} disabled={!effectiveStorage || addMutation.isPending}>
              {addMutation.isPending ? <Loader2 className="size-4 animate-spin" /> : <Plus className="size-4" />}
              {t('settings.addConnection')}
            </Button>
          </div>
        )}
        <p className="mt-2 text-xs leading-relaxed text-muted-foreground">{t('settings.addConnectionHint')}</p>
      </div>
    </section>
  )
}

function GeneralSection() {
  const { t, lang } = useI18n()
  const errorMessage = useErrorMessage()
  const { repo } = useRepoContext()
  const qc = useQueryClient()
  const navigate = useNavigate()
  const [owner, setOwner] = React.useState(repo.owner)
  const [description, setDescription] = React.useState(repo.description)
  const [defaultBranch, setDefaultBranch] = React.useState(repo.default_branch)
  const [error, setError] = React.useState('')

  const mutation = useMutation({
    mutationFn: (patch: { owner?: string; description?: string; default_branch?: string }) => patchRepo({ owner: repo.owner, repo: repo.name }, patch),
    onSuccess: (updated, variables) => {
      toast.success(t('settings.saved'))
      qc.setQueryData(['repo', updated.owner, updated.name], updated)
      void qc.invalidateQueries({ queryKey: ['repos'] })
      void qc.invalidateQueries({ queryKey: ['branches', updated.owner, updated.name] })
      if (variables.owner && updated.owner !== repo.owner) {
        navigate(`/repos/${encodeURIComponent(updated.owner)}/${encodeURIComponent(updated.name)}/settings`, { replace: true })
      }
    },
  })

  const dirty = owner.trim() !== repo.owner || description.trim() !== repo.description || defaultBranch.trim() !== repo.default_branch

  function onSubmit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    const nextOwner = owner.trim()
    const branch = defaultBranch.trim()
    if (!nextOwner || !/^[a-z0-9](?:[a-z0-9-]{0,37}[a-z0-9])?$/.test(nextOwner)) {
      setError(t('settings.ownerHint'))
      return
    }
    if (!branch || branch.startsWith('-') || branch.startsWith('refs/') || branch.includes('..') || !/^[A-Za-z0-9._/-]+$/.test(branch)) {
      setError(t('settings.defaultBranchHint'))
      return
    }
    const patch: { owner?: string; description?: string; default_branch?: string } = {}
    if (nextOwner !== repo.owner) patch.owner = nextOwner
    if (description.trim() !== repo.description) patch.description = description.trim()
    if (branch !== repo.default_branch) patch.default_branch = branch
    mutation.mutate(patch)
  }

  return (
    <form onSubmit={onSubmit} className="rounded-2xl border border-border bg-card p-5 shadow-card sm:p-6">
      <div className="flex items-start gap-3">
        <span className="mt-0.5 grid size-9 shrink-0 place-items-center rounded-xl border border-border bg-muted/40 text-foreground">
          <GitBranch className="size-[18px]" />
        </span>
        <div>
          <h2 className="font-display text-base font-semibold">{t('settings.generalTitle')}</h2>
          <p className="mt-0.5 max-w-2xl text-xs leading-relaxed text-muted-foreground">{t('settings.generalDesc')}</p>
        </div>
      </div>

      <div className="mt-5 grid gap-5 md:grid-cols-2">
        <div className="space-y-2">
          <Label htmlFor="settings-owner">{t('settings.ownerLabel')}</Label>
          <Input id="settings-owner" value={owner} onChange={(e) => setOwner(e.target.value)} className="font-mono" autoComplete="off" spellCheck={false} />
          <p className="text-xs leading-relaxed text-muted-foreground">{t('settings.ownerHint')}</p>
        </div>
        <div className="space-y-2">
          <Label htmlFor="settings-default-branch">{t('settings.defaultBranchLabel')}</Label>
          <Input id="settings-default-branch" value={defaultBranch} onChange={(e) => setDefaultBranch(e.target.value)} className="font-mono" autoComplete="off" spellCheck={false} />
          <p className="text-xs leading-relaxed text-muted-foreground">{t('settings.defaultBranchHint')}</p>
        </div>
        <div className="space-y-2 md:col-span-2">
          <Label htmlFor="settings-description">{t('settings.descriptionLabel')}</Label>
          <Textarea id="settings-description" value={description} onChange={(e) => setDescription(e.target.value)} placeholder={t('settings.descriptionPlaceholder')} rows={3} maxLength={500} />
        </div>
        <div className="space-y-2 md:col-span-2">
          <Label>{t('settings.cloneTitle')}</Label>
          <div className="flex items-center gap-2 rounded-full border border-border bg-muted/40 px-4 py-2.5">
            <Copy className="size-3.5 shrink-0 text-muted-foreground" />
            <code className="min-w-0 flex-1 break-all text-xs">{repo.clone_url}</code>
            <CopyButton text={repo.clone_url} iconOnly variant="ghost" />
          </div>
        </div>
      </div>

      {(error || mutation.isError) && (
        <Alert variant="destructive" className="mt-4">
          <AlertDescription>{error || errorMessage(mutation.error)}</AlertDescription>
        </Alert>
      )}

      <div className="mt-5 flex flex-col-reverse gap-2 border-t border-border pt-4 sm:flex-row sm:items-center sm:justify-between">
        <span className="text-xs text-muted-foreground">
          <span className="font-mono">{repo.object_format}</span> · gen {repo.generation} · {formatDate(repo.updated_at, lang)}
        </span>
        <div className="flex gap-2">
          <Button type="button" variant="outline" disabled={!dirty || mutation.isPending} onClick={() => { setOwner(repo.owner); setDescription(repo.description); setDefaultBranch(repo.default_branch); setError('') }}>
            {t('common.cancel')}
          </Button>
          <Button type="submit" disabled={!dirty || mutation.isPending}>
            <Save className="size-4" />
            {mutation.isPending ? t('common.saving') : t('settings.saveChanges')}
          </Button>
        </div>
      </div>
    </form>
  )
}

function DangerSection() {
  const { t } = useI18n()
  const errorMessage = useErrorMessage()
  const { repo } = useRepoContext()
  const navigate = useNavigate()
  const qc = useQueryClient()
  const [open, setOpen] = React.useState(false)
  const [confirm, setConfirm] = React.useState('')
  const fullName = `${repo.owner}/${repo.name}`

  const mutation = useMutation({
    mutationFn: () => deleteRepo({ owner: repo.owner, repo: repo.name }),
    onSuccess: () => {
      toast.success(t('settings.deleted'))
      qc.removeQueries({ queryKey: ['repo', repo.owner, repo.name] })
      void qc.invalidateQueries({ queryKey: ['repos'] })
      void qc.invalidateQueries({ queryKey: ['storages'] })
      void qc.invalidateQueries({ queryKey: ['system'] })
      setOpen(false)
      navigate('/', { replace: true })
    },
  })

  const mismatch = confirm !== fullName

  return (
    <section className="rounded-2xl border border-destructive/30 bg-destructive/[0.025] p-5 shadow-sm sm:p-6">
      <div className="flex items-start gap-3">
        <span className="mt-0.5 grid size-9 shrink-0 place-items-center rounded-xl border border-destructive/25 bg-destructive/10 text-destructive">
          <AlertTriangle className="size-[18px]" />
        </span>
        <div className="min-w-0 flex-1">
          <h2 className="font-display text-base font-semibold text-destructive">{t('settings.dangerTitle')}</h2>
          <p className="mt-0.5 max-w-2xl text-xs leading-relaxed text-muted-foreground">{t('settings.dangerDesc')}</p>
        </div>
      </div>
      <div className="mt-4 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <p className="text-xs text-muted-foreground">
          <span className="font-mono">{fullName}</span> · <span className="font-mono">{repo.connections.map((c) => c.storage).join(', ')}</span>
        </p>
        <Button variant="destructive" size="sm" onClick={() => { setConfirm(''); setOpen(true) }}>
          <Trash2 className="size-4" />
          {t('settings.deleteRepo')}
        </Button>
      </div>

      <Dialog open={open} onOpenChange={(next) => { setOpen(next); if (!next) setConfirm('') }}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>{t('settings.deleteTitle', { owner: repo.owner, name: repo.name })}</DialogTitle>
            <DialogDescription>{t('settings.deleteDesc', { storage: repo.connections.map((c) => c.storage).join(', ') })}</DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <Label htmlFor="delete-confirm">{t('settings.deleteConfirmLabel', { owner: repo.owner, name: repo.name })}</Label>
            <Input id="delete-confirm" value={confirm} onChange={(e) => setConfirm(e.target.value)} className="font-mono" autoComplete="off" spellCheck={false} placeholder={fullName} />
            {confirm.length > 0 && mismatch && <p className="text-xs text-destructive">{t('settings.deleteMismatch')}</p>}
            {mutation.isError && <Alert variant="destructive"><AlertDescription>{errorMessage(mutation.error)}</AlertDescription></Alert>}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setOpen(false)} disabled={mutation.isPending}>{t('common.cancel')}</Button>
            <Button variant="destructive" disabled={mismatch || mutation.isPending} onClick={() => mutation.mutate()}>
              <Trash2 className="size-4" />
              {mutation.isPending ? t('common.deleting') : t('settings.deleteRepoButton')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </section>
  )
}

export function SettingsPage() {
  const { t } = useI18n()
  const { repo } = useRepoContext()
  return (
    <div className="mx-auto max-w-4xl space-y-5">
      <div>
        <h2 className="font-display text-xl font-semibold tracking-tight">{t('settings.title')}</h2>
        <p className="mt-1 text-sm text-muted-foreground">{t('settings.subtitle')}</p>
      </div>
      <GeneralSection key={`${repo.owner}\u0000${repo.description}\u0000${repo.default_branch}`} />
      <ConnectionsSection />
      <SnapshotSection />
      <DangerSection />
    </div>
  )
}
