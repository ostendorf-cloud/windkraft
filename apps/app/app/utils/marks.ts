// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

type AgentType = Schemas['AgentType']

const projectColors = 7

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
  return `var(--series-${(((hash ^ (hash >>> 16)) >>> 0) % projectColors) + 1})`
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
