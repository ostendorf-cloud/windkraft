// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { formatActivityCount } from '../shared/activity.ts'

describe('landing activity', () => {
  it('rounds down to tens, keeps small counts, and uses the active locale', () => {
    expect(formatActivityCount(384, 'en-US')).toBe('380+')
    expect(formatActivityCount(1234, 'de-DE')).toBe('1.230+')
    expect(formatActivityCount(7, 'en-US')).toBe('7')
    expect(formatActivityCount(0, 'en-US')).toBe('')
    expect(formatActivityCount(undefined, 'en-US')).toBe('')
  })
})
