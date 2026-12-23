// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import { limitForecast, limitLength, limitOutlook, weekMs } from '../app/utils/limit-pace'
import { contrast, hexToRgb } from '../app/utils/terminal-palette'

const minute = 60 * 1000
const hour = 60 * minute
const day = 24 * hour
const now = Date.parse('2026-12-23T12:00:00Z')
const iso = (at: number) => new Date(at).toISOString()

const limit = (
  window: string,
  left: number | null,
  resetsIn: number | null,
  observedAgo = 0,
): Schemas['ProviderLimit'] => ({
  window,
  left_percent: left,
  resets_at: resetsIn === null ? null : iso(now + resetsIn),
  observed_at: iso(now - observedAgo),
  unavailable: left === null ? 'not_reported' : null,
})

describe('the length of a window', () => {
  it.each([
    ['week', 'codex', 'week'],
    ['five_hour', 'codex', 'five_hour'],
    ['model:opus', 'claude', 'week'],
    ['model:gemini 5h', 'antigravity', 'five_hour'],
    ['model:gemini weekly', 'antigravity', 'week'],
    ['model:gemini', 'antigravity', null],
    ['model:gpt', 'codex', null],
    ['model:other weekly', 'opencode', null],
  ] as const)('%s of %s is %s', (window, provider, length) => {
    expect(limitLength(window, provider)).toBe(length)
  })

  it('gives a limit of an unknown length no color, also when it is used up', () => {
    expect(limitOutlook(limit('model:gpt', 0, day), 'codex', now)).toEqual({
      length: null,
      forecast: { kind: 'none' },
      pace: null,
    })
  })
})

// `gap` is how long before the reset the limit is used up. Half of the window is over, so the rest `left`
// runs out after `half * left / (100 - left)`, and the gap is what is missing to the half that is ahead.
const windows = [
  { window: 'week', length: weekMs, tooEarly: 12 * hour, soon: day },
  { window: 'five_hour', length: 5 * hour, tooEarly: 30 * minute, soon: hour },
]

describe.each(windows)('the pace of the $window limit', ({ window, length, tooEarly, soon }) => {
  const half = length / 2
  const outlook = (left: number | null, resetsIn: number | null = half, observedAgo = 0) =>
    limitOutlook(limit(window, left, resetsIn, observedAgo), 'claude', now)
  const leftFor = (gap: number) => (100 * (half - gap)) / (2 * half - gap)

  it('lasts at even use, and with nothing used', () => {
    for (const left of [50, 100]) {
      expect(outlook(left)).toMatchObject({ forecast: { kind: 'lasts' }, pace: null })
    }
  })

  it('is yellow up to the border and red above it', () => {
    expect(outlook(leftFor(soon / 2)).pace).toBe('soon')
    expect(outlook(leftFor(soon - 1000)).pace).toBe('soon')
    expect(outlook(leftFor(soon + 1000)).pace).toBe('early')
  })

  it('counts exactly the border as yellow', () => {
    // Three quarters are used in the time that leaves exactly this gap.
    const resetsIn = (length + 3 * soon) / 4
    expect(outlook(25, resetsIn)).toMatchObject({
      forecast: { kind: 'runsOut', at: now + resetsIn - soon },
      pace: 'soon',
    })
  })

  it('says nothing yet in the first part of the window', () => {
    expect(outlook(10, length - tooEarly + 1000)).toMatchObject({
      forecast: { kind: 'tooEarly' },
      pace: null,
    })
    expect(outlook(10, length - tooEarly).forecast.kind).toBe('runsOut')
  })

  it('is red with nothing left, also early in the window', () => {
    expect(outlook(0)).toMatchObject({ forecast: { kind: 'usedUp' }, pace: 'early' })
    expect(outlook(0, length - minute).pace).toBe('early')
  })

  it.each([
    ['no value', null, half, 0],
    ['no reset time', 50, null, 0],
    ['a reset that passed', 50, -minute, 0],
    ['a reset further ahead than the length', 50, length + minute, 0],
    ['a reading older than 6 hours', 0, half, 6 * hour + 1],
  ])('gives none with %s', (_, left, resetsIn, observedAgo) => {
    expect(outlook(left, resetsIn, observedAgo)).toMatchObject({ forecast: { kind: 'none' }, pace: null })
  })

  it('gives none without a limit', () => {
    expect(limitForecast(undefined, 'claude', now)).toEqual({ kind: 'none' })
  })
})

describe('an older reading', () => {
  it('counts from now, so that it never names a time in the past', () => {
    // Read 3 hours ago, 1 hour after the window began. Counted from the reading it would have run out
    // almost 3 hours ago.
    const forecast = limitForecast(limit('five_hour', 10, hour, 3 * hour), 'claude', now)
    expect(forecast.kind).toBe('runsOut')
    expect(forecast.kind === 'runsOut' && forecast.at).toBeGreaterThan(now)
  })
})

describe('the yellow', () => {
  const css = readFileSync(new URL('../app/assets/css/app.css', import.meta.url), 'utf8')

  it('is readable on white in light: 4.5:1', () => {
    const color = /--pace-soon:\s*(#[0-9a-fA-F]{6});/.exec(css)![1]!
    expect(contrast(hexToRgb(color), hexToRgb('#ffffff'))).toBeGreaterThanOrEqual(4.5)
  })
})
