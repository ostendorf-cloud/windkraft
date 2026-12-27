// SPDX-License-Identifier: Elastic-2.0

import { Lexer, type Token, type Tokens } from 'marked'
import { h, type VNode, type VNodeChild } from 'vue'

// Text of tasks, comments and agents is untrusted Markdown. It is turned into elements
// one by one, never into an HTML string: raw HTML in the text shows as text, a link has
// to be http, https or mailto, and an image shows as its description.

const safeLink = /^(https?:|mailto:)/i

function inline(tokens: Token[] | undefined): VNodeChild[] {
  return (tokens ?? []).map((token): VNodeChild => {
    switch (token.type) {
      case 'strong':
        return h('strong', inline((token as Tokens.Strong).tokens))
      case 'em':
        return h('em', inline((token as Tokens.Em).tokens))
      case 'del':
        return h('del', inline((token as Tokens.Del).tokens))
      case 'codespan':
        return h(
          'code',
          { class: 'rounded-sm bg-muted px-1 font-mono text-[0.9em]' },
          (token as Tokens.Codespan).text,
        )
      case 'br':
        return h('br')
      case 'link': {
        const link = token as Tokens.Link
        const children = inline(link.tokens)
        if (!safeLink.test(link.href)) return h('span', children)
        return h(
          'a',
          {
            href: link.href,
            target: '_blank',
            rel: 'noopener noreferrer',
            class: 'text-primary underline underline-offset-4',
          },
          children,
        )
      }
      case 'image':
        return (token as Tokens.Image).text
      case 'escape':
        // A backslash escape such as `\\*` shows the character, not the backslash.
        return (token as Tokens.Escape).text
      case 'text': {
        const text = token as Tokens.Text
        return text.tokens ? inline(text.tokens) : text.text
      }
      default:
        // Raw HTML and everything unknown stays text.
        return (token as { raw: string }).raw
    }
  })
}

/** The accessible names of the blocks that scroll. */
interface BlockNames {
  code: string
  table: string
}

// A block that scrolls takes the focus, so that the keyboard can scroll it, and has a name.
const scrolls = (name: string) => ({ tabindex: 0, role: 'group', 'aria-label': name })

function block(tokens: Token[], names: BlockNames): VNodeChild[] {
  return tokens.map((token): VNodeChild => {
    switch (token.type) {
      case 'space':
        return null
      case 'heading':
        return h('p', { class: 'font-semibold' }, inline((token as Tokens.Heading).tokens))
      case 'paragraph':
        return h('p', inline((token as Tokens.Paragraph).tokens))
      case 'text':
        return h('p', inline((token as Tokens.Text).tokens ?? [token]))
      case 'blockquote':
        return h(
          'blockquote',
          { class: 'border-l-2 pl-4 text-muted-foreground' },
          block((token as Tokens.Blockquote).tokens, names),
        )
      case 'code':
        return h(
          'pre',
          { class: 'overflow-x-auto rounded-md bg-muted p-3 font-mono text-sm', ...scrolls(names.code) },
          h('code', (token as Tokens.Code).text),
        )
      case 'hr':
        return h('hr')
      case 'list': {
        const list = token as Tokens.List
        const items = list.items.map((item) => listItem(item, names))
        const tasks = list.items.some((item) => item.task)
        if (list.ordered) return h('ol', { class: 'list-decimal pl-6' }, items)
        return h('ul', { class: tasks ? 'flex flex-col gap-1' : 'list-disc pl-6' }, items)
      }
      case 'table':
        return table(token as Tokens.Table, names)
      default:
        return h('p', (token as { raw: string }).raw)
    }
  })
}

let itemCounter = 0

// A task list item is a disabled checkbox with its text. The text names the checkbox.
function listItem(item: Tokens.ListItem, names: BlockNames): VNode {
  const content = block(
    item.tokens.filter((token) => token.type !== 'checkbox'),
    names,
  )
  if (!item.task) return h('li', content)
  itemCounter += 1
  const id = `markdown-task-${itemCounter}`
  return h('li', { class: 'flex items-start gap-2' }, [
    h('input', {
      type: 'checkbox',
      disabled: true,
      checked: item.checked === true,
      'aria-labelledby': id,
      class: 'mt-1',
    }),
    h('div', { id }, content),
  ])
}

const alignClass = { left: 'text-left', center: 'text-center', right: 'text-right' } as const

// A table scrolls inside its own box, so that the page does not scroll sideways.
function table(token: Tokens.Table, names: BlockNames): VNode {
  const cell = (tag: 'th' | 'td', item: Tokens.TableCell) =>
    h(tag, { class: `border px-2 py-1 ${item.align ? alignClass[item.align] : ''}` }, inline(item.tokens))
  return h('div', { class: 'overflow-x-auto', ...scrolls(names.table) }, [
    h('table', { class: 'w-full border-collapse text-sm' }, [
      h('thead', [
        h(
          'tr',
          token.header.map((item) => cell('th', item)),
        ),
      ]),
      h(
        'tbody',
        token.rows.map((row) =>
          h(
            'tr',
            row.map((item) => cell('td', item)),
          ),
        ),
      ),
    ]),
  ])
}

/** The elements of a Markdown text. Headings are bold paragraphs, so they never break the heading order. */
export function renderMarkdown(source: string, names: BlockNames): VNode {
  return h('div', { class: 'flex flex-col gap-3 text-sm break-words' }, block(new Lexer().lex(source), names))
}
