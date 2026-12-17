import { renderToString } from 'vue/server-renderer'
import { describe, expect, it } from 'vitest'
import { renderMarkdown } from '../app/utils/markdown'

const html = (source: string) => renderToString(renderMarkdown(source))

describe('renderMarkdown', () => {
  it('renders the usual elements', async () => {
    const out = await html('Text with **bold** and `code`.\n\n- one\n- two\n\n1. first')
    expect(out).toContain('<strong>bold</strong>')
    expect(out).toContain('<code')
    expect(out).toContain('<li>')
    expect(out).toContain('<ol')
  })

  it('shows raw HTML as text', async () => {
    const out = await html('<img src=x onerror=alert(1)>\n\n<script>alert(1)</script>')
    expect(out).not.toContain('<img')
    expect(out).not.toContain('<script')
    expect(out).toContain('&lt;img src=x onerror=alert(1)&gt;')
  })

  it('keeps a safe link and opens it without the opener', async () => {
    const out = await html('[docs](https://example.com/a?b=c)')
    expect(out).toContain('href="https://example.com/a?b=c"')
    expect(out).toContain('rel="noopener noreferrer"')
  })

  it.each(['javascript:alert(1)', 'data:text/html,x', 'vbscript:x'])(
    'drops the link target %s',
    async (href) => {
      const out = await html(`[click](${href})`)
      expect(out).not.toContain('href=')
      expect(out).toContain('click')
    },
  )

  it('shows an image as its description', async () => {
    const out = await html('![the logo](https://example.com/x.png)')
    expect(out).not.toContain('<img')
    expect(out).toContain('the logo')
  })

  it('renders a heading as a paragraph, so the heading order stays', async () => {
    const out = await html('# Title')
    expect(out).not.toContain('<h1')
    expect(out).toContain('font-semibold')
  })
})
