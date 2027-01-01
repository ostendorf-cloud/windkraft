// SPDX-License-Identifier: Elastic-2.0

import { Lexer, type Tokens } from 'marked'

const maxLetters = 320
const maxItems = 4

export interface Excerpt {
  /** Markdown, empty when the text has no paragraph and no list. */
  text: string
  /** Whether the excerpt is the whole text. */
  whole: boolean
}

function shorten(text: string): { text: string; whole: boolean } {
  const letters = [...text]
  if (letters.length <= maxLetters) return { text, whole: true }
  const cut = letters.slice(0, maxLetters).join('')
  // At a space, so no word is cut, unless the text is one long word.
  const space = cut.lastIndexOf(' ')
  return { text: `${(space > maxLetters / 2 ? cut.slice(0, space) : cut).trimEnd()}…`, whole: false }
}

/** The start of a longer Markdown text: its first paragraph and the first points of its first list. */
export function excerptOf(markdown: string): Excerpt {
  const tokens = new Lexer().lex(markdown).filter((token) => token.type !== 'space')
  const parts: string[] = []
  let whole = true
  let paragraph = false
  let list = false
  for (const token of tokens) {
    if (token.type === 'paragraph' && !paragraph && !list) {
      const part = shorten(token.raw.trim())
      parts.push(part.text)
      whole &&= part.whole
      paragraph = true
    } else if (token.type === 'list' && !list) {
      const items = (token as Tokens.List).items
      for (const item of items.slice(0, maxItems)) {
        // The first line of a point: what stands below it is part of the whole text.
        const [line = '', ...rest] = item.text.split('\n')
        const part = shorten(line.trim())
        parts.push(`- ${part.text}`)
        whole &&= part.whole && rest.every((other) => other.trim() === '')
      }
      whole &&= items.length <= maxItems
      list = true
    } else {
      whole = false
    }
  }
  const text = parts.reduce(
    (all, part, index) =>
      index === 0
        ? part
        : `${all}${part.startsWith('- ') && parts[index - 1]!.startsWith('- ') ? '\n' : '\n\n'}${part}`,
    '',
  )
  return { text, whole }
}
