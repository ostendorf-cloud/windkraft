// SPDX-License-Identifier: Elastic-2.0

import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { installWays, snippetSources } from '../shared/install'

it('offers Helm and the two runner installs', () => {
  expect(installWays).toEqual(['helm', 'runner', 'brew'])
})

const root = fileURLToPath(new URL('../../..', import.meta.url))

// The German pages carry the same code blocks as the English ones.
function sources(file: string): string[] {
  const files = [file]
  if (file.startsWith('docs/')) files.push(file.replace('docs/', 'docs/de/'))
  return files
}

// A snippet is in a file when its lines follow each other in it. A line of the file may go on
// after the snippet line with a comment, as in the README.
function holds(text: string, snippet: string): boolean {
  const lines = text.split('\n').map((line) => line.trim())
  const wanted = snippet.split('\n').map((line) => line.trim())
  return lines.some((_, start) =>
    wanted.every((line, offset) => (lines[start + offset] ?? '').startsWith(line)),
  )
}

describe('the snippets of the page', () => {
  for (const { snippet, files } of snippetSources) {
    for (const file of files.flatMap(sources)) {
      it(`${snippet.split('\n')[0]} is in ${file}`, () => {
        const text = readFileSync(join(root, file), 'utf8')
        expect(holds(text, snippet)).toBe(true)
      })
    }
  }
})
