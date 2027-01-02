// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { excerptOf } from '../app/utils/excerpt'

describe('excerptOf', () => {
  it('keeps a short text whole', () => {
    expect(excerptOf('One goal.\n\n- first\n- second')).toEqual({
      text: 'One goal.\n\n- first\n- second',
      whole: true,
    })
  })

  it('takes the first paragraph and the start of the first list, and says that there is more', () => {
    const { text, whole } = excerptOf(
      '# Plan\n\nOne goal.\n\n- a\n- b\n- c\n- d\n- e\n\nMore text.\n\n- another list',
    )
    expect(text).toBe('One goal.\n\n- a\n- b\n- c\n- d')
    expect(whole).toBe(false)
  })

  it('cuts a long paragraph at a word and a long word inside it', () => {
    const words = excerptOf('word '.repeat(200))
    expect(words.text).toMatch(/word…$/)
    expect([...words.text].length).toBeLessThanOrEqual(321)
    expect([...excerptOf('x'.repeat(5000)).text].length).toBe(321)
  })

  it('leaves the lines below a point to the whole text', () => {
    expect(excerptOf('- point\n  - below')).toEqual({ text: '- point', whole: false })
  })

  it('is empty for a text without a paragraph or a list', () => {
    expect(excerptOf('```\ncode\n```')).toEqual({ text: '', whole: false })
    expect(excerptOf('')).toEqual({ text: '', whole: true })
  })
})
