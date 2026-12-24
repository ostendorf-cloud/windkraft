// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { windowText } from '../app/utils/runner-hours'

describe('windowText', () => {
  it('writes a row of days as a range and others one by one', () => {
    const days = ['mon', 'tue', 'wed', 'thu', 'fri', 'sun'] as const
    expect(windowText({ days: [...days], from: '18:00', to: '23:00' }, 'en-US')).toBe(
      'Mon–Fri, Sun 18:00–23:00',
    )
    expect(windowText({ days: ['sat', 'sun'], from: '00:00', to: '00:00' }, 'de-DE')).toBe(
      'Sa, So 00:00–00:00',
    )
  })
})
