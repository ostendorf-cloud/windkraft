// SPDX-License-Identifier: Elastic-2.0

import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

// The comparison page exists in every language. The marks, the sources and the date of the check
// must be the same in all of them, so a translation cannot drift from the English page.
const pages = {
  en: '../../../docs/01.getting-started/5.comparison.md',
  de: '../../../docs/de/01.getting-started/5.comparison.md',
}

function read(file: string): string {
  return readFileSync(new URL(file, import.meta.url), 'utf8')
}

/** The marks of every table row: the cells after the first one, each reduced to yes, no, partly or unknown. */
function marks(text: string): string[][] {
  return text
    .split('\n')
    .filter((line) => line.startsWith('|') && !/^\|[-| ]+\|$/.test(line))
    .map((line) =>
      line
        .slice(1, -1)
        .split(/\|(?![^[]*\])/)
        .map((cell) => cell.trim()),
    )
    .filter((cells) => cells[1]?.startsWith(':'))
    .map((cells) =>
      cells.slice(1).map((cell) => {
        const match = /^:(yes|no|partly|unknown)/.exec(cell)
        assert.ok(match, `not a mark: ${cell}`)
        return match[1]!
      }),
    )
}

const sources = (text: string) => [...text.matchAll(/\]\((https:\/\/[^)]+)\)/g)].map((m) => m[1]!).sort()
const dates = (text: string) => text.match(/\d{4}-\d{2}-\d{2}/g) ?? []
const texts = Object.fromEntries(Object.entries(pages).map(([lang, file]) => [lang, read(file)]))

test('the comparison is a comparison page with its table inside the block', () => {
  for (const [lang, text] of Object.entries(texts)) {
    assert.match(text, /^type: comparison$/m, lang)
    assert.match(text, /^::comparison\{highlight="Windkraft"\}$/m, lang)
    assert.match(text, /^::$/m, lang)
  }
})

test('every row has a mark for Windkraft and for the four other tools', () => {
  for (const [lang, text] of Object.entries(texts)) {
    const headers = [...text.matchAll(/^(\|.*\|)\n\|[-| ]+\|$/gm)]
    assert.ok(headers.length > 0, lang)
    for (const [, header] of headers) assert.match(header!, /\|\s*Windkraft\s*\|/, lang)
    const rows = marks(text)
    assert.ok(rows.length >= 10, lang)
    for (const row of rows) assert.equal(row.length, 5, `${lang}: ${row.join(' ')}`)
  }
})

test('the languages have the same marks, in the same order', () => {
  assert.deepEqual(marks(texts.de!), marks(texts.en!))
})

test('the languages name the same sources', () => {
  assert.deepEqual(sources(texts.de!), sources(texts.en!))
})

test('the languages state the same date of the check', () => {
  assert.deepEqual(dates(texts.de!), dates(texts.en!))
  assert.ok(dates(texts.en!).length > 0)
})
