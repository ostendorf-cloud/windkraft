// SPDX-License-Identifier: Elastic-2.0

import { Lexer, type Tokens } from 'marked'

// The plan of a task is Markdown with fixed section headings. This finds one section by its
// heading, on the tokens of the Markdown lexer, never on HTML.

// The words of a heading without emphasis markers, code ticks and extra white space.
function headingText(heading: Tokens.Heading): string {
  return heading.text
    .replace(/[*_`~]/g, '')
    .replace(/\s+/g, ' ')
    .trim()
    .toLowerCase()
}

// Returns the Markdown body of the section whose heading text equals `heading`, at any
// level, ignoring case and emphasis. The section ends at the next heading of the same or a
// higher level. Returns nothing when there is no such section or its body is empty.
export function extractSection(markdown: string, heading: string): string | undefined {
  const wanted = heading.trim().toLowerCase()
  const tokens = new Lexer().lex(markdown)
  const start = tokens.findIndex(
    (token) => token.type === 'heading' && headingText(token as Tokens.Heading) === wanted,
  )
  if (start < 0) return undefined
  const depth = (tokens[start] as Tokens.Heading).depth
  const body: string[] = []
  for (const token of tokens.slice(start + 1)) {
    if (token.type === 'heading' && (token as Tokens.Heading).depth <= depth) break
    body.push(token.raw)
  }
  const text = body.join('').trim()
  return text === '' ? undefined : text
}

// True when a section says that there is nothing to see: "None." in any case, with or
// without the full stop or emphasis.
export function isNone(section: string | undefined): boolean {
  if (section === undefined) return true
  return section.replace(/[*_`\s.]/g, '').toLowerCase() === 'none'
}

// The section "Overlap with other tasks" of a plan, when it names something.
export const overlapHeading = 'Overlap with other tasks'

export function overlapOf(plan: string | undefined): string | undefined {
  if (!plan) return undefined
  const section = extractSection(plan, overlapHeading)
  return isNone(section) ? undefined : section
}
