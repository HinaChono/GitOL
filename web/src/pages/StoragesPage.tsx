import * as React from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import {
  AlertTriangle,
  Check,
  CheckCircle2,
  Cloud,
  Database,
  HardDrive,
  Loader2,
  Pencil,
  Plug,
  Plus,
  RefreshCw,
  ShieldAlert,
  Trash2,
  X,
  XCircle,
} from 'lucide-react'
import { toast } from 'sonner'
import { PageHeader } from '@/components/layout/PageHeader'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Badge } from '@/components/ui/badge'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import { Switch } from '@/components/ui/switch'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select'
import {
  createStorage,
  deleteStorage,
  listStorages,
  refreshStorage,
  testStorageCandidate,
  testStorageSaved,
  updateStorage,
} from '@/api/storages'
import type { ProbeHTTPResponse, StorageInput, StoragePatch, StorageView } from '@/api/types'
import { useI18n, useErrorMessage } from '@/i18n'
import { cn } from '@/lib/utils'

const storageIdRe = /^[a-z0-9][a-z0-9-]{0,31}$/

const capKeys = ['conditional_put', 'exclusive_dir', 'server_lock', 'read_after_write', 'multipart'] as const

function tierLabel(t: (key: string) => string, tier?: string) {
  return tier === 'full' ? t('storages.tierFull') : t('storages.tierLimited')
}

function modeLabel(t: (key: string) => string, mode?: string) {
  if (mode === 'cas') return t('storages.modeCas')
  if (mode === 'server-lock') return t('storages.modeServerLock')
  if (mode === 'single-writer') return t('storages.modeSingleWriter')
  return mode ?? ''
}

function probeBadge(t: (key: string) => string, s: StorageView) {
  const p = s.probe
  if (p.state === 'verified') {
    return {
      variant: (p.tier === 'full' ? 'success' : 'signal') as 'success' | 'signal',
      label: modeLabel(t, p.mode),
    }
  }
  if (p.state === 'unreachable') return { variant: 'destructive' as const, label: t('storages.probeUnreachable') }
  return { variant: 'outline' as const, label: t('storages.probeUnverified') }
}

interface ProbeReportProps {
  result: ProbeHTTPResponse | null
  loading?: boolean
}

function ProbeReport({ result, loading }: ProbeReportProps) {
  const { t } = useI18n()
  const errorMessage = useErrorMessage()
  if (loading) {
    return (
      <div className="flex items-center gap-2.5 rounded-xl border border-border bg-muted/30 px-4 py-3 text-sm text-muted-foreground">
        <Loader2 className="size-4 animate-spin text-primary" />
        {t('storages.testing')}
      </div>
    )
  }
  if (!result) return null
  if (!result.ok) {
    return (
      <Alert variant="destructive">
        <XCircle />
        <div className="min-w-0">
          <AlertTitle>{t('storages.testFailed')}</AlertTitle>
          <AlertDescription>
            <p className="break-words">{result.error ? errorMessage(result.error) : t('errors.probe_failed')}</p>
            {result.error?.message && <p className="mt-1 break-words font-mono text-[11px] opacity-80">{result.error.message}</p>}
          </AlertDescription>
        </div>
      </Alert>
    )
  }
  const p = result.probe!
  return (
    <div className="rounded-xl border border-primary/25 bg-primary/[0.045] p-4">
      <div className="flex flex-wrap items-center gap-2">
        <CheckCircle2 className="size-4 text-primary" />
        <span className="text-sm font-semibold">{t('storages.testOk')}</span>
        <Badge variant={p.tier === 'full' ? 'success' : 'signal'}>{tierLabel(t, p.tier)}</Badge>
        <Badge variant="outline">{modeLabel(t, p.mode)}</Badge>
      </div>
      {p.capabilities && (
        <dl className="mt-3 grid grid-cols-1 gap-x-4 gap-y-1.5 sm:grid-cols-2">
          {capKeys.map((key) => {
            const ok = p.capabilities?.[key] ?? false
            return (
              <div key={key} className="flex items-center gap-2 text-xs">
                {ok ? <Check className="size-3.5 shrink-0 text-primary" /> : <X className="size-3.5 shrink-0 text-muted-foreground/60" />}
                <dt className={cn('min-w-0 flex-1', !ok && 'text-muted-foreground')}>{t(`storages.cap.${key}`)}</dt>
                <dd className="sr-only">{ok ? t('common.confirm') : t('common.none')}</dd>
              </div>
            )
          })}
        </dl>
      )}
      {p.tier !== 'full' && (
        <p className="mt-3 flex items-start gap-2 rounded-lg border border-signal/35 bg-signal/10 px-3 py-2 text-xs leading-relaxed">
          <AlertTriangle className="mt-0.5 size-3.5 shrink-0 text-[hsl(var(--signal))]" />
          {t('storages.limitedWarn')}
        </p>
      )}
      {p.warnings && p.warnings.length > 0 && (
        <ul className="mt-3 space-y-1">
          {p.warnings.map((w, i) => (
            <li key={i} className="break-words text-xs text-muted-foreground">
              • {w}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

interface FormState {
  id: string
  type: 's3' | 'webdav'
  description: string
  mode: 'attach' | 'initialize'
  coordination: 'auto' | 'single-writer'
  endpoint: string
  region: string
  bucket: string
  prefix: string
  pathStyle: boolean
  accessKey: string
  secretKey: string
  sessionToken: string
  url: string
  username: string
  password: string
  caCert: string
}

function emptyForm(): FormState {
  return {
    id: '',
    type: 's3',
    description: '',
    mode: 'initialize',
    coordination: 'auto',
    endpoint: '',
    region: 'us-east-1',
    bucket: '',
    prefix: '',
    pathStyle: true,
    accessKey: '',
    secretKey: '',
    sessionToken: '',
    url: '',
    username: '',
    password: '',
    caCert: '',
  }
}

function formFromView(v: StorageView): FormState {
  const c = (v.config ?? {}) as Record<string, unknown>
  const str = (key: string) => (typeof c[key] === 'string' ? (c[key] as string) : '')
  const base = emptyForm()
  return {
    ...base,
    id: v.id,
    type: v.type === 'webdav' ? 'webdav' : 's3',
    description: v.description ?? '',
    coordination: v.coordination === 'single-writer' ? 'single-writer' : 'auto',
    endpoint: str('endpoint'),
    region: str('region') || 'us-east-1',
    bucket: str('bucket'),
    prefix: str('prefix'),
    pathStyle: typeof c.path_style === 'boolean' ? (c.path_style as boolean) : true,
    url: str('url'),
    username: str('username'),
    caCert: str('ca_cert'),
  }
}

interface StorageDialogProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  editing: StorageView | null
}

function StorageDialog({ open, onOpenChange, editing }: StorageDialogProps) {
  const { t } = useI18n()
  const errorMessage = useErrorMessage()
  const qc = useQueryClient()
  const existingConfig = (editing?.config ?? {}) as Record<string, unknown>
  const cfgFlag = (key: string) => existingConfig[key] === true
  const hasSavedSecretKey = cfgFlag('has_secret_key')
  const hasSavedPassword = cfgFlag('has_password')
  const hasSavedAccessKey = cfgFlag('has_access_key')
  const hasSavedSessionToken = cfgFlag('has_session_token')
  const [form, setForm] = React.useState<FormState>(() => (editing ? formFromView(editing) : emptyForm()))
  const [showAdvanced, setShowAdvanced] = React.useState(false)
  const [error, setError] = React.useState('')
  const [report, setReport] = React.useState<ProbeHTTPResponse | null>(null)
  const [testing, setTesting] = React.useState(false)
  const hasSavedSecret = form.type === 's3' ? hasSavedSecretKey : hasSavedPassword

  const set = <K extends keyof FormState>(key: K, value: FormState[K]) => {
    setForm((f) => ({ ...f, [key]: value }))
    setReport(null)
  }

  function validate(): string {
    if (!editing) {
      if (!form.id.trim()) return t('storages.idRequired')
      if (!storageIdRe.test(form.id.trim())) return t('storages.idHint')
    }
    if (form.type === 'webdav') {
      if (!form.url.trim()) return t('storages.urlRequired')
    } else {
      const missingSecret = !editing || !hasSavedSecret
      if (!form.endpoint.trim() || !form.region.trim() || !form.bucket.trim() || !form.accessKey.trim() || (missingSecret && !form.secretKey.trim())) {
        return t('storages.s3Required')
      }
    }
    return ''
  }

  function buildCandidate(): StorageInput {
    if (form.type === 's3') {
      return {
        id: form.id.trim(),
        type: 's3',
        description: form.description.trim(),
        coordination: form.coordination,
        mode: form.mode,
        endpoint: form.endpoint.trim(),
        region: form.region.trim(),
        bucket: form.bucket.trim(),
        prefix: form.prefix.trim(),
        path_style: form.pathStyle,
        access_key: form.accessKey.trim(),
        secret_key: form.secretKey,
        session_token: form.sessionToken || undefined,
      }
    }
    return {
      id: form.id.trim(),
      type: 'webdav',
      description: form.description.trim(),
      coordination: form.coordination,
      mode: form.mode,
      url: form.url.trim(),
      username: form.username.trim(),
      password: form.password || undefined,
      ca_cert: form.caCert.trim() || undefined,
    }
  }

  function buildPatch(): StoragePatch {
    const patch: StoragePatch = {
      description: form.description.trim(),
      coordination: form.coordination,
    }
    if (form.type === 's3') {
      patch.endpoint = form.endpoint.trim()
      patch.region = form.region.trim()
      patch.bucket = form.bucket.trim()
      patch.prefix = form.prefix.trim()
      patch.path_style = form.pathStyle
      if (form.accessKey.trim()) patch.access_key = form.accessKey.trim()
      if (form.secretKey) patch.secret_key = form.secretKey
      if (form.sessionToken) patch.session_token = form.sessionToken
    } else {
      patch.url = form.url.trim()
      patch.username = form.username.trim()
      patch.ca_cert = form.caCert.trim()
      if (form.password) patch.password = form.password
    }
    return patch
  }

  async function runTest() {
    if (!editing) {
      const v = validate()
      if (v) {
        setError(v)
        return
      }
    }
    setError('')
    setTesting(true)
    setReport(null)
    try {
      const candidate = buildCandidate()
      // For an existing connection, if new credentials were entered we can probe the
      // candidate; otherwise test the saved configuration since secrets are write-only.
      const newCredentialsEntered = form.type === 's3' ? form.secretKey.trim() !== '' : form.password !== ''
      const res = editing && !newCredentialsEntered ? await testStorageSaved(editing.id) : await testStorageCandidate({ ...candidate, mode: editing ? undefined : candidate.mode })
      setReport(res)
    } catch (err) {
      setReport({ ok: false, error: { code: err instanceof Error && 'code' in err ? String((err as { code: unknown }).code) : 'probe_failed', message: err instanceof Error ? err.message : String(err) } })
    } finally {
      setTesting(false)
    }
  }

  const saveMutation = useMutation({
    mutationFn: async () => {
      if (editing) return updateStorage(editing.id, buildPatch())
      return createStorage(buildCandidate())
    },
    onSuccess: () => {
      toast.success(editing ? t('storages.updated') : t('storages.saved'))
      void qc.invalidateQueries({ queryKey: ['storages'] })
      void qc.invalidateQueries({ queryKey: ['system'] })
      void qc.invalidateQueries({ queryKey: ['repos'] })
      onOpenChange(false)
    },
  })

  function onSubmit(e: React.FormEvent) {
    e.preventDefault()
    const v = validate()
    if (v) {
      setError(v)
      return
    }
    setError('')
    saveMutation.mutate()
  }

  const busy = saveMutation.isPending || testing
  const isS3 = form.type === 's3'

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next) }}>
      <DialogContent className="max-h-[92dvh] w-[calc(100vw-1.5rem)] max-w-2xl overflow-y-auto scrollbar-thin p-0">
        <div className="sticky top-0 z-10 border-b border-border bg-card px-5 py-4 sm:px-6">
          <DialogHeader>
            <DialogTitle>{editing ? t('storages.edit') : t('storages.add')}</DialogTitle>
            <DialogDescription>{t('storages.portableHint')}</DialogDescription>
          </DialogHeader>
        </div>
        <form onSubmit={onSubmit} className="space-y-5 px-5 py-5 sm:px-6">
          <div className="grid gap-4 sm:grid-cols-2">
            <div className="space-y-2">
              <Label htmlFor="storage-id">{t('storages.idLabel')}</Label>
              <Input
                id="storage-id"
                value={form.id}
                onChange={(e) => set('id', e.target.value)}
                disabled={!!editing}
                placeholder="home-nas"
                autoComplete="off"
                spellCheck={false}
                className="font-mono"
              />
              {!editing && <p className="text-xs leading-relaxed text-muted-foreground">{t('storages.idHint')}</p>}
            </div>
            <div className="space-y-2">
              <Label htmlFor="storage-type">{t('storages.typeLabel')}</Label>
              <Select value={form.type} onValueChange={(v) => { set('type', v as 's3' | 'webdav'); setReport(null) }} disabled={!!editing}>
                <SelectTrigger id="storage-type">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="s3">{t('storages.typeS3')}</SelectItem>
                  <SelectItem value="webdav">{t('storages.typeWebDav')}</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-2 sm:col-span-2">
              <Label htmlFor="storage-description">{t('storages.descriptionLabel')}</Label>
              <Input
                id="storage-description"
                value={form.description}
                onChange={(e) => set('description', e.target.value)}
                placeholder={t('storages.descriptionPlaceholder')}
              />
            </div>
          </div>

          {!editing && (
            <fieldset className="space-y-2.5">
              <legend className="text-sm font-semibold">{t('storages.modeLabel')}</legend>
              <div className="grid gap-2.5 sm:grid-cols-2">
                {(['initialize', 'attach'] as const).map((m) => {
                  const active = form.mode === m
                  return (
                    <button
                      key={m}
                      type="button"
                      onClick={() => { set('mode', m); setReport(null) }}
                      aria-pressed={active}
                      className={cn(
                        'rounded-xl border px-3.5 py-3 text-left transition-colors',
                        active ? 'border-primary bg-primary/[0.06] shadow-[inset_0_0_0_1px_hsl(var(--primary))]' : 'border-border bg-background/40 hover:border-primary/40',
                      )}
                    >
                      <span className="flex items-center gap-2 font-display text-sm font-semibold">
                        <span className={cn('grid size-4 shrink-0 place-items-center rounded-full border', active ? 'border-primary' : 'border-muted-foreground/50')}>
                          {active && <span className="size-2 rounded-full bg-primary" />}
                        </span>
                        {m === 'initialize' ? t('storages.modeInit') : t('storages.modeAttach')}
                      </span>
                      <span className="mt-1.5 block text-xs leading-relaxed text-muted-foreground">
                        {m === 'initialize' ? t('storages.modeInitHint') : t('storages.modeAttachHint')}
                      </span>
                    </button>
                  )
                })}
              </div>
            </fieldset>
          )}

          {isS3 ? (
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-2 sm:col-span-2">
                <Label htmlFor="s3-endpoint">{t('storages.endpointLabel')}</Label>
                <Input
                  id="s3-endpoint"
                  value={form.endpoint}
                  onChange={(e) => set('endpoint', e.target.value)}
                  placeholder="https://s3.example.com"
                  autoComplete="off"
                  spellCheck={false}
                  className="font-mono"
                />
                <p className="text-xs leading-relaxed text-muted-foreground">{t('storages.endpointHint')}</p>
              </div>
              <div className="space-y-2">
                <Label htmlFor="s3-region">{t('storages.regionLabel')}</Label>
                <Input id="s3-region" value={form.region} onChange={(e) => set('region', e.target.value)} autoComplete="off" spellCheck={false} className="font-mono" />
              </div>
              <div className="space-y-2">
                <Label htmlFor="s3-bucket">{t('storages.bucketLabel')}</Label>
                <Input id="s3-bucket" value={form.bucket} onChange={(e) => set('bucket', e.target.value)} autoComplete="off" spellCheck={false} className="font-mono" />
              </div>
              <div className="space-y-2">
                <Label htmlFor="s3-access">{t('storages.accessKeyLabel')}</Label>
                <Input
                  id="s3-access"
                  value={form.accessKey}
                  onChange={(e) => set('accessKey', e.target.value)}
                  autoComplete="off"
                  spellCheck={false}
                  className="font-mono"
                  placeholder={editing && hasSavedAccessKey ? t('storages.secretKeepHint') : ''}
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="s3-secret">{t('storages.secretKeyLabel')}</Label>
                <Input
                  id="s3-secret"
                  type="password"
                  value={form.secretKey}
                  onChange={(e) => set('secretKey', e.target.value)}
                  autoComplete="new-password"
                  className="font-mono"
                  placeholder={editing && hasSavedSecretKey ? t('storages.secretPlaceholder') : ''}
                />
                {editing && hasSavedSecretKey && <p className="text-xs text-muted-foreground">{t('storages.secretKeepHint')}</p>}
              </div>
            </div>
          ) : (
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-2 sm:col-span-2">
                <Label htmlFor="dav-url">{t('storages.urlLabel')}</Label>
                <Input
                  id="dav-url"
                  value={form.url}
                  onChange={(e) => set('url', e.target.value)}
                  placeholder="https://dav.example.com/dav/gitol/"
                  autoComplete="off"
                  spellCheck={false}
                  className="font-mono"
                />
                <p className="text-xs leading-relaxed text-muted-foreground">{t('storages.urlHint')}</p>
              </div>
              <div className="space-y-2">
                <Label htmlFor="dav-user">{t('storages.usernameLabel')}</Label>
                <Input id="dav-user" value={form.username} onChange={(e) => set('username', e.target.value)} autoComplete="off" spellCheck={false} />
              </div>
              <div className="space-y-2">
                <Label htmlFor="dav-pass">{t('storages.passwordLabel')}</Label>
                <Input
                  id="dav-pass"
                  type="password"
                  value={form.password}
                  onChange={(e) => set('password', e.target.value)}
                  autoComplete="new-password"
                  placeholder={editing && hasSavedPassword ? t('storages.secretPlaceholder') : ''}
                />
                {editing && hasSavedPassword && <p className="text-xs text-muted-foreground">{t('storages.secretKeepHint')}</p>}
              </div>
            </div>
          )}

          <div className="rounded-xl border border-border bg-background/40">
            <button
              type="button"
              onClick={() => setShowAdvanced((v) => !v)}
              className="flex w-full items-center justify-between px-4 py-3 text-left text-sm font-medium"
              aria-expanded={showAdvanced}
            >
              {t('storages.advanced')}
              <span className="text-xs text-muted-foreground">{showAdvanced ? t('storages.hideAdvanced') : t('storages.revealAdvanced')}</span>
            </button>
            {showAdvanced && (
              <div className="grid gap-4 border-t border-border px-4 py-4 sm:grid-cols-2">
                <div className="space-y-2">
                  <Label htmlFor="storage-coordination">{t('storages.coordinationLabel')}</Label>
                  <Select value={form.coordination} onValueChange={(v) => set('coordination', v as 'auto' | 'single-writer')}>
                    <SelectTrigger id="storage-coordination">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="auto">{t('storages.coordinationAuto')}</SelectItem>
                      <SelectItem value="single-writer">{t('storages.coordinationSingle')}</SelectItem>
                    </SelectContent>
                  </Select>
                  <p className="text-xs leading-relaxed text-muted-foreground">{t('storages.coordinationHint')}</p>
                </div>
                {isS3 ? (
                  <>
                    <div className="space-y-2">
                      <Label htmlFor="s3-prefix">{t('storages.prefixLabel')}</Label>
                      <Input id="s3-prefix" value={form.prefix} onChange={(e) => set('prefix', e.target.value)} placeholder="gitol" autoComplete="off" spellCheck={false} className="font-mono" />
                      <p className="text-xs leading-relaxed text-muted-foreground">{t('storages.prefixHint')}</p>
                    </div>
                    <div className="flex items-center justify-between gap-3 rounded-lg border border-border bg-card px-3.5 py-3 sm:col-span-2">
                      <Label htmlFor="s3-path-style" className="cursor-pointer">{t('storages.pathStyleLabel')}</Label>
                      <Switch id="s3-path-style" checked={form.pathStyle} onCheckedChange={(v) => set('pathStyle', v)} />
                    </div>
                    <div className="space-y-2 sm:col-span-2">
                      <Label htmlFor="s3-token">{t('storages.sessionTokenLabel')}</Label>
                      <Input
                        id="s3-token"
                        type="password"
                        value={form.sessionToken}
                        onChange={(e) => set('sessionToken', e.target.value)}
                        autoComplete="new-password"
                        className="font-mono"
                        placeholder={editing && hasSavedSessionToken ? t('storages.secretPlaceholder') : t('common.optional')}
                      />
                    </div>
                  </>
                ) : (
                  <div className="space-y-2">
                    <Label htmlFor="dav-ca">{t('storages.caCertLabel')}</Label>
                    <Input id="dav-ca" value={form.caCert} onChange={(e) => set('caCert', e.target.value)} placeholder="/etc/gitol/ca.pem" autoComplete="off" spellCheck={false} className="font-mono" />
                    <p className="text-xs leading-relaxed text-muted-foreground">{t('storages.caCertHint')}</p>
                  </div>
                )}
                {form.coordination === 'single-writer' && (
                  <p className="flex items-start gap-2 rounded-lg border border-signal/35 bg-signal/10 px-3 py-2 text-xs leading-relaxed sm:col-span-2">
                    <AlertTriangle className="mt-0.5 size-3.5 shrink-0 text-[hsl(var(--signal))]" />
                    {t('storages.singleWriterWarn')}
                  </p>
                )}
              </div>
            )}
          </div>

          <ProbeReport result={report} loading={testing} />

          <div className="flex flex-wrap items-center gap-2">
            <Button type="button" variant="outline" onClick={() => void runTest()} disabled={busy}>
              {testing ? <Loader2 className="size-4 animate-spin" /> : <Plug className="size-4" />}
              {testing ? t('storages.testing') : t('storages.testConnection')}
            </Button>
            <span className="text-xs text-muted-foreground">{t('storages.portableHint')}</span>
          </div>

          {(error || saveMutation.isError) && (
            <Alert variant="destructive">
              <AlertDescription>
                {error || errorMessage(saveMutation.error)}
                {saveMutation.isError && errorMessage(saveMutation.error) === t('errors.storage_not_writable') && (
                  <span className="mt-1 block text-xs opacity-90">{t('storages.limitedWarn')}</span>
                )}
              </AlertDescription>
            </Alert>
          )}

          <DialogFooter className="gap-2 border-t border-border pt-4">
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)} disabled={busy}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" disabled={busy}>
              {busy ? <Loader2 className="size-4 animate-spin" /> : <Check className="size-4" />}
              {saveMutation.isPending ? t('common.saving') : editing ? t('common.save') : t('storages.save')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function DeleteStorageDialog({ target, onClose }: { target: StorageView | null; onClose: () => void }) {
  const { t } = useI18n()
  const errorMessage = useErrorMessage()
  const qc = useQueryClient()
  const mutation = useMutation({
    mutationFn: (id: string) => deleteStorage(id),
    onSuccess: () => {
      toast.success(t('storages.deleted'))
      void qc.invalidateQueries({ queryKey: ['storages'] })
      void qc.invalidateQueries({ queryKey: ['system'] })
      onClose()
    },
  })
  return (
    <Dialog open={!!target} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{t('storages.deleteTitle', { id: target?.id ?? '' })}</DialogTitle>
          <DialogDescription>{t('storages.deleteDesc')}</DialogDescription>
        </DialogHeader>
        {mutation.isError && (
          <Alert variant="destructive">
            <AlertDescription>{errorMessage(mutation.error)}</AlertDescription>
          </Alert>
        )}
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={mutation.isPending}>{t('common.cancel')}</Button>
          <Button variant="destructive" disabled={!target || mutation.isPending} onClick={() => target && mutation.mutate(target.id)}>
            <Trash2 className="size-4" />
            {mutation.isPending ? t('common.deleting') : t('storages.delete')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function StorageCard({
  storage,
  onEdit,
  onDelete,
}: {
  storage: StorageView
  onEdit: (s: StorageView) => void
  onDelete: (s: StorageView) => void
}) {
  const { t, lang } = useI18n()
  const errorMessage = useErrorMessage()
  const qc = useQueryClient()
  const [report, setReport] = React.useState<ProbeHTTPResponse | null>(null)
  const Icon = storage.type === 'webdav' ? Cloud : HardDrive
  const badge = probeBadge(t, storage)
  const p = storage.probe

  const refreshMutation = useMutation({
    mutationFn: () => refreshStorage(storage.id),
    onSuccess: (updated) => {
      qc.setQueryData(['storages'], (old: { items: StorageView[] } | undefined) => {
        if (!old) return old
        return { items: old.items.map((s) => (s.id === updated.id ? { ...updated, repo_count: s.repo_count } : s)) }
      })
      void qc.invalidateQueries({ queryKey: ['storages'] })
      toast.success(t('storages.refreshed'))
    },
    onError: (err) => toast.error(errorMessage(err)),
  })
  const testMutation = useMutation({
    mutationFn: () => testStorageSaved(storage.id),
    onSuccess: (res) => {
      setReport(res)
      void qc.invalidateQueries({ queryKey: ['storages'] })
    },
    onError: (err) => toast.error(errorMessage(err)),
  })

  const loading = refreshMutation.isPending || testMutation.isPending

  return (
    <div className="rounded-2xl border border-border bg-card p-4 shadow-card sm:p-5">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="flex min-w-0 items-start gap-3.5">
          <span className="grid size-11 shrink-0 place-items-center rounded-xl border border-border bg-muted text-foreground/85">
            <Icon className="size-5" />
          </span>
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="min-w-0 break-words font-display text-base font-semibold">{storage.description || storage.id}</h3>
              <Badge variant="outline" className="font-mono">{storage.id}</Badge>
              <Badge variant="outline" className="uppercase">{storage.type}</Badge>
              <Badge variant={badge.variant}>{badge.label}</Badge>
            </div>
            <p className="mt-1.5 break-all font-mono text-xs text-muted-foreground">
              {storage.type === 's3'
                ? `${String(storage.config.endpoint ?? '')} · ${String(storage.config.bucket ?? '')}${storage.config.prefix ? '/' + String(storage.config.prefix) : ''}`
                : String(storage.config.url ?? '')}
            </p>
            <p className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
              <span>{t('storages.repoCount', { count: storage.repo_count ?? 0 })}</span>
              <span>{t('storages.configuredAs', { mode: storage.coordination === 'single-writer' ? t('storages.coordinationSingle') : t('storages.coordinationAuto') })}</span>
            </p>
          </div>
        </div>
        <div className="flex shrink-0 flex-wrap items-center gap-1.5">
          <Button variant="outline" size="sm" onClick={() => refreshMutation.mutate()} disabled={loading} aria-label={t('storages.refresh')} title={t('storages.refresh')}>
            <RefreshCw className={cn('size-3.5', refreshMutation.isPending && 'animate-spin')} />
            <span className="hidden xl:inline">{t('storages.refresh')}</span>
          </Button>
          <Button variant="outline" size="sm" onClick={() => testMutation.mutate()} disabled={loading}>
            {testMutation.isPending ? <Loader2 className="size-3.5 animate-spin" /> : <Plug className="size-3.5" />}
            <span className="hidden sm:inline">{t('storages.testConnection')}</span>
          </Button>
          <Button variant="ghost" size="icon-sm" onClick={() => onEdit(storage)} aria-label={t('storages.edit')} title={t('storages.edit')}>
            <Pencil className="size-4" />
          </Button>
          <Button variant="ghost" size="icon-sm" onClick={() => onDelete(storage)} aria-label={t('storages.delete')} title={t('storages.delete')} className="text-muted-foreground hover:text-destructive">
            <Trash2 className="size-4" />
          </Button>
        </div>
      </div>

      <div className="mt-4 flex flex-col gap-3 border-t border-border pt-3.5">
        {p.capabilities && (
          <div className="flex flex-wrap gap-1.5">
            {capKeys.map((key) => {
              const ok = p.capabilities?.[key] ?? false
              return (
                <span
                  key={key}
                  className={cn(
                    'inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] font-medium',
                    ok ? 'border-primary/30 bg-primary/[0.07] text-foreground' : 'border-border bg-muted/40 text-muted-foreground/70 line-through',
                  )}
                >
                  {ok ? <Check className="size-3 text-primary" /> : <X className="size-3" />}
                  {t(`storages.cap.${key}`)}
                </span>
              )
            })}
          </div>
        )}
        {p.state === 'unverified' && <p className="text-xs text-muted-foreground">{t('storages.probeUnverified')}</p>}
        {p.state === 'unreachable' && (
          <Alert variant="destructive">
            <ShieldAlert />
            <AlertDescription>
              <p className="font-medium">{t('storages.probeUnreachable')}</p>
              {p.error && <p className="mt-0.5 break-words font-mono text-[11px]">{p.error}</p>}
            </AlertDescription>
          </Alert>
        )}
        {p.warnings && p.warnings.length > 0 && (
          <ul className="space-y-1 rounded-lg border border-signal/30 bg-signal/[0.07] px-3 py-2">
            {p.warnings.map((w, i) => (
              <li key={i} className="flex items-start gap-2 break-words text-xs leading-relaxed">
                <AlertTriangle className="mt-0.5 size-3.5 shrink-0 text-[hsl(var(--signal))]" />
                {w}
              </li>
            ))}
          </ul>
        )}
        {storage.coordination === 'single-writer' && (
          <p className="flex items-start gap-2 text-xs leading-relaxed text-muted-foreground">
            <AlertTriangle className="mt-0.5 size-3.5 shrink-0 text-[hsl(var(--signal))]" />
            {t('storages.singleWriterWarn')}
          </p>
        )}
        {p.probed_at && <p className="text-[11px] text-muted-foreground/80">{t('storages.probeVerified')} · {new Date(p.probed_at).toLocaleString(lang === 'zh-CN' ? 'zh-CN' : 'en')}</p>}
        <ProbeReport result={report} />
      </div>
    </div>
  )
}

export function StoragesPage() {
  const { t } = useI18n()
  const errorMessage = useErrorMessage()
  const query = useQuery({ queryKey: ['storages'], queryFn: listStorages })
  const [dialogOpen, setDialogOpen] = React.useState(false)
  const [editing, setEditing] = React.useState<StorageView | null>(null)
  const [deleteTarget, setDeleteTarget] = React.useState<StorageView | null>(null)

  const items = query.data?.items ?? []

  return (
    <div>
      <PageHeader
        title={t('storages.title')}
        subtitle={t('storages.subtitle')}
        actions={
          <>
            <Button variant="outline" size="icon" onClick={() => void query.refetch()} aria-label={t('common.refresh')} title={t('common.refresh')}>
              <RefreshCw className={cn('size-4', query.isFetching && 'animate-spin')} />
            </Button>
            <Button
              onClick={() => {
                setEditing(null)
                setDialogOpen(true)
              }}
            >
              <Plus className="size-4" />
              {t('storages.add')}
            </Button>
          </>
        }
      />

      {query.isLoading ? (
        <div className="space-y-3">{[0, 1].map((i) => <Skeleton key={i} className="h-40 rounded-2xl" />)}</div>
      ) : query.isError ? (
        <Alert variant="destructive">
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
            <span>{errorMessage(query.error)}</span>
            <Button size="sm" variant="outline" onClick={() => void query.refetch()}>{t('common.retry')}</Button>
          </AlertDescription>
        </Alert>
      ) : items.length === 0 ? (
        <div className="rounded-2xl border border-dashed border-border bg-card/60 px-6 py-14 text-center">
          <span className="mx-auto mb-4 grid size-12 place-items-center rounded-xl border border-primary/20 bg-primary/10 text-primary">
            <Database className="size-5" />
          </span>
          <h2 className="font-display text-lg font-semibold">{t('storages.emptyTitle')}</h2>
          <p className="mx-auto mt-1.5 max-w-md text-sm leading-relaxed text-muted-foreground">{t('storages.emptyBody')}</p>
          <Button
            className="mt-5"
            onClick={() => {
              setEditing(null)
              setDialogOpen(true)
            }}
          >
            <Plus className="size-4" />
            {t('storages.add')}
          </Button>
        </div>
      ) : (
        <div className="space-y-3.5">
          {items.map((s) => (
            <StorageCard
              key={s.id}
              storage={s}
              onEdit={(st) => {
                setEditing(st)
                setDialogOpen(true)
              }}
              onDelete={(st) => setDeleteTarget(st)}
            />
          ))}
        </div>
      )}

      <StorageDialog key={dialogOpen ? `open-${editing?.id ?? 'new'}` : 'closed'} open={dialogOpen} onOpenChange={setDialogOpen} editing={editing} />
      <DeleteStorageDialog target={deleteTarget} onClose={() => setDeleteTarget(null)} />
    </div>
  )
}
