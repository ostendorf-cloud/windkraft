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

function block(tokens: Token[]): VNodeChild[] {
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
          block((token as Tokens.Blockquote).tokens),
        )
      case 'code':
        return h(
          'pre',
          { class: 'overflow-x-auto rounded-md bg-muted p-3 font-mono text-sm' },
          h('code', (token as Tokens.Code).text),
        )
      case 'hr':
        return h('hr')
      case 'list': {
        const list = token as Tokens.List
        const items = list.items.map((item) => h('li', block(item.tokens)))
        return list.ordered
          ? h('ol', { class: 'list-decimal pl-6' }, items)
          : h('ul', { class: 'list-disc pl-6' }, items)
      }
      default:
        return h('p', (token as { raw: string }).raw)
    }
  })
}

/** The elements of a Markdown text. Headings are bold paragraphs, so they never break the heading order. */
export function renderMarkdown(source: string): VNode {
  return h('div', { class: 'flex flex-col gap-3 text-sm break-words' }, block(new Lexer().lex(source)))
}
