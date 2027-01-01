// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { StackBucket } from './chart'
import { rangeDays, rangeIsValid } from './usage-report.ts'

type Activity = Schemas['RunActivity']
type Endings = Schemas['RunEndings']
export type RunGroupBy = Schemas['RunGroupBy']

export const activityPresets = ['24h', '7d', '30d', '90d', 'custom'] as const
export type ActivityPreset = (typeof activityPresets)[number]
export const defaultActivityPreset: ActivityPreset = '24h'

export function isActivityPreset(value: string | null | undefined): value is ActivityPreset {
  return (activityPresets as readonly string[]).includes(value ?? '')
}

export const runGroups = ['runner', 'account', 'step'] as const satisfies readonly RunGroupBy[]

export function isRunGroup(value: string | null | undefined): value is RunGroupBy {
  return (runGroups as readonly string[]).includes(value ?? '')
}

export type ActivityBucket = '15m' | '1h' | '6h' | '1d'

export interface ActivityRange {
  from: string
  to: string
  bucket: ActivityBucket
}

/** The range an answer covers. It trails the chosen one while the next answer loads. */
export type AnsweredRange = Pick<Activity, 'from' | 'to' | 'bucket'>

const hourMs = 60 * 60 * 1000
const dayMs = 24 * hourMs

export const activityBucketMs: Record<Activity['bucket'], number> = {
  '5m': hourMs / 12,
  '15m': hourMs / 4,
  '1h': hourMs,
  '6h': 6 * hourMs,
  '1d': dayMs,
}

/** The presets with their length and bucket. The command line tool reads the same. */
const presets: Record<Exclude<ActivityPreset, 'custom'>, { length: number; bucket: ActivityBucket }> = {
  '24h': { length: dayMs, bucket: '15m' },
  '7d': { length: 7 * dayMs, bucket: '1h' },
  '30d': { length: 30 * dayMs, bucket: '6h' },
  '90d': { length: 90 * dayMs, bucket: '1d' },
}

/**
 * The range of the switch: a preset ends with the bucket that runs now, a custom range is whole UTC days
 * with the bucket that fits their number. `null` for a custom range that is not valid.
 */
export function activityRange(
  choice: { preset: Exclude<ActivityPreset, 'custom'> } | { from: string; to: string },
  now: Date,
): ActivityRange | null {
  if ('preset' in choice) {
    const { length, bucket } = presets[choice.preset]
    const size = activityBucketMs[bucket]
    const to = (Math.floor(now.getTime() / size) + 1) * size
    return { from: new Date(to - length).toISOString(), to: new Date(to).toISOString(), bucket }
  }
  const days = rangeDays(choice.from, choice.to)
  if (days === null || !rangeIsValid(choice.from, choice.to)) return null
  const bucket: ActivityBucket = days <= 1 ? '15m' : days <= 7 ? '1h' : days <= 30 ? '6h' : '1d'
  const start = Date.parse(`${choice.from}T00:00:00Z`)
  return {
    from: new Date(start).toISOString(),
    to: new Date(start + days * dayMs).toISOString(),
    bucket,
  }
}

/** A moment in UTC, as every time of the page, so an alert and a bar can be matched. */
export function utcTime(locale: string, at: number | string, dayOnly = false): string {
  return new Intl.DateTimeFormat(locale, {
    dateStyle: 'short',
    ...(dayOnly ? {} : { timeStyle: 'short' }),
    timeZone: 'UTC',
  }).format(new Date(at))
}

/** A moment at the time axis of a graph in UTC: the date, and the time on a second line. */
export function utcTickLines(locale: string, at: number | string, dayOnly = false): string[] {
  const date = utcTime(locale, at, true)
  if (dayOnly) return [date]
  return [date, new Intl.DateTimeFormat(locale, { timeStyle: 'short', timeZone: 'UTC' }).format(new Date(at))]
}

/** The start of every bucket of the range, also the ones without a run. */
export function activityStarts(range: AnsweredRange): number[] {
  const out: number[] = []
  const end = Date.parse(range.to)
  for (let at = Date.parse(range.from); at < end; at += activityBucketMs[range.bucket]) out.push(at)
  return out
}

/** At most this many groups have a color of their own. The rest is "Other". */
export const maxGroups = 7
/** The key of the folded groups. No key of the server starts with `@other`. */
export const otherKey = '@other'

export interface ActivityGroup {
  key: string
  /** The name of the server: empty for a run without an account and for the folded groups. */
  label: string
  color: string
}

/** The groups of the points, the ones with the most run time first, folded into "Other" after seven. */
export function activityGroups(points: Activity['points']): ActivityGroup[] {
  const byKey = new Map<string, { label: string; seconds: number }>()
  for (const point of points) {
    const group = byKey.get(point.key) ?? { label: point.label, seconds: 0 }
    group.seconds += point.run_seconds
    byKey.set(point.key, group)
  }
  const sorted = [...byKey].sort(([a, x], [b, y]) => y.seconds - x.seconds || a.localeCompare(b))
  const own = sorted
    .slice(0, maxGroups)
    .map(([key, group], i) => ({ key, label: group.label, color: `var(--series-${i + 1})` }))
  if (sorted.length <= maxGroups) return own
  return [...own, { key: otherKey, label: '', color: 'var(--series-other)' }]
}

/** The values of one bucket of the activity chart. A peak is missing for the folded groups. */
export interface ActivitySlot extends StackBucket {
  peaks: Record<string, number>
  /** The average and the peak over all groups. */
  average: number
  peak: number
}

/** The average of each group in each bucket of the range. */
export function activitySlots(data: AnsweredRange & Pick<Activity, 'buckets' | 'points'>): ActivitySlot[] {
  const own = new Set(activityGroups(data.points).map((g) => g.key))
  const slots = new Map<number, ActivitySlot>(
    activityStarts(data).map((at) => [at, { at, values: {}, peaks: {}, average: 0, peak: 0 }]),
  )
  for (const bucket of data.buckets) {
    const slot = slots.get(Date.parse(bucket.start))
    if (!slot) continue
    slot.average = bucket.average
    slot.peak = bucket.peak
  }
  for (const point of data.points) {
    const slot = slots.get(Date.parse(point.start))
    if (!slot) continue
    const key = own.has(point.key) ? point.key : otherKey
    slot.values[key] = (slot.values[key] ?? 0) + point.average
    // The peaks of several groups do not add up, so the folded ones have none.
    if (key !== otherKey) slot.peaks[key] = point.peak
  }
  return [...slots.values()]
}

/** The endings in the order of the stack from the bottom, with the token of their color. */
export const endingSeries = [
  { key: 'done', field: 'done', color: 'var(--ending-done)' },
  { key: 'sentBack', field: 'sent_back', color: 'var(--ending-sent-back)' },
  { key: 'failed', field: 'failed', color: 'var(--ending-failed)' },
  { key: 'timeout', field: 'timeout', color: 'var(--ending-timeout)' },
  { key: 'other', field: 'other', color: 'var(--ending-other)' },
] as const

/** The count of each ending in each bucket of the range. */
export function endingSlots(data: AnsweredRange & Pick<Endings, 'points'>): StackBucket[] {
  const byStart = new Map(data.points.map((p) => [Date.parse(p.start), p]))
  return activityStarts(data).map((at) => {
    const point = byStart.get(at)
    return { at, values: Object.fromEntries(endingSeries.map((s) => [s.key, point?.[s.field] ?? 0])) }
  })
}

/** The number of runs that can be live at once today: the slots of the enabled runners, or of the chosen one. */
export function slotsToday(
  runners: Pick<Schemas['Runner'], 'id' | 'enabled' | 'capacity'>[],
  chosen: string | null,
): number {
  return runners
    .filter((r) => r.enabled && (!chosen || r.id === chosen))
    .flatMap((r) => r.capacity)
    .reduce((sum, c) => sum + c.slots, 0)
}

/** A top of the axis with a whole number in the middle, so the ticks of a count read well. */
export function countTop(largest: number): number {
  return Math.max(2, 2 * Math.ceil((largest * 1.05) / 2))
}

/** The views of the Activity page. The first one is the default. */
export const activityViews = ['runs', 'results', 'hold-ups', 'orchestrator'] as const
export type ActivityView = (typeof activityViews)[number]

export function activityView(value: string | null | undefined): ActivityView {
  return activityViews.find((view) => view === value) ?? 'runs'
}
