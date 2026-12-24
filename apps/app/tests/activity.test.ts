// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import {
  activityGroups,
  activityRange,
  activitySlots,
  activityStarts,
  activityView,
  activityViews,
  countTop,
  endingSlots,
  otherKey,
  slotsToday,
  utcTickLines,
  utcTime,
} from '../app/utils/activity'

const now = new Date('2026-12-22T10:07:00Z')

describe('utcTime', () => {
  it('names a moment in UTC, and a day without a time', () => {
    expect(utcTime('en-US', '2026-12-21T22:15:00Z')).toMatch(/^12\/21\/26, 10:15\sPM$/)
    expect(utcTime('en-US', '2026-12-21T22:15:00Z', true)).toBe('12/21/26')
  })
})

describe('utcTickLines', () => {
  const at = '2026-12-21T22:15:00Z'

  it('puts the date and the time of a moment in UTC on two lines', () => {
    const [date, time] = utcTickLines('en-US', at)
    expect(date).toBe('12/21/26')
    expect(time).toMatch(/^10:15\sPM$/)
    expect(utcTickLines('de-DE', at)).toEqual(['21.12.26', '22:15'])
  })

  it('gives a day without a time', () => {
    expect(utcTickLines('en-US', at, true)).toEqual(['12/21/26'])
    expect(utcTickLines('de-DE', at, true)).toEqual(['21.12.26'])
  })
})

describe('activityRange', () => {
  it('ends a preset with the bucket that runs now', () => {
    expect(activityRange({ preset: '24h' }, now)).toEqual({
      from: '2026-12-21T10:15:00.000Z',
      to: '2026-12-22T10:15:00.000Z',
      bucket: '15m',
    })
    expect(activityRange({ preset: '7d' }, now)?.bucket).toBe('1h')
    expect(activityRange({ preset: '30d' }, now)?.bucket).toBe('6h')
    expect(activityRange({ preset: '90d' }, now)?.bucket).toBe('1d')
    expect(activityStarts(activityRange({ preset: '24h' }, now)!)).toHaveLength(96)
  })

  it('takes whole UTC days of a custom range and refuses a wrong one', () => {
    expect(activityRange({ from: '2026-12-01', to: '2026-12-01' }, now)).toEqual({
      from: '2026-12-01T00:00:00.000Z',
      to: '2026-12-02T00:00:00.000Z',
      bucket: '15m',
    })
    expect(activityRange({ from: '2026-10-01', to: '2026-12-01' }, now)?.bucket).toBe('1d')
    expect(activityRange({ from: '2026-12-02', to: '2026-12-01' }, now)).toBeNull()
  })
})

const at = (minutes: number) => new Date(Date.parse('2026-12-22T00:00:00Z') + minutes * 60_000).toISOString()
const point = (key: string, seconds: number, start = at(0)) => ({
  start,
  key,
  label: key,
  run_seconds: seconds,
  average: seconds / 900,
  peak: 1,
})

describe('the groups of the activity', () => {
  const points = ['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i'].map((key, i) => point(key, 900 - i * 10))

  it('gives the seven largest a color and folds the rest', () => {
    const groups = activityGroups(points)
    expect(groups.map((g) => g.key)).toEqual(['a', 'b', 'c', 'd', 'e', 'f', 'g', otherKey])
    expect(new Set(groups.map((g) => g.color)).size).toBe(8)
    expect(activityGroups(points.slice(0, 7))).toHaveLength(7)
  })

  it('adds the averages of the folded groups and gives them no peak', () => {
    const range = { from: at(0), to: at(30), bucket: '15m' as const }
    const [first, second] = activitySlots({
      ...range,
      buckets: [{ start: at(0), run_seconds: 0, average: 9, peak: 4 }],
      points,
    })
    expect(first!.values[otherKey]).toBeCloseTo((830 + 820) / 900)
    expect(first!.peaks[otherKey]).toBeUndefined()
    expect(first!.peaks.a).toBe(1)
    expect([first!.average, first!.peak]).toEqual([9, 4])
    expect(second).toMatchObject({ values: {}, average: 0, peak: 0 })
  })
})

describe('endingSlots', () => {
  it('has every ending in every bucket', () => {
    const range = { from: at(0), to: at(30), bucket: '15m' as const }
    const slots = endingSlots({
      ...range,
      points: [{ start: at(15), done: 2, sent_back: 1, failed: 0, timeout: 3, other: 0 }],
    })
    expect(slots[0]!.values).toEqual({ done: 0, sentBack: 0, failed: 0, timeout: 0, other: 0 })
    expect(slots[1]!.values).toEqual({ done: 2, sentBack: 1, failed: 0, timeout: 3, other: 0 })
  })
})

describe('slotsToday', () => {
  const runner = (id: string, enabled: boolean, ...slots: number[]) => ({
    id,
    enabled,
    capacity: slots.map((n) => ({ slots: n }) as never),
  })
  const runners = [runner('a', true, 2, 1), runner('b', false, 5), runner('c', true, 3)]

  it('sums the enabled runners, or the chosen one', () => {
    expect(slotsToday(runners, null)).toBe(6)
    expect(slotsToday(runners, 'c')).toBe(3)
    expect(slotsToday(runners, 'b')).toBe(0)
  })
})

describe('countTop', () => {
  it('leaves a whole number in the middle', () => {
    expect(countTop(0)).toBe(2)
    expect(countTop(6)).toBe(8)
    expect(countTop(1)).toBe(2)
  })
})

describe('activityView', () => {
  it('takes the views of the URL and falls back to Runs', () => {
    expect(activityViews).toEqual(['runs', 'results', 'hold-ups', 'orchestrator'])
    expect(activityView('orchestrator')).toBe('orchestrator')
    expect(activityView('other')).toBe('runs')
    expect(activityView(null)).toBe('runs')
  })
})
