import { describe, expect, it } from 'vitest'
import { basenameRepoPath, dirnameRepoPath, guessLanguage, resolveRepoRelative, safeDecode, splitRepoPath } from './paths'

describe('repo path helpers', () => {
  it('splits and normalizes paths', () => {
    expect(splitRepoPath('/docs/guide/intro.md')).toEqual(['docs', 'guide', 'intro.md'])
    expect(splitRepoPath('')).toEqual([])
    expect(basenameRepoPath('a/b/c.txt')).toBe('c.txt')
    expect(dirnameRepoPath('a/b/c.txt')).toBe('a/b')
    expect(dirnameRepoPath('c.txt')).toBe('')
  })

  it('decodes safely', () => {
    expect(safeDecode('a%20b')).toBe('a b')
    expect(safeDecode('%E0%A4%A')).toBe('%E0%A4%A')
  })

  it('resolves relative markdown links inside a directory', () => {
    expect(resolveRepoRelative('docs', 'guide.md')).toEqual({ path: 'docs/guide.md', hash: '', query: '' })
    expect(resolveRepoRelative('docs/guide', '../img/logo.png')).toEqual({ path: 'docs/img/logo.png', hash: '', query: '' })
    expect(resolveRepoRelative('docs', '/README.md#intro')).toEqual({ path: 'README.md', hash: '#intro', query: '' })
    expect(resolveRepoRelative('', 'file.txt?raw=1')).toEqual({ path: 'file.txt', hash: '', query: 'raw=1' })
    expect(resolveRepoRelative('docs', '#section')).toEqual({ path: 'docs', hash: '#section', query: '' })
    expect(resolveRepoRelative('docs', 'my%20file.md')).toEqual({ path: 'docs/my file.md', hash: '', query: '' })
  })

  it('rejects links that escape the repository root', () => {
    expect(resolveRepoRelative('', '../outside')).toBeNull()
    expect(resolveRepoRelative('docs', '../../etc/passwd')).toBeNull()
  })

  it('guesses common languages', () => {
    expect(guessLanguage('main.go')).toBe('go')
    expect(guessLanguage('Dockerfile')).toBe('dockerfile')
    expect(guessLanguage('Makefile')).toBe('makefile')
    expect(guessLanguage('app.tsx')).toBe('typescript')
    expect(guessLanguage('archive.unknownext')).toBe('plaintext')
  })
})
