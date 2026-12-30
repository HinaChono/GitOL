import * as React from 'react'
import { Link } from 'react-router-dom'
import { useQuery } from '@tanstack/react-query'
import { ChevronRight, File, Folder, FolderOpen, Loader2 } from 'lucide-react'
import { getTree, type RepoKey } from '@/api/repos'
import { useI18n } from '@/i18n'
import { cn, formatBytes } from '@/lib/utils'

interface FileTreeProps {
  repoKey: RepoKey
  refName: string
  storageKey: string
  currentPath: string
  onNavigate: (path: string) => void
}

function repoRoute(repoKey: RepoKey, refName: string, path: string): string {
  const q = new URLSearchParams()
  if (refName) q.set('ref', refName)
  if (path) q.set('path', path)
  return `/repos/${encodeURIComponent(repoKey.owner)}/${encodeURIComponent(repoKey.repo)}?${q.toString()}`
}

function TreeDir({ repoKey, refName, storageKey, path, depth, currentPath, onNavigate, defaultOpen }: {
  repoKey: RepoKey
  refName: string
  storageKey: string
  path: string
  depth: number
  currentPath: string
  onNavigate: (path: string) => void
  defaultOpen?: boolean
}) {
  const { t } = useI18n()
  const [open, setOpen] = React.useState(!!defaultOpen)
  const query = useQuery({
    queryKey: ['tree', storageKey, repoKey.owner, repoKey.repo, refName, path],
    queryFn: () => getTree(repoKey, refName, path),
    enabled: open,
    staleTime: 30_000,
  })
  const onFileClick = () => {
    onNavigate(path)
  }
  return (
    <div>
      <div className="flex items-center" style={{ paddingLeft: depth * 12 }}>
        <button
          type="button"
          onClick={() => setOpen((v) => !v)}
          className={cn(
            'flex min-h-[34px] w-full min-w-0 items-center gap-1.5 rounded-md px-1.5 text-left text-[13px] transition-colors hover:bg-muted/70',
            currentPath === path && 'bg-primary/10 font-semibold text-primary',
          )}
        >
          <ChevronRight className={cn('size-3.5 shrink-0 text-muted-foreground transition-transform', open && 'rotate-90')} />
          {open ? <FolderOpen className="size-4 shrink-0 text-[hsl(var(--signal))]" /> : <Folder className="size-4 shrink-0 text-[hsl(var(--signal))]" />}
          <span className="truncate">{path ? path.split('/').pop() : t('repo.files')}</span>
        </button>
      </div>
      {open && (
        <div className="mt-0.5">
          {query.isLoading && (
            <div className="flex items-center gap-2 py-1.5 text-xs text-muted-foreground" style={{ paddingLeft: (depth + 1) * 12 + 18 }}>
              <Loader2 className="size-3 animate-spin" />
            </div>
          )}
          {query.data?.entries.map((entry) => {
            if (entry.type === 'dir') {
              return (
                <TreeDir
                  key={entry.path}
                  repoKey={repoKey}
                  refName={refName}
                  storageKey={storageKey}
                  path={entry.path}
                  depth={depth + 1}
                  currentPath={currentPath}
                  onNavigate={onNavigate}
                  defaultOpen={currentPath === entry.path}
                />
              )
            }
            return (
              <div key={entry.path} style={{ paddingLeft: (depth + 1) * 12 }}>
                <Link
                  to={repoRoute(repoKey, refName, entry.path)}
                  onClick={onFileClick}
                  className={cn(
                    'flex min-h-[34px] min-w-0 items-center gap-2 rounded-md px-2 text-[13px] text-muted-foreground transition-colors hover:bg-muted/70 hover:text-foreground',
                    currentPath === entry.path && 'bg-primary/10 font-semibold text-primary',
                  )}
                  title={entry.path}
                >
                  <File className="size-4 shrink-0 opacity-70" />
                  <span className="truncate">{entry.name}</span>
                  {entry.size > 0 && <span className="ml-auto shrink-0 font-mono text-[10px] opacity-60">{formatBytes(entry.size)}</span>}
                </Link>
              </div>
            )
          })}
          {!query.isLoading && query.data?.entries.length === 0 && <p className="py-1 text-xs text-muted-foreground" style={{ paddingLeft: (depth + 1) * 12 + 18 }}>{t('repo.emptyDir')}</p>}
        </div>
      )}
    </div>
  )
}

export function FileTree({ repoKey, refName, storageKey, currentPath, onNavigate }: FileTreeProps) {
  return (
    <div className="py-1.5">
      <TreeDir
        repoKey={repoKey}
        refName={refName}
        storageKey={storageKey}
        path=""
        depth={0}
        currentPath={currentPath}
        onNavigate={onNavigate}
        defaultOpen
      />
    </div>
  )
}
