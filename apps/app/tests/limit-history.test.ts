// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { describe, expect, it } from 'vitest'
import {
  chartAxis,
  chosenAccounts,
  evenUse,
  fiveHourRange,
  historyOf,
  lineParts,
  missingReason,
  resetMarks,
  timeGrid,
  valueAt,
  weekAxisEnd,
  weekRange,
  type LimitSpan,
} from '../app/utils/limit-history'
import { weekMs } from '../app/utils/limit-pace'

const hour = 60 * 60 * 1000
const day = 24 * hour
const now = Date.parse('2026-12-23T12:00:00Z')
const iso = (at: number) => new Date(at).toISOString()

const span = (from: number, to: number, left: number, resetsAt: number | null = null): LimitSpan => ({
  from,
  to,
  left,
  resetsAt,
})

const limit = (
  left: number | null,
  resetsIn: number | null,
  observedAgo = 0,
  unavailable: Schemas['ProviderLimit']['unavailable'] = null,
): Schemas['ProviderLimit'] => ({
  window: 'week',
  left_percent: left,
  resets_at: resetsIn === null ? null : iso(now + resetsIn),
  observed_at: iso(now - observedAgo),
  unavailable,
})

describe('the ranges of the charts', () => {
  const short = { kind: 'series', from: iso(now - day), to: iso(now), bucket: '1h' } as const
  const long = { kind: 'series', from: iso(now - 30 * day), to: iso(now), bucket: '1d' } as const

  it('shows at least a week of the weekly limit for a preset, two dates as they are', () => {
    expect(weekRange(short, true)).toEqual({ from: now - weekMs, to: now })
    expect(weekRange(long, true)).toEqual({ from: now - 30 * day, to: now })
    expect(weekRange(short, false)).toEqual({ from: now - day, to: now })
  })

  it('shows at most 7 days of the five hour limit and says so', () => {
    expect(fiveHourRange(short)).toEqual({ from: now - day, to: now, cut: false })
    expect(fiveHourRange(long)).toEqual({ from: now - weekMs, to: now, cut: true })
  })

  it('includes the last day of a daily range', () => {
    expect(weekRange({ kind: 'report', from: '2026-10-01', to: '2026-12-01' }, false)).toEqual({
      from: Date.parse('2026-10-01T00:00:00Z'),
      to: Date.parse('2026-12-02T00:00:00Z'),
    })
  })

  it('reaches on to the latest coming reset when the range is current', () => {
    const limits = [limit(10, 2 * day), limit(10, 5 * day), limit(10, -day), undefined]
    expect(weekAxisEnd({ from: now - weekMs, to: now }, limits, now)).toBe(now + 5 * day)
    expect(weekAxisEnd({ from: now - weekMs, to: now - day }, limits, now)).toBe(now - day)
  })

  it('does not reach to a reset more than 7 days ahead', () => {
    const range = { from: now - weekMs, to: now }
    const limits = [limit(10, 2 * day), limit(10, weekMs + hour), limit(10, 36_500 * day)]
    expect(weekAxisEnd(range, limits, now)).toBe(now + 2 * day)
    expect(chartAxis(range, null, limits.slice(1), now)).toEqual(range)
  })
})

describe('the axis', () => {
  const asked = { from: now - day, to: now }

  it('holds the lines of the range before while the next one loads', () => {
    expect(chartAxis(asked, { from: now - 30 * day, to: now }, [], now)).toEqual({
      from: now - 30 * day,
      to: now,
    })
    expect(chartAxis(asked, null, [], now)).toEqual(asked)
  })

  it('reaches on to the coming reset', () => {
    expect(chartAxis(asked, asked, [limit(10, day)], now)).toEqual({ from: now - day, to: now + day })
  })
})

describe('the line', () => {
  it('is horizontal, joins spans that touch by a step and leaves a gap', () => {
    expect(lineParts([span(0, 10, 80), span(10, 20, 60), span(30, 40, 50)])).toEqual([
      [
        [0, 80],
        [10, 80],
        [10, 60],
        [20, 60],
      ],
      [
        [30, 50],
        [40, 50],
      ],
    ])
  })

  it('draws no slope at a reset', () => {
    for (const part of lineParts([span(0, 10, 0, 10), span(12, 20, 100, 500)])) {
      for (let i = 1; i < part.length; i++) {
        const [at, left] = part[i]!
        expect(at === part[i - 1]![0] || left === part[i - 1]![1]).toBe(true)
      }
    }
  })

  it('has a value only inside a span', () => {
    const spans = [span(0, 10, 80), span(20, 30, 0)]
    expect([0, 9, 10, 15, 20].map((at) => valueAt(spans, at))).toEqual([80, 80, null, null, 0])
  })
})

describe('the resets', () => {
  it('marks a passed reset from the last known value, once', () => {
    const spans = [span(0, 10, 70, 100), span(10, 90, 40, 100), span(110, 120, 100, 900)]
    expect(resetMarks(spans, 500)).toEqual([{ at: 100, left: 40 }])
  })

  it('marks a reset that moved early where it happened', () => {
    const spans = [span(0, 40, 30, 100), span(40, 60, 30, 70), span(80, 90, 100, 900)]
    expect(resetMarks(spans, 500)).toEqual([{ at: 70, left: 30 }])
  })

  it('does not mark a reset that is still to come or one a later reading ran past', () => {
    expect(resetMarks([span(0, 10, 70, 100)], 50)).toEqual([])
    expect(resetMarks([span(0, 10, 70, 100), span(10, 20, 100, 900)], 500)).toEqual([])
    expect(resetMarks([span(0, 10, 70)], 500)).toEqual([])
  })
})

describe('even use', () => {
  const current = { from: now - weekMs, to: now }

  it('runs from the start of the week to the reset', () => {
    expect(evenUse(limit(50, day), current, now)).toEqual({ from: now + day - weekMs, to: now + day })
  })

  it('is not drawn for a past range, a passed reset or one more than 7 days ahead', () => {
    expect(evenUse(limit(50, day), { from: now - weekMs, to: now - day }, now)).toBeNull()
    expect(evenUse(limit(50, -day), current, now)).toBeNull()
    expect(evenUse(limit(50, weekMs + hour), current, now)).toBeNull()
  })
})

describe('the accounts', () => {
  it('keeps the seven with the least left over both windows and counts the rest', () => {
    const week = new Map([...Array(9).keys()].map((n) => [`a${n}`, [span(0, 1, 90 - n)]]))
    const five = new Map([['a0', [span(0, 1, 1)]]])
    expect(chosenAccounts([week, five])).toEqual({
      shown: ['a0', 'a8', 'a7', 'a6', 'a5', 'a4', 'a3'],
      hidden: 2,
    })
  })

  it('reads one window of the answer, of one account when the filter names one', () => {
    const data: Schemas['LimitActivity'] = {
      from: iso(0),
      to: iso(day),
      accounts: ['a', 'b'].map((account) => ({
        account,
        windows: [
          { window: 'week', spans: [{ from: iso(0), to: iso(hour), left_percent: 5, resets_at: null }] },
        ],
      })),
    }
    expect([...historyOf(data, 'week').keys()]).toEqual(['a', 'b'])
    expect(historyOf(data, 'week', 'b')).toEqual(new Map([['b', [span(0, hour, 5)]]]))
    expect(historyOf(data, 'five_hour').size).toBe(0)
  })

  it('says why an account has no line', () => {
    expect(missingReason(undefined)).toBe('notListed')
    expect(missingReason(limit(5, day))).toBe('noneInRange')
    expect(missingReason(limit(null, null, 0, 'api_key'))).toBe('api_key')
  })
})

describe('the grid of the marker and the table', () => {
  it.each([
    [day, 15 * 60 * 1000],
    [8 * day, hour],
    [31 * day, 6 * hour],
    [90 * day, day],
  ])('steps a range of %d ms by %d ms', (length, step) => {
    const grid = timeGrid({ from: 0, to: length })
    expect(grid.centers[1]! - grid.centers[0]!).toBe(step)
    expect(grid.end).toBe(length)
  })
})
