import * as React from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { AlertCircle, Archive, ChevronRight, Code2, Download, Eye, File, FileArchive, FileText, Folder, History, ListTree } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Skeleton } from '@/components/ui/skeleton'
import { Sheet, SheetContent, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { ApiError, apiDownload } from '@/api/client'
import { archiveURL, getBlob, getTree, rawURL } from '@/api/repos'
import type { TreeEntry } from '@/api/types'
import { CopyButton } from '@/components/common/CopyButton'
import { CodeBlock } from '@/components/repo/CodeBlock'
import { FileTree } from '@/components/repo/FileTree'
import { Markdown } from '@/components/repo/Markdown'
import { EmptyRepoGuide } from '@/components/repo/EmptyRepoGuide'
import { RefSelect } from '@/components/repo/RefSelect'
import { useRepoContext } from './RepoLayout'
import { useI18n, useErrorMessage } from '@/i18n'
import { basenameRepoPath, dirnameRepoPath, guessLanguage, splitRepoPath } from '@/lib/paths'
import { formatBytes } from '@/lib/utils'

function isNotDirectoryError(err: unknown): boolean {
  return err instanceof ApiError && err.code === 'not_a_directory'
}

function isNotFoundError(err: unknown): boolean {
  return err instanceof ApiError && (err.code === 'not_found' || err.status === 404)
}

function isMarkdownPath(p: string): boolean {
  return /\.(md|markdown|mdx)$/i.test(p) || /^readme(\.|$)/i.test(basenameRepoPath(p))
}

function sortEntries(entries: TreeEntry[]): TreeEntry[] {
  return [...entries].sort((a, b) => {
    const da = a.type === 'dir'
    const db = b.type === 'dir'
    if (da !== db) return da ? -1 : 1
    const na = a.name.toLowerCase()
    const nb = b.name.toLowerCase()
    if (na !== nb) return na < nb ? -1 : 1
    return a.name < b.name ? -1 : a.name > b.name ? 1 : 0
  })
}

function repoRoute(k: ReturnType<typeof useRepoContext>['k'], refName: string, path: string, suffix = '') {
  const q = new URLSearchParams()
  if (refName) q.set('ref', refName)
  if (path) q.set('path', path)
  const qs = q.toString()
  return `/repos/${encodeURIComponent(k.owner)}/${encodeURIComponent(k.repo)}${suffix}${qs ? `?${qs}` : ''}`
}

function Breadcrumbs({ k, refName, path, kind }: { k: ReturnType<typeof useRepoContext>['k']; refName: string; path: string; kind: 'dir' | 'file' }) {
  const parts = splitRepoPath(path)
  const dirParts = kind === 'file' ? parts.slice(0, -1) : parts
  const makeLink = (target: string) => repoRoute(k, refName, target)
  const currentName = kind === 'file' ? parts[parts.length - 1] : undefined
  return (
    <nav className="flex min-w-0 flex-wrap items-center gap-0.5 text-sm" aria-label="Breadcrumb">
      <Link to={makeLink('')} className="rounded-md px-1.5 py-0.5 font-medium hover:bg-muted">
        {k.repo}
      </Link>
      {dirParts.map((seg, i) => {
        const target = dirParts.slice(0, i + 1).join('/')
        return (
          <React.Fragment key={target}>
            <ChevronRight className="size-3.5 shrink-0 text-muted-foreground" />
            <Link to={makeLink(target)} className="max-w-[180px] truncate rounded-md px-1.5 py-0.5 font-mono text-[13px] text-muted-foreground hover:bg-muted hover:text-foreground">
              {seg}
            </Link>
          </React.Fragment>
        )
      })}
      {currentName && (
        <>
          <ChevronRight className="size-3.5 shrink-0 text-muted-foreground" />
          <span className="break-all px-1.5 py-0.5 font-mono text-[13px] font-semibold">{currentName}</span>
        </>
      )}
    </nav>
  )
}

function ViewToggle({ view, onChange }: { view: 'preview' | 'code'; onChange: (v: 'preview' | 'code') => void }) {
  const { t } = useI18n()
  return (
    <div className="inline-flex items-center rounded-full border border-border bg-muted/50 p-0.5" role="tablist" aria-label={t('repo.viewMode')}>
      {(['preview', 'code'] as const).map((mode) => (
        <button
          key={mode}
          type="button"
          role="tab"
          aria-selected={view === mode}
          onClick={() => onChange(mode)}
          className={
            view === mode
              ? 'inline-flex h-7 items-center gap-1.5 rounded-full bg-background px-3 text-xs font-semibold text-foreground shadow-sm ring-1 ring-border/60'
              : 'inline-flex h-7 items-center gap-1.5 rounded-full px-3 text-xs font-medium text-muted-foreground hover:text-foreground'
          }
        >
          {mode === 'preview' ? <Eye className="size-3.5" /> : <Code2 className="size-3.5" />}
          {mode === 'preview' ? t('repo.preview') : t('repo.code')}
        </button>
      ))}
    </div>
  )
}

function DirectoryView({ k, refName, path, onNavigate, setRef }: {
  k: ReturnType<typeof useRepoContext>['k']
  refName: string
  path: string
  onNavigate: (path: string) => void
  setRef: (ref: string) => void
}) {
  const { t } = useI18n()
  const errorMessage = useErrorMessage()
  const [treeOpen, setTreeOpen] = React.useState(false)
  const [readmeViewState, setReadmeViewState] = React.useState<{ path: string; view: 'preview' | 'code' }>({ path: '', view: 'preview' })
  const storageKey = `${k.owner}/${k.repo}`
  const treeQuery = useQuery({
    queryKey: ['tree', storageKey, k.owner, k.repo, refName, path],
    queryFn: ({ signal }) => getTree(k, refName, path, signal),
  })
  const readmePath = treeQuery.data?.readme?.path ?? ''
  const readmeView = readmeViewState.path === readmePath ? readmeViewState.view : 'preview'
  const setReadmeView = (view: 'preview' | 'code') => setReadmeViewState({ path: readmePath, view })
  const readmeQuery = useQuery({
    queryKey: ['blob', storageKey, k.owner, k.repo, refName, readmePath],
    queryFn: ({ signal }) => getBlob(k, refName, readmePath, signal),
    enabled: !!readmePath,
  })

  if (treeQuery.isLoading) {
    return (
      <div className="space-y-3">
        <Skeleton className="h-10 w-64 rounded-full" />
        <Skeleton className="h-64 rounded-2xl" />
      </div>
    )
  }
  if (treeQuery.isError) {
    return (
      <Alert variant="destructive">
        <AlertCircle />
        <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
          <span>{isNotFoundError(treeQuery.error) ? t('repo.refNotFound') : t('repo.treeLoadFailed')}: {errorMessage(treeQuery.error)}</span>
          <Button size="sm" variant="outline" onClick={() => void treeQuery.refetch()}>{t('common.retry')}</Button>
        </AlertDescription>
      </Alert>
    )
  }
  const data = treeQuery.data!
  const entries = sortEntries(data.entries)
  const navigate = (target: string) => {
    setTreeOpen(false)
    onNavigate(target)
  }

  return (
    <div className="space-y-5">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <RefSelect repoKey={k} value={refName} onChange={setRef} className="h-9 w-[170px] rounded-full max-w-full" />
          <Breadcrumbs k={k} refName={refName} path={path} kind="dir" />
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Sheet open={treeOpen} onOpenChange={setTreeOpen}>
            <SheetTrigger asChild>
              <Button variant="outline" size="sm" className="lg:hidden">
                <ListTree className="size-4" />
                {t('repo.browseFiles')}
              </Button>
            </SheetTrigger>
            <SheetContent side="left" className="bg-card text-card-foreground">
              <SheetTitle className="sr-only">{t('repo.files')}</SheetTitle>
              <div className="px-3 pb-4 pt-14">
                <FileTree repoKey={k} refName={refName} storageKey={storageKey} currentPath={path} onNavigate={navigate} />
              </div>
            </SheetContent>
          </Sheet>
          <Button variant="outline" size="sm" asChild>
            <a href={archiveURL(k, refName, 'zip')}>
              <Archive className="size-4" />
              {t('repo.downloadZip')}
            </a>
          </Button>
          <Button variant="outline" size="sm" asChild>
            <a href={archiveURL(k, refName, 'tar.gz')}>
              <Download className="size-4" />
              <span className="hidden sm:inline">{t('repo.downloadTar')}</span>
              <span className="sm:hidden">tar.gz</span>
            </a>
          </Button>
        </div>
      </div>

      <div className="overflow-hidden rounded-2xl border border-border bg-card shadow-card">
        <div className="flex flex-col gap-2 border-b border-border bg-muted/30 px-4 py-3 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex min-w-0 items-center gap-2.5 text-sm">
            <span className="grid size-7 shrink-0 place-items-center rounded-full border border-border bg-background font-display text-[10px] font-bold uppercase">
              {(data.commit?.author_name ?? '?').slice(0, 1)}
            </span>
            <span className="truncate font-semibold">{data.commit?.author_name ?? '—'}</span>
            <span className="truncate text-muted-foreground">{data.commit?.subject ?? ''}</span>
          </div>
          {data.commit && (
            <Link to={`/repos/${k.owner}/${k.repo}/commits/${data.commit.sha}`} className="inline-flex shrink-0 items-center gap-1 font-mono text-xs text-muted-foreground hover:text-foreground">
              {data.commit.short_sha}
              <ChevronRight className="size-3.5" />
            </Link>
          )}
        </div>
        <Table>
          <TableHeader>
            <TableRow className="hover:bg-transparent">
              <TableHead className="text-xs font-medium text-muted-foreground">{t('repo.colName')}</TableHead>
              <TableHead className="w-[120px] text-right text-xs font-medium text-muted-foreground">{t('repo.colSize')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {path && (
              <TableRow>
                <TableCell colSpan={2} className="py-2">
                  <button type="button" onClick={() => navigate(dirnameRepoPath(path))} className="inline-flex items-center gap-2 text-sm font-medium text-muted-foreground hover:text-foreground">
                    <Folder className="size-4" />
                    ..
                  </button>
                </TableCell>
              </TableRow>
            )}
            {entries.length === 0 && (
              <TableRow>
                <TableCell colSpan={2} className="py-10 text-center text-sm text-muted-foreground">{t('repo.emptyDir')}</TableCell>
              </TableRow>
            )}
            {entries.map((entry: TreeEntry) => {
              const isDir = entry.type === 'dir'
              return (
                <TableRow key={entry.path} className="group">
                  <TableCell className="min-w-0 py-2.5">
                    <button type="button" onClick={() => navigate(entry.path)} className="flex min-w-0 max-w-full items-center gap-2.5 text-left text-sm hover:text-foreground">
                      {isDir ? <Folder className="size-4 shrink-0 text-muted-foreground" /> : <File className="size-4 shrink-0 text-muted-foreground" />}
                      <span className="truncate font-medium group-hover:underline">{entry.name}</span>
                    </button>
                  </TableCell>
                  <TableCell className="py-2.5 text-right font-mono text-xs text-muted-foreground">{isDir ? '—' : formatBytes(entry.size)}</TableCell>
                </TableRow>
              )
            })}
          </TableBody>
        </Table>
      </div>

      {readmePath && (
        <div className="overflow-hidden rounded-2xl border border-border bg-card shadow-card">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border bg-muted/20 px-4 py-2.5 sm:px-5">
            <div className="flex min-w-0 items-center gap-2">
              <FileText className="size-4 shrink-0 text-muted-foreground" />
              <span className="truncate font-mono text-sm font-semibold">{data.readme?.name}</span>
            </div>
            <div className="flex shrink-0 items-center gap-2">
              <ViewToggle view={readmeView} onChange={setReadmeView} />
              <CopyButton text={readmeQuery.data?.content ?? ''} iconOnly variant="ghost" />
            </div>
          </div>
          <div className="max-w-none px-4 py-5 sm:px-6">
            {readmeQuery.isLoading ? (
              <div className="space-y-2">
                <Skeleton className="h-5 w-2/3" />
                <Skeleton className="h-4 w-full" />
                <Skeleton className="h-4 w-5/6" />
              </div>
            ) : readmeQuery.data?.binary ? (
              <p className="text-sm text-muted-foreground">{t('repo.binaryFile')}</p>
            ) : readmeQuery.data?.truncated ? (
              <p className="text-sm text-muted-foreground">{t('repo.fileTooLarge')}</p>
            ) : readmeView === 'preview' ? (
              <Markdown content={readmeQuery.data?.content ?? ''} repoKey={k} refName={refName} baseDir={dirnameRepoPath(readmePath)} />
            ) : (
              <CodeBlock code={readmeQuery.data?.content ?? ''} language={guessLanguage(data.readme?.name ?? 'README.md')} />
            )}
          </div>
        </div>
      )}
      {!readmePath && path === '' && <p className="text-xs text-muted-foreground">{t('repo.noReadme')}</p>}
    </div>
  )
}

function FileView({ k, refName, path, onRefChange }: {
  k: ReturnType<typeof useRepoContext>['k']
  refName: string
  path: string
  onRefChange: (ref: string) => void
}) {
  const { t } = useI18n()
  const errorMessage = useErrorMessage()
  const storageKey = `${k.owner}/${k.repo}`
  const markdown = isMarkdownPath(path)
  const [viewState, setViewState] = React.useState<{ path: string; view: 'preview' | 'code' }>({ path, view: markdown ? 'preview' : 'code' })
  const view = viewState.path === path ? viewState.view : markdown ? 'preview' : 'code'
  const setView = (next: 'preview' | 'code') => setViewState({ path, view: next })
  const blobQuery = useQuery({
    queryKey: ['blob', storageKey, k.owner, k.repo, refName, path],
    queryFn: ({ signal }) => getBlob(k, refName, path, signal),
  })
  const [downloading, setDownloading] = React.useState(false)

  async function downloadRaw() {
    setDownloading(true)
    try {
      const res = await apiDownload(rawURL(k, refName, path))
      const blobURL = URL.createObjectURL(res.blob)
      const a = document.createElement('a')
      a.href = blobURL
      a.download = res.filename || basenameRepoPath(path)
      document.body.appendChild(a)
      a.click()
      a.remove()
      URL.revokeObjectURL(blobURL)
    } catch (err) {
      toast.error(errorMessage(err))
    } finally {
      setDownloading(false)
    }
  }

  const commitsLink = `/repos/${k.owner}/${k.repo}/commits?${new URLSearchParams({ ref: refName, path }).toString()}`

  return (
    <div className="space-y-4">
      <div className="flex flex-col gap-2.5 sm:flex-row sm:items-center sm:justify-between">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <RefSelect repoKey={k} value={refName} onChange={onRefChange} className="h-9 w-[170px] rounded-full max-w-full" />
          <Breadcrumbs k={k} refName={refName} path={path} kind="file" />
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" asChild>
            <Link to={commitsLink}>
              <History className="size-4" />
              {t('repo.viewHistory')}
            </Link>
          </Button>
          <Button variant="outline" size="sm" onClick={downloadRaw} disabled={downloading}>
            <Download className="size-4" />
            {t('repo.download')}
          </Button>
        </div>
      </div>

      {blobQuery.isLoading ? (
        <Skeleton className="h-80 rounded-2xl" />
      ) : blobQuery.isError ? (
        <Alert variant="destructive">
          <AlertCircle />
          <AlertDescription className="flex flex-wrap items-center justify-between gap-2">
            <span>{t('repo.fileLoadFailed')}: {errorMessage(blobQuery.error)}</span>
            <div className="flex gap-2">
              <Button size="sm" variant="outline" onClick={() => void blobQuery.refetch()}>{t('common.retry')}</Button>
              <Button size="sm" variant="outline" asChild>
                <Link to={repoRoute(k, refName, '')}>{t('repo.files')}</Link>
              </Button>
            </div>
          </AlertDescription>
        </Alert>
      ) : (
        <div className="overflow-hidden rounded-2xl border border-border bg-card shadow-card">
          <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 border-b border-border bg-muted/25 px-4 py-3">
            <FileText className="size-4 shrink-0 text-muted-foreground" />
            <span className="min-w-0 break-all font-mono text-sm font-semibold">{basenameRepoPath(path)}</span>
            <span className="font-mono text-xs text-muted-foreground">{formatBytes(blobQuery.data!.size)}</span>
            {!blobQuery.data!.binary && !blobQuery.data!.truncated && blobQuery.data!.content !== undefined && (
              <span className="text-xs text-muted-foreground">{t('repo.lines', { count: Math.max(1, blobQuery.data!.content.split('\n').length) })}</span>
            )}
            {markdown && !blobQuery.data!.binary && !blobQuery.data!.truncated && (
              <div className="ml-auto"><ViewToggle view={view} onChange={setView} /></div>
            )}
            <div className={markdown ? 'flex items-center' : 'ml-auto flex items-center'}>
              <CopyButton text={path} label={t('repo.copyPath')} variant="ghost" size="sm" />
            </div>
          </div>
          <div className={markdown && view === 'preview' ? 'px-4 py-5 sm:px-6' : ''}>
            {blobQuery.data!.binary ? (
              <div className="flex flex-col items-center justify-center gap-3 px-6 py-14 text-center">
                <span className="grid size-12 place-items-center rounded-2xl border border-border bg-muted text-muted-foreground"><FileArchive className="size-5" /></span>
                <p className="text-sm text-muted-foreground">{t('repo.binaryFile')}</p>
                <Button variant="outline" size="sm" onClick={downloadRaw}><Download className="size-4" />{t('repo.download')}</Button>
              </div>
            ) : blobQuery.data!.truncated ? (
              <div className="flex flex-col items-center justify-center gap-3 px-6 py-14 text-center">
                <span className="grid size-12 place-items-center rounded-2xl border border-border bg-muted text-muted-foreground"><FileArchive className="size-5" /></span>
                <p className="text-sm text-muted-foreground">{t('repo.fileTooLarge')}</p>
                <Button variant="outline" size="sm" onClick={downloadRaw}><Download className="size-4" />{t('repo.download')}</Button>
              </div>
            ) : markdown && view === 'preview' ? (
              <Markdown content={blobQuery.data!.content ?? ''} repoKey={k} refName={refName} baseDir={dirnameRepoPath(path)} />
            ) : (
              <CodeBlock code={blobQuery.data!.content ?? ''} language={guessLanguage(blobQuery.data!.name)} />
            )}
          </div>
        </div>
      )}
    </div>
  )
}

export function CodePage() {
  const { repo, k } = useRepoContext()
  const [params, setParams] = useSearchParams()
  const refName = params.get('ref') || repo.default_branch
  const path = params.get('path') || ''
  const storageKey = `${k.owner}/${k.repo}`
  const isEmpty = repo.empty

  const setPath = React.useCallback(
    (nextPath: string, nextRef = refName) => {
      const q = new URLSearchParams()
      if (nextRef && nextRef !== repo.default_branch) q.set('ref', nextRef)
      if (nextPath) q.set('path', nextPath)
      setParams(q, { replace: false })
    },
    [refName, repo.default_branch, setParams],
  )
  const setRef = React.useCallback(
    (nextRef: string) => {
      const q = new URLSearchParams()
      if (nextRef && nextRef !== repo.default_branch) q.set('ref', nextRef)
      setParams(q, { replace: false })
    },
    [repo.default_branch, setParams],
  )

  const probeQuery = useQuery({
    queryKey: ['tree', storageKey, k.owner, k.repo, refName, path],
    queryFn: ({ signal }) => getTree(k, refName, path, signal),
    enabled: !isEmpty && path !== '',
    retry: false,
  })

  if (isEmpty) {
    return <EmptyRepoGuide cloneUrl={repo.clone_url} defaultBranch={repo.default_branch} />
  }

  if (path !== '' && probeQuery.isError && isNotDirectoryError(probeQuery.error)) {
    return (
      <div className="min-w-0">
        <FileView k={k} refName={refName} path={path} onRefChange={setRef} />
      </div>
    )
  }
  if (path !== '' && probeQuery.isLoading) {
    return (
      <div className="space-y-4">
        <Skeleton className="h-10 w-64 rounded-full" />
        <Skeleton className="h-80 rounded-2xl" />
      </div>
    )
  }
  return (
    <div className="min-w-0">
      <DirectoryView k={k} refName={refName} path={path} onNavigate={(p) => setPath(p)} setRef={setRef} />
    </div>
  )
}
