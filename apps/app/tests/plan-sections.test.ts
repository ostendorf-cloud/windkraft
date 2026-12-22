// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { extractSection, isNone, overlapOf } from '../app/utils/plan-sections'

const heading = 'Overlap with other tasks'

describe('extractSection', () => {
  it('finds a section at level two', () => {
    const plan =
      '## Goal\n\nDo it.\n\n## Overlap with other tasks\n\n- #29 changes the same file.\n\n## Assumptions\n\n- None.'
    expect(extractSection(plan, heading)).toBe('- #29 changes the same file.')
  })

  it('finds a section at level three and ends it at a heading of the same or a higher level', () => {
    const plan =
      '## Plan\n\n### Overlap with other tasks\n\nTask #5.\n\n#### Detail\n\nMore.\n\n### Assumptions\n\nx'
    expect(extractSection(plan, heading)).toBe('Task #5.\n\n#### Detail\n\nMore.')
    expect(extractSection('### Overlap with other tasks\n\nA.\n\n## Next\n\nB.', heading)).toBe('A.')
  })

  it('ignores bold markers and case', () => {
    expect(extractSection('## **Overlap with other tasks**\n\nTask #5.', heading)).toBe('Task #5.')
    expect(extractSection('## overlap WITH other Tasks\n\nTask #5.', heading)).toBe('Task #5.')
  })

  it('gives nothing for a missing or empty section', () => {
    expect(extractSection('## Goal\n\nText.', heading)).toBeUndefined()
    expect(extractSection('## Overlap with other tasks\n\n## Assumptions\n\nx', heading)).toBeUndefined()
  })

  it('does not take a heading inside a code block', () => {
    expect(extractSection('```\n## Overlap with other tasks\n\nx\n```', heading)).toBeUndefined()
  })
})

describe('isNone and overlapOf', () => {
  it('treats "None." as empty', () => {
    expect(isNone('None.')).toBe(true)
    expect(isNone('**none**')).toBe(true)
    expect(isNone(undefined)).toBe(true)
    expect(isNone('None, but see #5.')).toBe(false)
  })

  it('returns the overlap only when it names something', () => {
    expect(overlapOf('## Overlap with other tasks\n\nNone.\n\n## Assumptions\n\nx')).toBeUndefined()
    expect(overlapOf('## Overlap with other tasks\n\n- #5 touches the brief.\n')).toBe(
      '- #5 touches the brief.',
    )
    expect(overlapOf(undefined)).toBeUndefined()
  })
})
