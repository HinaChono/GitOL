export function splitRepoPath(p: string): string[] {
  return p.split('/').filter((s) => s.length > 0)
}

export function basenameRepoPath(p: string): string {
  const parts = splitRepoPath(p)
  return parts[parts.length - 1] ?? ''
}

export function dirnameRepoPath(p: string): string {
  const parts = splitRepoPath(p)
  parts.pop()
  return parts.join('/')
}

export function safeDecode(s: string): string {
  try {
    return decodeURIComponent(s)
  } catch {
    return s
  }
}

/**
 * Resolve a relative (or root-relative) markdown link against a directory inside
 * the repository. Returns null if the link escapes the repository root.
 */
export function resolveRepoRelative(baseDir: string, rawHref: string): { path: string; hash: string; query: string } | null {
  const trimmed = rawHref.trim()
  if (!trimmed) return null
  const hashIdx = trimmed.indexOf('#')
  const hash = hashIdx >= 0 ? trimmed.slice(hashIdx) : ''
  const noHash = hashIdx >= 0 ? trimmed.slice(0, hashIdx) : trimmed
  const qIdx = noHash.indexOf('?')
  const query = qIdx >= 0 ? noHash.slice(qIdx + 1) : ''
  let pathPart = qIdx >= 0 ? noHash.slice(0, qIdx) : noHash
  if (!pathPart) return { path: baseDir, hash, query }
  pathPart = safeDecode(pathPart)
  const startsAtRoot = pathPart.startsWith('/')
  const stack = startsAtRoot ? [] : splitRepoPath(baseDir)
  for (const seg of pathPart.split('/')) {
    if (!seg || seg === '.') continue
    if (seg === '..') {
      if (stack.length === 0) return null
      stack.pop()
      continue
    }
    stack.push(seg)
  }
  return { path: stack.join('/'), hash, query }
}

export function isExternalHref(href: string): boolean {
  return /^(https?:|mailto:|tel:|data:)/i.test(href.trim())
}

export function guessLanguage(filename: string): string {
  const name = filename.toLowerCase()
  const ext = name.includes('.') ? name.slice(name.lastIndexOf('.') + 1) : ''
  const map: Record<string, string> = {
    ts: 'typescript',
    tsx: 'typescript',
    js: 'javascript',
    jsx: 'javascript',
    mjs: 'javascript',
    cjs: 'javascript',
    json: 'json',
    go: 'go',
    mod: 'go',
    py: 'python',
    rb: 'ruby',
    rs: 'rust',
    java: 'java',
    kt: 'kotlin',
    swift: 'swift',
    c: 'c',
    h: 'c',
    cc: 'cpp',
    cpp: 'cpp',
    hpp: 'cpp',
    cs: 'csharp',
    php: 'php',
    sh: 'bash',
    bash: 'bash',
    zsh: 'bash',
    fish: 'bash',
    ps1: 'powershell',
    yml: 'yaml',
    yaml: 'yaml',
    toml: 'ini',
    ini: 'ini',
    xml: 'xml',
    html: 'xml',
    htm: 'xml',
    svg: 'xml',
    css: 'css',
    scss: 'scss',
    less: 'less',
    md: 'markdown',
    markdown: 'markdown',
    sql: 'sql',
    dockerfile: 'dockerfile',
    makefile: 'makefile',
    mk: 'makefile',
    diff: 'diff',
    patch: 'diff',
    vue: 'xml',
    svelte: 'xml',
    proto: 'protobuf',
    graphql: 'graphql',
  }
  if (name === 'dockerfile' || name.startsWith('dockerfile.')) return 'dockerfile'
  if (name === 'makefile' || name === 'gnumakefile') return 'makefile'
  return map[ext] ?? 'plaintext'
}
