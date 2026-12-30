import * as React from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertCircle, ChevronRight, GitBranch, RefreshCw, ShieldCheck, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { deleteBranch, getBranches } from '@/api/repos'
import { useRepoContext } from './RepoLayout'
import { useI18n, useErrorMessage } from '@/i18n'
import { shortDate } from '@/lib/utils'

export function BranchesPage() {
  const { t, lang } = useI18n()
  const errorMessage = useErrorMessage()
  const { repo, k } = useRepoContext()
  const qc = useQueryClient()
  const [target, setTarget] = React.useState<string | null>(null)
  const query = useQuery({ queryKey: ['branches', k.owner, k.repo], queryFn: () => getBranches(k) })

  const mutation = useMutation({
    mutationFn: (name: string) => deleteBranch(k, name),
    onSuccess: (updated, name) => {
      toast.success(t('branches.deleted'))
      qc.setQueryData(['repo', k.owner, k.repo], updated)
      void qc.invalidateQueries({ queryKey: ['branches', k.owner, k.repo] })
      void qc.invalidateQueries({ queryKey: ['snapshots', k.owner, k.repo] })
      void qc.invalidateQueries({ queryKey: ['tree', `${k.owner}/${k.repo}`] })
      void qc.invalidateQueries({ queryKey: ['commits', `${k.owner}/${k.repo}`] })
      setTarget(null)
      void name
    },
    onError: (err) => toast.error(errorMessage(err)),
  })

  const branches = query.data?.items ?? []
  const codeLink = (refName: string) => `/repos/${k.owner}/${k.repo}?${refName !== repo.default_branch ? `ref=${encodeURIComponent(refName)}` : ''}`

  return (
    <div className="min-w-0">
      <div className="mb-5 flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <div>
          <h2 className="font-display text-xl font-semibold tracking-tight">{t('branches.title')}</h2>
          <p className="mt-1 max-w-2xl text-sm text-muted-foreground">{t('branches.subtitle')}</p>
        </div>
        <Button variant="outline" size="sm" onClick={() => void query.refetch()}>
          <RefreshCw className={`size-4 ${query.isFetching ? 'animate-spin' : ''}`} />
          {t('common.refresh')}
        </Button>
      </div>

      {query.isLoading ? (
        <div className="space-y-2">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-14 rounded-lg" />)}</div>
      ) : query.isError ? (
        <Alert variant="destructive">
          <AlertCircle />
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
            <span>{errorMessage(query.error)}</span>
            <Button size="sm" variant="outline" onClick={() => void query.refetch()}>{t('common.retry')}</Button>
          </AlertDescription>
        </Alert>
      ) : branches.length === 0 ? (
        <div className="rounded-xl border border-dashed border-border bg-card/50 px-6 py-12 text-center text-sm text-muted-foreground">{t('branches.empty')}</div>
      ) : (
        <>
          <div className="hidden overflow-hidden rounded-xl border border-border bg-card shadow-sm md:block">
            <Table>
              <TableHeader>
                <TableRow className="bg-muted/40 hover:bg-muted/40">
                  <TableHead>{t('common.branch')}</TableHead>
                  <TableHead className="w-[130px]">{t('branches.commit')}</TableHead>
                  <TableHead className="w-[150px]">{t('branches.updated')}</TableHead>
                  <TableHead className="w-[110px] text-right">{t('common.actions')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {branches.map((b) => (
                  <TableRow key={b.ref}>
                    <TableCell className="min-w-0">
                      <div className="flex min-w-0 items-center gap-2">
                        <GitBranch className={`size-4 shrink-0 ${b.is_default ? 'text-primary' : 'text-muted-foreground'}`} />
                        <Link to={codeLink(b.name)} className="truncate font-mono text-sm font-semibold hover:text-primary">{b.name}</Link>
                        {b.is_default && <Badge variant="success" className="shrink-0 gap-1"><ShieldCheck className="size-3" />{t('branches.default')}</Badge>}
                      </div>
                    </TableCell>
                    <TableCell><span className="font-mono text-xs text-muted-foreground">{b.commit.slice(0, 10)}</span></TableCell>
                    <TableCell className="whitespace-nowrap text-xs text-muted-foreground">{b.date ? shortDate(b.date, lang) : '—'}</TableCell>
                    <TableCell className="text-right">
                      <div className="inline-flex items-center gap-1">
                        <Button variant="ghost" size="icon-sm" asChild><Link to={codeLink(b.name)} aria-label={t('branches.viewCode')}><ChevronRight className="size-4" /></Link></Button>
                        {!b.is_default && (
                          <Button variant="ghost" size="icon-sm" onClick={() => setTarget(b.name)} aria-label={t('branches.delete')} title={t('branches.delete')} className="text-muted-foreground hover:text-destructive">
                            <Trash2 className="size-4" />
                          </Button>
                        )}
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
          <div className="space-y-2.5 md:hidden">
            {branches.map((b) => (
              <div key={b.ref} className="rounded-xl border border-border bg-card p-3.5 shadow-sm">
                <div className="flex items-start gap-2">
                  <GitBranch className={`mt-0.5 size-4 shrink-0 ${b.is_default ? 'text-primary' : 'text-muted-foreground'}`} />
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <Link to={codeLink(b.name)} className="break-all font-mono text-sm font-semibold text-foreground hover:text-primary">{b.name}</Link>
                      {b.is_default && <Badge variant="success" className="gap-1"><ShieldCheck className="size-3" />{t('branches.default')}</Badge>}
                    </div>
                    <p className="mt-1 flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
                      <span className="font-mono">{b.commit.slice(0, 10)}</span>
                      {b.date && <span>{shortDate(b.date, lang)}</span>}
                      {b.subject && <span className="line-clamp-1 w-full">{b.subject}</span>}
                    </p>
                  </div>
                  {!b.is_default && (
                    <Button variant="ghost" size="icon-sm" onClick={() => setTarget(b.name)} aria-label={t('branches.delete')} className="text-muted-foreground hover:text-destructive">
                      <Trash2 className="size-4" />
                    </Button>
                  )}
                </div>
              </div>
            ))}
          </div>
        </>
      )}

      <Dialog open={!!target} onOpenChange={(open) => !open && setTarget(null)}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>{t('branches.deleteTitle', { name: target ?? '' })}</DialogTitle>
            <DialogDescription>{t('branches.deleteDesc')}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setTarget(null)} disabled={mutation.isPending}>{t('common.cancel')}</Button>
            <Button variant="destructive" disabled={mutation.isPending || !target} onClick={() => target && mutation.mutate(target)}>
              <Trash2 className="size-4" />
              {mutation.isPending ? t('common.deleting') : t('branches.delete')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
