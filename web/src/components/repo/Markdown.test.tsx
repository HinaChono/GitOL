import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import { Markdown } from './Markdown'

function renderMd(content: string, baseDir = '') {
  return render(
    <MemoryRouter>
      <Markdown content={content} repoKey={{ owner: 'alice', repo: 'demo' }} refName="main" baseDir={baseDir} />
    </MemoryRouter>,
  )
}

describe('Markdown', () => {
  it('renders GFM and rewrites relative links and images', () => {
    const { container } = renderMd('# Title\n\n- [x] done\n\n[Guide](docs/guide.md)\n\n![Logo](assets/logo.svg)\n')
    expect(screen.getByRole('heading', { level: 1, name: 'Title' })).toBeInTheDocument()
    expect(container.querySelector('input[type="checkbox"]')).toBeChecked()
    const link = screen.getByRole('link', { name: 'Guide' })
    expect(link.getAttribute('href')).toBe('/repos/alice/demo?ref=main&path=docs%2Fguide.md')
    const img = screen.getByRole('img', { name: 'Logo' })
    expect(img.getAttribute('src')).toBe('/api/v1/repos/alice/demo/raw?ref=main&path=assets%2Flogo.svg')
  })

  it('renders sanitized raw HTML and strips dangerous content', () => {
    const { container } = renderMd('<div align="center">\n<img src="assets/logo.svg" alt="Logo" />\n<h1>Aurora</h1>\n</div>\n\n<script>window.__pwned = true</script>\n\n<a href="javascript:alert(1)">bad</a>\n')
    const img = screen.getByRole('img', { name: 'Logo' })
    expect(img.getAttribute('src')).toBe('/api/v1/repos/alice/demo/raw?ref=main&path=assets%2Flogo.svg')
    expect(screen.getByRole('heading', { level: 1, name: 'Aurora' })).toBeInTheDocument()
    expect(container.querySelector('script')).toBeNull()
    expect(container.innerHTML).not.toContain('javascript:')
    expect(screen.queryByRole('link', { name: 'bad' })).toBeNull()
  })

  it('resolves links relative to the containing directory and drops escapes', () => {
    renderMd('[Sibling](sibling.md)\n\n[Up](../README.md)\n\n[Escape](../../../secret.md)\n\n[External](https://example.com/x)\n', 'docs/guide')
    expect(screen.getByRole('link', { name: 'Sibling' }).getAttribute('href')).toBe('/repos/alice/demo?ref=main&path=docs%2Fguide%2Fsibling.md')
    expect(screen.getByRole('link', { name: 'Up' }).getAttribute('href')).toBe('/repos/alice/demo?ref=main&path=docs%2FREADME.md')
    expect(screen.queryByRole('link', { name: 'Escape' })).toBeNull()
    expect(screen.getByRole('link', { name: 'Up' }).outerHTML).not.toContain('node=')
    const ext = screen.getByRole('link', { name: 'External' })
    expect(ext).toHaveAttribute('target', '_blank')
    expect(ext).toHaveAttribute('rel', 'noopener noreferrer nofollow')
  })
})
