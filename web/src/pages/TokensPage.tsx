import * as React from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertCircle, Check, KeyRound, Plus, RefreshCw, ShieldCheck, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import { PageHeader } from '@/components/layout/PageHeader'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Badge } from '@/components/ui/badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import { Checkbox } from '@/components/ui/checkbox'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { CopyButton } from '@/components/common/CopyButton'
import { createToken, listTokens, revokeToken } from '@/api/auth'
import type { TokenView } from '@/api/types'
import { useI18n, useErrorMessage } from '@/i18n'
import { formatDate } from '@/lib/utils'

const scopeOptions = [
  { value: 'repo:read', labelKey: 'tokens.scopeRead' },
  { value: 'repo:write', labelKey: 'tokens.scopeWrite' },
] as const

function GeneratedSecretDialog({ secret, onClose }: { secret: string | null; onClose: () => void }) {
  const { t } = useI18n()
  return (
    <Dialog open={!!secret} onOpenChange={(open) => { if (!open) onClose() }}>
      <DialogContent className="max-w-lg" onEscapeKeyDown={(e) => e.preventDefault()} onPointerDownOutside={(e) => e.preventDefault()}>
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <span className="grid size-8 place-items-center rounded-lg border border-primary/25 bg-primary/10 text-primary">
              <ShieldCheck className="size-4" />
            </span>
            {t('tokens.generatedTitle')}
          </DialogTitle>
          <DialogDescription>{t('tokens.generatedDesc')}</DialogDescription>
        </DialogHeader>
        <div className="space-y-2">
          <Label>{t('tokens.secretOnce')}</Label>
          <div className="flex items-start gap-2 rounded-xl border border-primary/30 bg-primary/[0.05] p-3">
            <code className="min-w-0 flex-1 break-all font-mono text-[13px] leading-relaxed">{secret}</code>
            <CopyButton text={secret ?? ''} iconOnly variant="ghost" className="shrink-0" />
          </div>
        </div>
        <Alert variant="warning">
          <AlertDescription>{t('tokens.generatedDesc')}</AlertDescription>
        </Alert>
        <DialogFooter>
          <Button onClick={onClose}>
            <Check className="size-4" />
            {t('tokens.done')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function CreateTokenDialog({ open, onOpenChange, onCreated }: { open: boolean; onOpenChange: (open: boolean) => void; onCreated: (secret: string) => void }) {
  const { t } = useI18n()
  const errorMessage = useErrorMessage()
  const qc = useQueryClient()
  const [label, setLabel] = React.useState('')
  const [scopes, setScopes] = React.useState<string[]>(['repo:read', 'repo:write'])
  const [error, setError] = React.useState('')

  const mutation = useMutation({
    mutationFn: () => createToken(label.trim(), scopes),
    onSuccess: (res) => {
      void qc.invalidateQueries({ queryKey: ['tokens'] })
      onOpenChange(false)
      onCreated(res.secret)
    },
  })

  function toggleScope(scope: string, checked: boolean) {
    setScopes((prev) => (checked ? Array.from(new Set([...prev, scope])) : prev.filter((s) => s !== scope)))
  }

  function onSubmit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    if (!label.trim()) {
      setError(t('tokens.labelRequired'))
      return
    }
    if (scopes.length === 0) {
      setError(t('tokens.scopesRequired'))
      return
    }
    mutation.mutate()
  }

  return (
    <Dialog open={open} onOpenChange={(next) => { if (!mutation.isPending) onOpenChange(next) }}>
      <DialogContent className="max-w-lg">
        <DialogHeader>
          <DialogTitle>{t('tokens.create')}</DialogTitle>
          <DialogDescription>{t('tokens.scopeHint')}</DialogDescription>
        </DialogHeader>
        <form onSubmit={onSubmit} className="space-y-4">
          <div className="space-y-2">
            <Label htmlFor="token-label">{t('tokens.labelLabel')}</Label>
            <Input
              id="token-label"
              value={label}
              onChange={(e) => setLabel(e.target.value)}
              placeholder={t('tokens.labelPlaceholder')}
              maxLength={80}
              autoComplete="off"
            />
          </div>
          <fieldset className="space-y-2.5">
            <legend className="text-sm font-medium leading-none">{t('tokens.scopesLabel')}</legend>
            {scopeOptions.map((opt) => (
              <label key={opt.value} htmlFor={`scope-${opt.value}`} className="flex min-h-[44px] cursor-pointer items-center gap-3 rounded-lg border border-border bg-background/40 px-3.5 py-2.5 transition-colors hover:border-primary/40">
                <Checkbox
                  id={`scope-${opt.value}`}
                  checked={scopes.includes(opt.value)}
                  onCheckedChange={(checked) => toggleScope(opt.value, checked === true)}
                />
                <span className="min-w-0 flex-1 text-sm">{t(opt.labelKey)}</span>
                <code className="shrink-0 rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground">{opt.value}</code>
              </label>
            ))}
          </fieldset>
          {(error || mutation.isError) && (
            <Alert variant="destructive">
              <AlertDescription>{error || errorMessage(mutation.error)}</AlertDescription>
            </Alert>
          )}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)} disabled={mutation.isPending}>
              {t('common.cancel')}
            </Button>
            <Button type="submit" disabled={mutation.isPending}>
              <Plus className="size-4" />
              {mutation.isPending ? t('common.creating') : t('tokens.create')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}

function RevokeDialog({ target, onClose }: { target: TokenView | null; onClose: () => void }) {
  const { t } = useI18n()
  const errorMessage = useErrorMessage()
  const qc = useQueryClient()
  const mutation = useMutation({
    mutationFn: (id: string) => revokeToken(id),
    onSuccess: () => {
      toast.success(t('tokens.revoked'))
      void qc.invalidateQueries({ queryKey: ['tokens'] })
      onClose()
    },
  })
  return (
    <Dialog open={!!target} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-md">
        <DialogHeader>
          <DialogTitle>{t('tokens.revokeTitle', { label: target?.label ?? '' })}</DialogTitle>
          <DialogDescription>{t('tokens.revokeDesc')}</DialogDescription>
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
            {mutation.isPending ? t('common.deleting') : t('tokens.revoke')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

export function TokensPage() {
  const { t, lang } = useI18n()
  const errorMessage = useErrorMessage()
  const query = useQuery({ queryKey: ['tokens'], queryFn: listTokens })
  const [createOpen, setCreateOpen] = React.useState(false)
  const [secret, setSecret] = React.useState<string | null>(null)
  const [revokeTarget, setRevokeTarget] = React.useState<TokenView | null>(null)
  const tokens = query.data?.items ?? []

  return (
    <div>
      <PageHeader
        title={t('tokens.title')}
        subtitle={t('tokens.subtitle')}
        actions={
          <>
            <Button variant="outline" size="icon" onClick={() => void query.refetch()} aria-label={t('common.refresh')} title={t('common.refresh')}>
              <RefreshCw className={`size-4 ${query.isFetching ? 'animate-spin' : ''}`} />
            </Button>
            <Button onClick={() => setCreateOpen(true)}>
              <Plus className="size-4" />
              {t('tokens.create')}
            </Button>
          </>
        }
      />

      {query.isLoading ? (
        <div className="space-y-2.5">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-[78px] rounded-xl" />)}</div>
      ) : query.isError ? (
        <Alert variant="destructive">
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
            <span>{errorMessage(query.error)}</span>
            <Button size="sm" variant="outline" onClick={() => void query.refetch()}>{t('common.retry')}</Button>
          </AlertDescription>
        </Alert>
      ) : tokens.length === 0 ? (
        <div className="rounded-2xl border border-dashed border-border bg-card/60 px-6 py-14 text-center">
          <span className="mx-auto mb-4 grid size-12 place-items-center rounded-xl border border-primary/20 bg-primary/10 text-primary">
            <KeyRound className="size-5" />
          </span>
          <h2 className="font-display text-lg font-semibold">{t('tokens.empty')}</h2>
          <p className="mx-auto mt-1.5 max-w-md text-sm leading-relaxed text-muted-foreground">{t('tokens.subtitle')}</p>
          <Button className="mt-5" onClick={() => setCreateOpen(true)}>
            <Plus className="size-4" />
            {t('tokens.create')}
          </Button>
        </div>
      ) : (
        <div className="overflow-hidden rounded-xl border border-border bg-card shadow-sm">
          <ul>
            {tokens.map((tok, idx) => (
              <li key={tok.id} className={`flex flex-col gap-3 px-4 py-4 sm:flex-row sm:items-center sm:justify-between sm:px-5 ${idx !== tokens.length - 1 ? 'border-b border-border' : ''}`}>
                <div className="flex min-w-0 items-start gap-3">
                  <span className="mt-0.5 grid size-9 shrink-0 place-items-center rounded-lg border border-border bg-muted text-foreground/80">
                    <KeyRound className="size-4" />
                  </span>
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="break-all font-display text-sm font-semibold">{tok.label}</span>
                      {tok.scopes.map((sc) => (
                        <Badge key={sc} variant={sc === 'repo:write' ? 'success' : 'secondary'} className="font-mono text-[10px]">{sc}</Badge>
                      ))}
                    </div>
                    <p className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-muted-foreground">
                      <span>{t('tokens.createdAtLabel', { date: formatDate(tok.created_at, lang) })}</span>
                      <span>{t('tokens.lastUsed')}: {tok.last_used_at ? formatDate(tok.last_used_at, lang) : t('tokens.neverUsed')}</span>
                    </p>
                  </div>
                </div>
                <Button variant="outline" size="sm" className="shrink-0 self-start text-destructive hover:bg-destructive/10 hover:text-destructive sm:self-auto" onClick={() => setRevokeTarget(tok)}>
                  <Trash2 className="size-3.5" />
                  {t('tokens.revoke')}
                </Button>
              </li>
            ))}
          </ul>
        </div>
      )}

      <div className="mt-5 flex items-start gap-2.5 rounded-xl border border-border bg-card/60 px-4 py-3 text-xs leading-relaxed text-muted-foreground">
        <AlertCircle className="mt-0.5 size-4 shrink-0 text-signal" />
        <span>{t('tokens.scopeHint')}</span>
      </div>

      <CreateTokenDialog key={createOpen ? 'open' : 'closed'} open={createOpen} onOpenChange={setCreateOpen} onCreated={(s) => setSecret(s)} />
      <GeneratedSecretDialog secret={secret} onClose={() => setSecret(null)} />
      <RevokeDialog target={revokeTarget} onClose={() => setRevokeTarget(null)} />
    </div>
  )
}
