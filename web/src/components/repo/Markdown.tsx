import ReactMarkdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import rehypeRaw from 'rehype-raw'
import rehypeSanitize from 'rehype-sanitize'
import { Link } from 'react-router-dom'
import { isExternalHref, resolveRepoRelative } from '@/lib/paths'
import { rawURL, type RepoKey } from '@/api/repos'

interface MarkdownProps {
  content: string
  repoKey: RepoKey
  refName: string
  baseDir: string
}

export function Markdown({ content, repoKey, refName, baseDir }: MarkdownProps) {
  const repoPath = `${repoKey.owner}/${repoKey.repo}`
  return (
    <div className="markdown-body">
      <ReactMarkdown
        remarkPlugins={[remarkGfm]}
        rehypePlugins={[rehypeRaw, rehypeSanitize]}
        components={{
          a({ href, children, node: _node, ...props }) {
            if (!href) return <a {...props}>{children}</a>
            if (href.startsWith('#')) {
              return (
                <a href={href} {...props}>
                  {children}
                </a>
              )
            }
            if (isExternalHref(href)) {
              return (
                <a href={href} target="_blank" rel="noopener noreferrer nofollow" {...props}>
                  {children}
                </a>
              )
            }
            const resolved = resolveRepoRelative(baseDir, href)
            if (!resolved) {
              return <span>{children}</span>
            }
            const search = new URLSearchParams()
            if (refName) search.set('ref', refName)
            if (resolved.path) search.set('path', resolved.path)
            return (
              <Link to={`/repos/${repoPath}?${search.toString()}${resolved.hash}`} {...props}>
                {children}
              </Link>
            )
          },
          img({ src, alt, node: _node, ...props }) {
            if (!src || typeof src !== 'string') return null
            let finalSrc = src
            if (!isExternalHref(src) && !src.startsWith('data:')) {
              const resolved = resolveRepoRelative(baseDir, src)
              if (!resolved || !resolved.path) return <span className="text-xs text-muted-foreground">[{alt ?? 'image'}]</span>
              finalSrc = rawURL(repoKey, refName, resolved.path)
            }
            return <img src={finalSrc} alt={alt ?? ''} loading="lazy" {...props} />
          },
        }}
      >
        {content}
      </ReactMarkdown>
    </div>
  )
}
