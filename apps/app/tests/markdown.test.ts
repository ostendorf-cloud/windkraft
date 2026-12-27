// SPDX-License-Identifier: Elastic-2.0

import { renderToString } from 'vue/server-renderer'
import { describe, expect, it } from 'vitest'
import { renderMarkdown } from '../app/utils/markdown'

const html = (source: string) => renderToString(renderMarkdown(source, { code: 'Code', table: 'Table' }))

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

  it('shows a backslash escape as the character', async () => {
    const out = await html('Not \\*bold\\* and \\<b\\> and a \\\\ slash')
    expect(out).not.toContain('<em>')
    expect(out).toContain('*bold*')
    expect(out).not.toContain('<b>')
    expect(out).toContain('&lt;b&gt;')
    expect(out).toContain('a \\ slash')
  })

  it('renders a table with its head and align', async () => {
    const out = await html('| A | B |\n|---|:-:|\n| 1 | **2** |')
    expect(out).toContain('<table')
    expect(out).toContain('<thead>')
    expect(out).toMatch(/<th[^>]*>A<\/th>/)
    expect(out).toContain('text-center')
    expect(out).toContain('<strong>2</strong>')
  })

  it('keeps raw HTML in a table cell as text', async () => {
    const out = await html('| A |\n|---|\n| <script>x</script> |')
    expect(out).not.toContain('<script')
  })

  it('renders task list items as disabled checkboxes with their text', async () => {
    const out = await html('- [x] done\n- [ ] todo')
    expect(out.match(/<input[^>]*type="checkbox"[^>]*>/g)).toHaveLength(2)
    expect(out).toContain('disabled')
    expect(out).toMatch(/<input[^>]*checked/)
    expect(out).toContain('aria-labelledby')
    expect(out).toContain('done')
    expect(out).toContain('todo')
    expect(out).not.toContain('[x]')
  })

  const attributes = (name: string) => `tabindex="0" role="group" aria-label="${name}"`

  it('lets the keyboard reach a code block, by its name', async () => {
    const out = await html('```\nls\n```')
    expect(out).toMatch(new RegExp(`<pre[^>]* ${attributes('Code')}`))
  })

  it('lets the keyboard reach the box of a table, by its name', async () => {
    const out = await html('| A |\n|---|\n| 1 |')
    expect(out).toMatch(new RegExp(`<div[^>]* ${attributes('Table')}[^>]*><table`))
  })

  it('names a code block inside a list item', async () => {
    const out = await html('- item\n\n  ```\n  ls\n  ```')
    expect(out).toMatch(new RegExp(`<li>.*<pre[^>]* ${attributes('Code')}`, 's'))
  })
})
