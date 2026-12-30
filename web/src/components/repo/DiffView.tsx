import { AlertTriangle, FileText } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { useI18n } from '@/i18n'
import { cn } from '@/lib/utils'

export type DiffLineType = 'ctx' | 'add' | 'del' | 'hunk' | 'meta'

export interface DiffLine {
  type: DiffLineType
  text: string
  oldNo?: number
  newNo?: number
}

export interface DiffBlock {
  header: string
  filePath: string
  lines: DiffLine[]
  binary?: boolean
}

function extractFilePath(header: string): string {
  const m = /^diff --git a\/(.+?) b\/(.+)$/.exec(header)
  if (m) return m[2]
  const b = /\sb\/(.+)$/.exec(header)
  return b ? b[1] : ''
}

export function parseUnifiedDiff(patch: string): DiffBlock[] {
  if (!patch) return []
  const raw = patch.split(/\r?\n/)
  if (raw.length && raw[raw.length - 1] === '') raw.pop()
  const blocks: DiffBlock[] = []
  let cur: DiffBlock | null = null
  let oldNo = 0
  let newNo = 0
  let inHunk = false
  const ensureBlock = () => {
    if (!cur) {
      cur = { header: '', filePath: '', lines: [] }
      blocks.push(cur)
    }
    return cur
  }
  for (const line of raw) {
    if (line.startsWith('diff --git ')) {
      cur = { header: line, filePath: extractFilePath(line), lines: [] }
      blocks.push(cur)
      inHunk = false
      continue
    }
    const block = ensureBlock()
    if (line.startsWith('@@')) {
      const m = /^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(line)
      if (m) {
        oldNo = parseInt(m[1], 10)
        newNo = parseInt(m[2], 10)
      }
      inHunk = true
      block.lines.push({ type: 'hunk', text: line })
      continue
    }
    if (!inHunk) {
      if (line.startsWith('Binary files ') || line === 'GIT binary patch') block.binary = true
      if (line.startsWith('+++ b/') && !block.filePath) block.filePath = line.slice(6)
      if (line.startsWith('--- ')) {
        // meta header, don't override filePath from diff header
      }
      block.lines.push({ type: 'meta', text: line })
      continue
    }
    if (line.startsWith('\\')) {
      block.lines.push({ type: 'meta', text: line })
      continue
    }
    if (line.startsWith('+')) {
      block.lines.push({ type: 'add', text: line.slice(1), newNo })
      newNo++
      continue
    }
    if (line.startsWith('-')) {
      block.lines.push({ type: 'del', text: line.slice(1), oldNo })
      oldNo++
      continue
    }
    if (line.startsWith(' ')) {
      block.lines.push({ type: 'ctx', text: line.slice(1), oldNo, newNo })
      oldNo++
      newNo++
      continue
    }
    if (line === '') {
      block.lines.push({ type: 'ctx', text: '', oldNo, newNo })
      oldNo++
      newNo++
      continue
    }
    block.lines.push({ type: 'meta', text: line })
  }
  return blocks
}

const linePrefix: Record<DiffLineType, string> = { add: '+', del: '−', ctx: ' ', hunk: '', meta: '' }

export function DiffView({ patch, truncated }: { patch: string; truncated?: boolean }) {
  const { t } = useI18n()
  const blocks = parseUnifiedDiff(patch)
  if (blocks.length === 0) {
    return <div className="rounded-xl border border-dashed border-border bg-card/50 px-5 py-8 text-center text-sm text-muted-foreground">{t('commits.noDiff')}</div>
  }
  return (
    <div className="space-y-4">
      {truncated && (
        <Alert variant="warning">
          <AlertTriangle />
          <AlertDescription>{t('commits.diffTruncated')}</AlertDescription>
        </Alert>
      )}
      {blocks.map((block, bi) => {
        const hunkLines = block.lines.filter((l) => l.type !== 'meta')
        return (
          <div key={bi} className="overflow-hidden rounded-xl border border-border bg-card shadow-sm">
            <div className="flex min-w-0 items-center gap-2 border-b border-border bg-muted/45 px-3.5 py-2.5">
              <FileText className="size-4 shrink-0 text-muted-foreground" />
              <span className="min-w-0 flex-1 truncate font-mono text-xs font-semibold">{block.filePath || block.header || '—'}</span>
              {block.binary && <Badge variant="secondary" className="shrink-0">{t('commits.binary')}</Badge>}
            </div>
            {hunkLines.length === 0 && block.binary ? (
              <div className="px-4 py-4 text-xs text-muted-foreground">{t('commits.binary')}</div>
            ) : (
              <div className="overflow-x-auto scrollbar-thin">
                <div className="min-w-max font-mono text-[12px] leading-[1.7]">
                  {block.lines.map((line, li) => (
                    <div
                      key={li}
                      data-diff-line={line.type}
                      className={cn(
                        'grid grid-cols-[2.6rem_2.6rem_minmax(0,1fr)]',
                        line.type === 'add' && 'bg-black/[0.05] dark:bg-white/[0.08]',
                        line.type === 'del' && 'bg-destructive/[0.07]',
                        line.type === 'hunk' && 'bg-muted/70 text-muted-foreground',
                        line.type === 'meta' && 'text-muted-foreground',
                      )}
                    >
                      {line.type === 'hunk' || line.type === 'meta' ? (
                        <div className="col-span-3 whitespace-pre px-3 py-1">{line.text}</div>
                      ) : (
                        <>
                          <span className="select-none border-r border-border/50 px-2 text-right text-[11px] text-muted-foreground/70">{line.oldNo ?? ''}</span>
                          <span className="select-none border-r border-border/50 px-2 text-right text-[11px] text-muted-foreground/70">{line.newNo ?? ''}</span>
                          <span className="flex whitespace-pre px-2">
                            <span
                              className={cn(
                                'w-4 shrink-0 select-none font-semibold',
                                line.type === 'add' && 'text-primary',
                                line.type === 'del' && 'text-destructive',
                                line.type === 'ctx' && 'text-transparent',
                              )}
                              aria-hidden="true"
                            >
                              {linePrefix[line.type]}
                            </span>
                            <span
                              className={cn(
                                line.type === 'add' && 'text-foreground',
                                line.type === 'del' && 'text-muted-foreground line-through decoration-muted-foreground/50',
                              )}
                            >
                              {line.text || ' '}
                            </span>
                          </span>
                        </>
                      )}
                    </div>
                  ))}
                </div>
              </div>
            )}
          </div>
        )
      })}
    </div>
  )
}
