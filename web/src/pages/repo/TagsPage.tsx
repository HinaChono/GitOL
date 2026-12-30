import * as React from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { AlertCircle, RefreshCw, Tag, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Badge } from '@/components/ui/badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { deleteTag, getTags } from '@/api/repos'
import { useRepoContext } from './RepoLayout'
import { useI18n, useErrorMessage } from '@/i18n'
import { shortDate } from '@/lib/utils'

export function TagsPage() {
  const { t, lang } = useI18n()
  const errorMessage = useErrorMessage()
  const { k } = useRepoContext()
  const qc = useQueryClient()
  const [target, setTarget] = React.useState<string | null>(null)
  const query = useQuery({ queryKey: ['tags', k.owner, k.repo], queryFn: () => getTags(k) })
  const mutation = useMutation({
    mutationFn: (name: string) => deleteTag(k, name),
    onSuccess: (updated) => {
      toast.success(t('tags.deleted'))
      qc.setQueryData(['repo', k.owner, k.repo], updated)
      void qc.invalidateQueries({ queryKey: ['tags', k.owner, k.repo] })
      void qc.invalidateQueries({ queryKey: ['snapshots', k.owner, k.repo] })
      setTarget(null)
    },
    onError: (err) => toast.error(errorMessage(err)),
  })
  const tags = query.data?.items ?? []
  const commitLink = (targetSha: string) => (targetSha ? `/repos/${k.owner}/${k.repo}/commits/${targetSha}` : undefined)

  return (
    <div className="min-w-0">
      <div className="mb-5 flex flex-col gap-3 sm:flex-row sm:items-end sm:justify-between">
        <div>
          <h2 className="font-display text-xl font-semibold tracking-tight">{t('tags.title')}</h2>
          <p className="mt-1 max-w-2xl text-sm text-muted-foreground">{t('tags.subtitle')}</p>
        </div>
        <Button variant="outline" size="sm" onClick={() => void query.refetch()}>
          <RefreshCw className={`size-4 ${query.isFetching ? 'animate-spin' : ''}`} />
          {t('common.refresh')}
        </Button>
      </div>

      {query.isLoading ? (
        <div className="space-y-2">{[0, 1].map((i) => <Skeleton key={i} className="h-14 rounded-lg" />)}</div>
      ) : query.isError ? (
        <Alert variant="destructive">
          <AlertCircle />
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
            <span>{errorMessage(query.error)}</span>
            <Button size="sm" variant="outline" onClick={() => void query.refetch()}>{t('common.retry')}</Button>
          </AlertDescription>
        </Alert>
      ) : tags.length === 0 ? (
        <div className="rounded-xl border border-dashed border-border bg-card/50 px-6 py-12 text-center text-sm text-muted-foreground">{t('tags.empty')}</div>
      ) : (
        <>
          <div className="hidden overflow-hidden rounded-xl border border-border bg-card shadow-sm md:block">
            <Table>
              <TableHeader>
                <TableRow className="bg-muted/40 hover:bg-muted/40">
                  <TableHead>{t('repo.tabTags')}</TableHead>
                  <TableHead className="w-[190px]">{t('tags.target')}</TableHead>
                  <TableHead className="w-[150px]">{t('common.updatedAt')}</TableHead>
                  <TableHead className="w-[90px] text-right">{t('common.actions')}</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {tags.map((tag) => {
                  const cl = commitLink(tag.commit)
                  return (
                    <TableRow key={tag.ref}>
                      <TableCell className="min-w-0">
                        <div className="flex min-w-0 flex-wrap items-center gap-2">
                          <Tag className="size-4 shrink-0 text-[hsl(var(--signal))]" />
                          <span className="break-all font-mono text-sm font-semibold">{tag.name}</span>
                          <Badge variant={tag.annotated ? 'signal' : 'outline'}>{tag.annotated ? t('tags.annotated') : t('tags.lightweight')}</Badge>
                        </div>
                        {tag.subject && <p className="mt-1 line-clamp-1 text-xs text-muted-foreground">{tag.subject}</p>}
                      </TableCell>
                      <TableCell>
                        {tag.commit && (cl ? <Link to={cl} className="font-mono text-xs text-primary hover:underline">{tag.commit.slice(0, 10)}</Link> : <span className="font-mono text-xs text-muted-foreground">{tag.commit.slice(0, 10)}</span>)}
                      </TableCell>
                      <TableCell className="whitespace-nowrap text-xs text-muted-foreground">{tag.date ? shortDate(tag.date, lang) : '—'}</TableCell>
                      <TableCell className="text-right">
                        <Button variant="ghost" size="icon-sm" onClick={() => setTarget(tag.name)} aria-label={t('tags.delete')} title={t('tags.delete')} className="text-muted-foreground hover:text-destructive">
                          <Trash2 className="size-4" />
                        </Button>
                      </TableCell>
                    </TableRow>
                  )
                })}
              </TableBody>
            </Table>
          </div>
          <div className="space-y-2.5 md:hidden">
            {tags.map((tag) => (
              <div key={tag.ref} className="rounded-xl border border-border bg-card p-3.5 shadow-sm">
                <div className="flex items-start gap-2">
                  <Tag className="mt-0.5 size-4 shrink-0 text-[hsl(var(--signal))]" />
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="break-all font-mono text-sm font-semibold">{tag.name}</span>
                      <Badge variant={tag.annotated ? 'signal' : 'outline'}>{tag.annotated ? t('tags.annotated') : t('tags.lightweight')}</Badge>
                    </div>
                    {tag.subject && <p className="mt-1 line-clamp-2 text-xs text-muted-foreground">{tag.subject}</p>}
                    <p className="mt-1.5 flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
                      {tag.commit && <span className="font-mono">{tag.commit.slice(0, 10)}</span>}
                      {tag.date && <span>{shortDate(tag.date, lang)}</span>}
                    </p>
                  </div>
                  <Button variant="ghost" size="icon-sm" onClick={() => setTarget(tag.name)} aria-label={t('tags.delete')} className="text-muted-foreground hover:text-destructive">
                    <Trash2 className="size-4" />
                  </Button>
                </div>
              </div>
            ))}
          </div>
        </>
      )}

      <Dialog open={!!target} onOpenChange={(open) => !open && setTarget(null)}>
        <DialogContent className="max-w-md">
          <DialogHeader>
            <DialogTitle>{t('tags.deleteTitle', { name: target ?? '' })}</DialogTitle>
            <DialogDescription>{t('tags.deleteDesc')}</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button variant="outline" onClick={() => setTarget(null)} disabled={mutation.isPending}>{t('common.cancel')}</Button>
            <Button variant="destructive" disabled={mutation.isPending || !target} onClick={() => target && mutation.mutate(target)}>
              <Trash2 className="size-4" />
              {mutation.isPending ? t('common.deleting') : t('tags.delete')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  )
}
