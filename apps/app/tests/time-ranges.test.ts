// SPDX-License-Identifier: Elastic-2.0

import { expect, it } from 'vitest'
import { activityRange, activityStarts } from '../app/utils/activity'
import { seriesWindow } from '../app/utils/overview'
import { lastDays } from '../app/utils/time-ranges'
import { bucketStarts, rangeFor } from '../app/utils/usage-report'

const midnight = Date.UTC(2026, 1, 1)
it.each([-1, 0, 1])('rounds each view at midnight plus %i ms', (offset) => {
  const now = new Date(midnight + offset)
  const usage = rangeFor({ preset: '7d' }, now)!
  const activity = activityRange({ preset: '7d' }, now)!
  const overview = seriesWindow('7d', now.getTime())
  expect(Date.parse(overview.to)).toBe(midnight + (offset > 0 ? 60000 : 0))
  for (const [range, starts, hours] of [
    [usage, bucketStarts(usage), 6],
    [activity, activityStarts(activity), 1],
  ] as const) {
    const size = hours * 3600000
    expect(Date.parse(range.to)).toBe(midnight + (offset >= 0 ? size : 0))
    expect(starts).toHaveLength(168 / hours)
    expect(starts[0]).toBe(Date.parse(range.from))
    expect(starts.at(-1)).toBe(Date.parse(range.to) - size)
  }
})
it.each([1, 2, 3, 7, 8, 9, 30, 31, 32, 366, 367, 0])('custom range of %i UTC days', (days) => {
  const now = new Date(midnight)
  const dates = lastDays(now, days)
  const usage = rangeFor(dates, now)
  const activity = activityRange(dates, now)
  if (!days || days > 366) {
    expect(usage).toBeNull()
    expect(activity).toBeNull()
    return
  }
  expect(activity?.bucket).toBe(days <= 1 ? '15m' : days <= 7 ? '1h' : days <= 30 ? '6h' : '1d')
  expect(activity?.to).toBe('2026-02-02T00:00:00.000Z')
  if (days > 31) expect(usage).toEqual({ kind: 'report', ...dates })
  else expect(usage).toMatchObject({ bucket: days <= 2 ? '1h' : days <= 8 ? '6h' : '1d', to: activity?.to })
})
