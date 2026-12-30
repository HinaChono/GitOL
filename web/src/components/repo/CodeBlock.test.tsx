import { describe, expect, it } from 'vitest'
import { highlightCode } from './CodeBlock'

describe('highlightCode', () => {
  it('highlights known languages and escapes output', () => {
    const go = highlightCode('package main\nfunc main() {}', 'go')
    expect(go.language).toBe('go')
    expect(go.html).toContain('hljs-keyword')
    expect(go.html).not.toContain('<script>')
  })

  it('escapes html when language is unknown', () => {
    const res = highlightCode('const x = "<b>"', 'not-a-language')
    expect(res.language).toBe('plaintext')
    expect(res.html).toContain('&lt;')
  })
})
