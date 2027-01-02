// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { initialsOf, projectColor } from '../app/utils/marks'

describe('initialsOf', () => {
  it('takes the first letters of two words, else two letters of one', () => {
    expect(initialsOf('shop-api')).toBe('SA')
    expect(initialsOf('infrastructure')).toBe('IN')
    expect(initialsOf('Österreich')).toBe('ÖS')
    expect(initialsOf('')).toBe('?')
  })
})

describe('projectColor', () => {
  it('is the same for a name on every page, and not the same for all names', () => {
    expect(projectColor('shop-api')).toBe('var(--series-2)')
    expect(projectColor('infrastructure')).toBe('var(--series-1)')
    const names = Array.from({ length: 40 }, (_, n) => `project-${n}`)
    expect(new Set(names.map(projectColor)).size).toBe(7)
    for (const name of names) expect(projectColor(name)).toMatch(/^var\(--series-[1-7]\)$/)
  })
})
