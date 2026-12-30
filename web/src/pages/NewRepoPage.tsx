import * as React from 'react'
import { Link, useNavigate } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, ChevronLeft, Cloud, Database, GitBranch, Plus } from 'lucide-react'
import { toast } from 'sonner'
import { PageHeader } from '@/components/layout/PageHeader'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { Label } from '@/components/ui/label'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { createRepo } from '@/api/repos'
import { listStorages } from '@/api/storages'
import { getSystemStatus } from '@/api/system'
import { useI18n, useErrorMessage } from '@/i18n'
import { cn } from '@/lib/utils'

const nameRe = /^[a-z0-9][a-z0-9._-]{0,99}$/
const branchRe = /^(?!-)[A-Za-z0-9._/-]+$/
const ownerRe = /^[a-z0-9](?:[a-z0-9-]{0,37}[a-z0-9])?$/

export function NewRepoPage() {
  const { t } = useI18n()
  const errorMessage = useErrorMessage()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const storagesQuery = useQuery({ queryKey: ['storages'], queryFn: listStorages })
  const statusQuery = useQuery({ queryKey: ['system'], queryFn: getSystemStatus })
  const storages = React.useMemo(() => storagesQuery.data?.items ?? [], [storagesQuery.data?.items])

  const [selectedStorages, setSelectedStorages] = React.useState<string[]>([])
  const [selectionTouched, setSelectionTouched] = React.useState(false)
  const [ownerInput, setOwner] = React.useState('')
  const [name, setName] = React.useState('')
  const [description, setDescription] = React.useState('')
  const [defaultBranch, setDefaultBranch] = React.useState('main')
  const [objectFormat, setObjectFormat] = React.useState<'sha1' | 'sha256'>('sha1')
  const [error, setError] = React.useState('')
  const owner = ownerInput || statusQuery.data?.default_owner || ''
  const effectiveSelected = !selectionTouched && selectedStorages.length === 0 && storages.length === 1 ? [storages[0].id] : selectedStorages

  const mutation = useMutation({
    mutationFn: createRepo,
    onSuccess: (repo) => {
      toast.success(t('newRepo.created'))
      void queryClient.invalidateQueries({ queryKey: ['repos'] })
      void queryClient.invalidateQueries({ queryKey: ['storages'] })
      navigate(`/repos/${encodeURIComponent(repo.owner)}/${encodeURIComponent(repo.name)}`, { replace: true })
    },
  })

  const toggleStorage = (id: string) => {
    setSelectionTouched(true)
    setSelectedStorages((cur) => {
      const base = !selectionTouched && cur.length === 0 && storages.length === 1 ? [storages[0].id] : cur
      return base.includes(id) ? base.filter((x) => x !== id) : [...base, id]
    })
  }

  function onSubmit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    if (effectiveSelected.length === 0) return setError(t('newRepo.storageRequired'))
    if (!name.trim()) return setError(t('newRepo.nameRequired'))
    if (!nameRe.test(name) || name.includes('..') || name.endsWith('.git')) return setError(t('newRepo.nameHint'))
    if (owner.trim() && !ownerRe.test(owner.trim())) return setError(t('settings.ownerHint'))
    if (!branchRe.test(defaultBranch) || defaultBranch.startsWith('refs/') || defaultBranch.includes('..')) return setError(t('settings.defaultBranchHint'))
    mutation.mutate({ storages: effectiveSelected, owner: owner.trim() || undefined, name, description, default_branch: defaultBranch, object_format: objectFormat })
  }

  return (
    <div className="mx-auto max-w-3xl">
      <Link to="/" className="mb-5 inline-flex items-center gap-1.5 text-sm font-medium text-muted-foreground transition-colors hover:text-foreground">
        <ChevronLeft className="size-4" />
        {t('common.backToRepos')}
      </Link>
      <PageHeader title={t('newRepo.title')} subtitle={t('newRepo.subtitle')} />

      {storagesQuery.isLoading ? null : storages.length === 0 ? (
        <Alert variant="warning">
          <Database />
          <div>
            <AlertTitle>{t('newRepo.noStorageTitle')}</AlertTitle>
            <AlertDescription>
              <p>{t('newRepo.noStorageBody')}</p>
              <Button asChild size="sm" className="mt-4"><Link to="/storages"><Plus className="size-4" />{t('dashboard.addStorage')}</Link></Button>
            </AlertDescription>
          </div>
        </Alert>
      ) : (
        <form onSubmit={onSubmit} className="space-y-7 rounded-[1.75rem] border border-border bg-card p-5 shadow-card sm:p-8">
          <section className="space-y-3">
            <div>
              <Label>{t('newRepo.storageLabel')}</Label>
              <p className="mt-1 text-xs leading-relaxed text-muted-foreground">{t('newRepo.multiStorageHint')}</p>
            </div>
            <div className="grid gap-2.5 sm:grid-cols-2">
              {storages.map((s) => {
                const active = effectiveSelected.includes(s.id)
                return (
                  <button
                    key={s.id}
                    type="button"
                    onClick={() => toggleStorage(s.id)}
                    aria-pressed={active}
                    className={cn(
                      'flex items-start gap-3 rounded-2xl border px-4 py-3.5 text-left transition-all',
                      active ? 'border-foreground bg-muted/50 shadow-sm' : 'border-border bg-background hover:border-muted-foreground/50',
                    )}
                  >
                    <span className={cn('mt-0.5 grid size-4 shrink-0 place-items-center rounded-md border', active ? 'border-foreground bg-foreground text-background' : 'border-input bg-background')}>
                      {active && <Check className="size-3" />}
                    </span>
                    <span className="min-w-0 flex-1">
                      <span className="flex items-center gap-2 font-display text-sm font-semibold">
                        <Cloud className="size-4 shrink-0 text-muted-foreground" />
                        <span className="truncate">{s.description || s.id}</span>
                      </span>
                      <span className="mt-1 block font-mono text-[11px] text-muted-foreground">{s.id} · {s.type}</span>
                    </span>
                  </button>
                )
              })}
            </div>
            <p className="text-xs text-muted-foreground">{t('newRepo.storageHint')}</p>
          </section>

          <div className="grid gap-5 md:grid-cols-2">
            <div className="min-w-0 space-y-2">
              <Label htmlFor="repo-owner">{t('newRepo.ownerLabel')}</Label>
              <Input id="repo-owner" value={owner} onChange={(e) => setOwner(e.target.value)} placeholder={statusQuery.data?.default_owner || 'admin'} autoComplete="off" spellCheck={false} className="font-mono" />
              <p className="text-xs leading-relaxed text-muted-foreground">{t('newRepo.ownerHint')}</p>
            </div>
            <div className="min-w-0 space-y-2">
              <Label htmlFor="repo-name">{t('newRepo.nameLabel')}</Label>
              <Input id="repo-name" value={name} onChange={(e) => setName(e.target.value)} placeholder={t('newRepo.namePlaceholder')} autoComplete="off" spellCheck={false} className="font-mono" required />
              <p className="text-xs leading-relaxed text-muted-foreground">{t('newRepo.nameHint')}</p>
            </div>
            <div className="min-w-0 space-y-2">
              <Label htmlFor="repo-branch">{t('newRepo.defaultBranchLabel')}</Label>
              <div className="relative">
                <GitBranch className="pointer-events-none absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
                <Input id="repo-branch" value={defaultBranch} onChange={(e) => setDefaultBranch(e.target.value)} className="pl-9 font-mono" autoComplete="off" spellCheck={false} />
              </div>
              <p className="text-xs leading-relaxed text-muted-foreground">{t('newRepo.defaultBranchHint')}</p>
            </div>
            <div className="min-w-0 space-y-2">
              <Label>{t('settings.cloneTitle')}</Label>
              <div className="flex h-10 items-center rounded-full border border-border bg-muted/40 px-4 font-mono text-xs text-muted-foreground">
                /{owner.trim() || statusQuery.data?.default_owner || 'owner'}/{name || 'repo'}.git
              </div>
            </div>

            <div className="min-w-0 space-y-2 md:col-span-2">
              <Label htmlFor="repo-description">{t('newRepo.descriptionLabel')}</Label>
              <Textarea id="repo-description" value={description} onChange={(e) => setDescription(e.target.value)} placeholder={t('newRepo.descriptionPlaceholder')} rows={3} maxLength={500} />
            </div>

            <fieldset className="min-w-0 space-y-2.5 md:col-span-2">
              <legend className="text-sm font-semibold leading-none">{t('newRepo.objectFormatLabel')}</legend>
              <div className="grid gap-3 sm:grid-cols-2" role="radiogroup" aria-label={t('newRepo.objectFormatLabel')}>
                {(['sha1', 'sha256'] as const).map((fmt) => {
                  const active = objectFormat === fmt
                  return (
                    <button
                      key={fmt}
                      type="button"
                      role="radio"
                      aria-checked={active}
                      onClick={() => setObjectFormat(fmt)}
                      className={cn(
                        'rounded-2xl border px-4 py-3 text-left transition-all',
                        active ? 'border-foreground bg-muted/40 shadow-sm' : 'border-border bg-background hover:border-muted-foreground/50',
                      )}
                    >
                      <span className="flex items-center gap-2 font-display text-sm font-semibold">
                        <span className={cn('grid size-4 place-items-center rounded-full border', active ? 'border-foreground' : 'border-input')}>
                          {active && <span className="size-2 rounded-full bg-foreground" />}
                        </span>
                        {fmt === 'sha1' ? t('newRepo.sha1Label') : t('newRepo.sha256Label')}
                      </span>
                      <span className="mt-1.5 block text-xs leading-relaxed text-muted-foreground">{fmt === 'sha1' ? t('newRepo.sha1Hint') : t('newRepo.sha256Hint')}</span>
                    </button>
                  )
                })}
              </div>
            </fieldset>
          </div>

          {(error || mutation.isError) && (
            <Alert variant="destructive">
              <AlertDescription>{error || errorMessage(mutation.error)}</AlertDescription>
            </Alert>
          )}
          <div className="flex flex-col-reverse gap-2 border-t border-border pt-5 sm:flex-row sm:justify-end">
            <Button type="button" variant="outline" asChild><Link to="/">{t('common.cancel')}</Link></Button>
            <Button type="submit" disabled={mutation.isPending}>
              <Plus className="size-4" />
              {mutation.isPending ? t('common.creating') : t('newRepo.submit')}
            </Button>
          </div>
        </form>
      )}
    </div>
  )
}
