// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

type AgentType = Schemas['AgentType']

/** The colors of the charts a mark can have, in the order the hash picks them. */
const projectSeries = [7, 3, 1, 4, 5, 6, 2]

/** The two letters of a name: of its first two words, such as `SA` for `shop-api`, else its first two. */
export function initialsOf(name: string): string {
  const words = name.split(/[^\p{L}\p{N}]+/u).filter(Boolean)
  const letters =
    words.length > 1 ? words.slice(0, 2).map((word) => [...word][0]!) : [...(words[0] ?? '?')].slice(0, 2)
  return letters.join('').toUpperCase()
}

/** The color of a project. It follows from its name alone, so it is the same everywhere. */
export function projectColor(name: string): string {
  let hash = 0
  for (const character of name) hash = (Math.imul(hash, 31) + character.codePointAt(0)!) | 0
  hash = Math.imul(hash ^ (hash >>> 16), 0x45d9f3b)
  return `var(--series-${projectSeries[((hash ^ (hash >>> 16)) >>> 0) % projectSeries.length]})`
}

export const providerLetters: Record<AgentType, string> = {
  claude: 'CL',
  codex: 'CX',
  antigravity: 'AG',
  opencode: 'OC',
}

export const providerColor: Record<AgentType, string> = {
  claude: 'var(--family-anthropic)',
  codex: 'var(--family-openai)',
  antigravity: 'var(--family-google)',
  opencode: 'var(--family-unknown)',
}
