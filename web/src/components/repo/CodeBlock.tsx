import * as React from 'react'
import hljs from 'highlight.js/lib/core'
import javascript from 'highlight.js/lib/languages/javascript'
import typescript from 'highlight.js/lib/languages/typescript'
import json from 'highlight.js/lib/languages/json'
import go from 'highlight.js/lib/languages/go'
import bash from 'highlight.js/lib/languages/bash'
import python from 'highlight.js/lib/languages/python'
import yaml from 'highlight.js/lib/languages/yaml'
import xml from 'highlight.js/lib/languages/xml'
import css from 'highlight.js/lib/languages/css'
import markdown from 'highlight.js/lib/languages/markdown'
import sql from 'highlight.js/lib/languages/sql'
import dockerfile from 'highlight.js/lib/languages/dockerfile'
import ini from 'highlight.js/lib/languages/ini'
import makefile from 'highlight.js/lib/languages/makefile'
import diff from 'highlight.js/lib/languages/diff'
import rust from 'highlight.js/lib/languages/rust'
import java from 'highlight.js/lib/languages/java'
import cpp from 'highlight.js/lib/languages/cpp'
import c from 'highlight.js/lib/languages/c'
import csharp from 'highlight.js/lib/languages/csharp'
import ruby from 'highlight.js/lib/languages/ruby'
import php from 'highlight.js/lib/languages/php'
import plaintext from 'highlight.js/lib/languages/plaintext'
import { cn, copyText } from '@/lib/utils'
import { useI18n } from '@/i18n'
import { toast } from 'sonner'
import { Check, Copy } from 'lucide-react'

let registered = false
function ensureRegistered() {
  if (registered) return
  registered = true
  hljs.registerLanguage('javascript', javascript)
  hljs.registerLanguage('typescript', typescript)
  hljs.registerLanguage('json', json)
  hljs.registerLanguage('go', go)
  hljs.registerLanguage('bash', bash)
  hljs.registerLanguage('python', python)
  hljs.registerLanguage('yaml', yaml)
  hljs.registerLanguage('xml', xml)
  hljs.registerLanguage('css', css)
  hljs.registerLanguage('markdown', markdown)
  hljs.registerLanguage('sql', sql)
  hljs.registerLanguage('dockerfile', dockerfile)
  hljs.registerLanguage('ini', ini)
  hljs.registerLanguage('makefile', makefile)
  hljs.registerLanguage('diff', diff)
  hljs.registerLanguage('rust', rust)
  hljs.registerLanguage('java', java)
  hljs.registerLanguage('cpp', cpp)
  hljs.registerLanguage('c', c)
  hljs.registerLanguage('csharp', csharp)
  hljs.registerLanguage('ruby', ruby)
  hljs.registerLanguage('php', php)
  hljs.registerLanguage('plaintext', plaintext)
}

function escapeHtml(s: string): string {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
}

export function highlightCode(code: string, language?: string): { html: string; language: string } {
  ensureRegistered()
  const lang = language && hljs.getLanguage(language) ? language : 'plaintext'
  try {
    const html = hljs.highlight(code, { language: lang, ignoreIllegals: true }).value
    return { html, language: lang }
  } catch {
    return { html: escapeHtml(code), language: 'plaintext' }
  }
}

interface CodeBlockProps {
  code: string
  language?: string
  showLineNumbers?: boolean
  maxHeightClass?: string
  className?: string
  copyable?: boolean
}

export function CodeBlock({ code, language, showLineNumbers = true, maxHeightClass = 'max-h-[72vh]', className, copyable = true }: CodeBlockProps) {
  const { t } = useI18n()
  const normalized = code.endsWith('\n') ? code.slice(0, -1) : code
  const { html, language: resolvedLang } = React.useMemo(() => highlightCode(normalized, language), [normalized, language])
  const lineCount = Math.max(1, normalized.split('\n').length)
  const [copied, setCopied] = React.useState(false)
  const timer = React.useRef<number | null>(null)
  React.useEffect(() => () => { if (timer.current) window.clearTimeout(timer.current) }, [])

  async function onCopy() {
    const ok = await copyText(code)
    if (!ok) {
      toast.error(t('common.copyFailed'))
      return
    }
    setCopied(true)
    if (timer.current) window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => setCopied(false), 1600)
  }

  return (
    <div className={cn('code-surface relative overflow-hidden rounded-xl border border-[#1d3a30] shadow-sm', className)}>
      <div className="flex items-center justify-between border-b border-white/[0.07] px-3.5 py-2">
        <span className="font-mono text-[11px] font-medium lowercase text-[#88ad9c]">{resolvedLang}</span>
        {copyable && (
          <button
            type="button"
            onClick={onCopy}
            className="inline-flex items-center gap-1.5 rounded-md px-2 py-1 text-[11px] font-medium text-[#a8c7b9] transition-colors hover:bg-white/10 hover:text-white focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[#57b89a]/60"
            aria-label={t('common.copy')}
          >
            {copied ? <Check className="size-3.5 text-[#57b89a]" /> : <Copy className="size-3.5" />}
            {copied ? t('common.copied') : t('common.copy')}
          </button>
        )}
      </div>
      <div className={cn('overflow-auto scrollbar-thin', maxHeightClass)}>
        <div className="flex min-w-max">
          {showLineNumbers && (
            <pre aria-hidden="true" className="code-line-numbers border-r border-white/[0.06] px-3 py-3.5 text-right font-mono text-[12px] leading-[1.65]">
              {Array.from({ length: lineCount }, (_, i) => String(i + 1)).join('\n')}
            </pre>
          )}
          <pre className="min-w-0 flex-1 px-4 py-3.5 text-[12.5px] leading-[1.65]">
            <code className="hljs !bg-transparent" dangerouslySetInnerHTML={{ __html: html }} />
          </pre>
        </div>
      </div>
    </div>
  )
}
