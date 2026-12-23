// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { UsageRange } from './usage-report'

// The calculation of the two limit charts of the usage page: what was left of the weekly and of the five
// hour limit of each account. Every time is in milliseconds.

type Limit = Schemas['ProviderLimit']

export type LimitWindowName = 'week' | 'five_hour'

const minuteMs = 60 * 1000
const hourMs = 60 * minuteMs
const dayMs = 24 * hourMs
/** The programs report only the end of a week. */
export const weekMs = 7 * dayMs
/** A reading older than this says nothing about now, as for the server. */
const maxAgeMs = 6 * hourMs
/** Before this much of a week has passed, one percent would give a wild date. */
const earliestForecastMs = 12 * hourMs
/** At most this many accounts have a line: there are as many colors. */
export const maxLimitLines = 7

export interface TimeSpan {
  from: number
  to: number
}

export interface LimitSpan extends TimeSpan {
  left: number
  resetsAt: number | null
}

/** The start and the exclusive end of a range of the page. A daily range includes its last day. */
function rangeBounds(range: UsageRange): TimeSpan {
  if (range.kind === 'series') return { from: Date.parse(range.from), to: Date.parse(range.to) }
  return { from: Date.parse(`${range.from}T00:00:00Z`), to: Date.parse(`${range.to}T00:00:00Z`) + dayMs }
}

/** The range of the week chart: the chosen one, for a preset at least the last 7 days. */
export function weekRange(range: UsageRange, preset: boolean): TimeSpan {
  const { from, to } = rangeBounds(range)
  return { from: preset ? Math.min(from, to - weekMs) : from, to }
}

/** The range of the five hour chart: the chosen one, at most its last 7 days. `cut` says it is shorter. */
export function fiveHourRange(range: UsageRange): TimeSpan & { cut: boolean } {
  const { from, to } = rangeBounds(range)
  const cut = to - from > weekMs
  return { from: cut ? to - weekMs : from, to, cut }
}

/** The spans of one window by account, in the order of time. */
export function historyOf(
  data: Schemas['LimitActivity'] | null | undefined,
  window: LimitWindowName,
  only?: string | null,
): Map<string, LimitSpan[]> {
  const out = new Map<string, LimitSpan[]>()
  for (const account of data?.accounts ?? []) {
    if (only && account.account !== only) continue
    const spans = account.windows.find((w) => w.window === window)?.spans ?? []
    if (spans.length === 0) continue
    out.set(
      account.account,
      spans.map((s) => ({
        from: Date.parse(s.from),
        to: Date.parse(s.to),
        left: s.left_percent,
        resetsAt: s.resets_at === null ? null : Date.parse(s.resets_at),
      })),
    )
  }
  return out
}

/**
 * The accounts that get a line: at most seven, the ones with the least left over both windows. Their order
 * gives each one its color, the same in both charts.
 */
export function chosenAccounts(histories: readonly ReadonlyMap<string, readonly LimitSpan[]>[]): {
  shown: string[]
  hidden: number
} {
  const least = new Map<string, number>()
  for (const history of histories) {
    for (const [account, spans] of history) {
      least.set(account, Math.min(least.get(account) ?? 100, ...spans.map((s) => s.left)))
    }
  }
  const sorted = [...least.keys()].sort((a, b) => least.get(a)! - least.get(b)! || a.localeCompare(b))
  return { shown: sorted.slice(0, maxLimitLines), hidden: Math.max(0, sorted.length - maxLimitLines) }
}

/**
 * The parts of a line as points of time and value: horizontal over each span, two spans that touch joined
 * by a vertical step. Everything else is a gap, so no slope is ever drawn between two readings.
 */
export function lineParts(spans: readonly LimitSpan[]): [at: number, left: number][][] {
  const parts: [number, number][][] = []
  let end: number | null = null
  for (const span of spans) {
    if (end === null || span.from > end) parts.push([])
    parts.at(-1)!.push([span.from, span.left], [span.to, span.left])
    end = span.to
  }
  return parts
}

/**
 * The resets to mark, each with the last value known before it. A reset counts only when it has passed and
 * no later reading of the window began before it: a reset that moved is marked where it happened.
 */
export function resetMarks(spans: readonly LimitSpan[], now: number): { at: number; left: number }[] {
  return spans.flatMap((span, i) => {
    const at = span.resetsAt
    const next = spans[i + 1]
    if (at === null || at > now || (next && next.from < at)) return []
    return [{ at, left: span.left }]
  })
}

export type Forecast =
  | { kind: 'runsOut'; at: number; resetsAt: number }
  | { kind: 'lasts'; resetsAt: number }
  | { kind: 'usedUp'; resetsAt: number }
  | { kind: 'tooEarly' }
  | { kind: 'none' }

/** The reset of the week that runs now, or `null` when it is not known or more than 7 days ahead. */
function currentReset(limit: Limit | undefined, now: number): number | null {
  if (!limit?.resets_at) return null
  const at = Date.parse(limit.resets_at)
  return at > now && at - now <= weekMs ? at : null
}

/**
 * Whether the week lasts, from the last reading: the average use since the week began, carried on evenly.
 */
export function forecast(limit: Limit | undefined, now: number): Forecast {
  const resetsAt = currentReset(limit, now)
  const left = limit?.left_percent
  if (!limit || resetsAt === null || left === null || left === undefined) return { kind: 'none' }
  const observed = Date.parse(limit.observed_at)
  if (now - observed > maxAgeMs) return { kind: 'none' }
  if (left === 0) return { kind: 'usedUp', resetsAt }
  const elapsed = observed - (resetsAt - weekMs)
  if (elapsed < earliestForecastMs) return { kind: 'tooEarly' }
  const used = 100 - left
  const at = used > 0 ? observed + (left * elapsed) / used : Infinity
  return at < resetsAt ? { kind: 'runsOut', at, resetsAt } : { kind: 'lasts', resetsAt }
}

/**
 * The line of even use of the current week, from 100 percent at its start to 0 at its reset, or `null`
 * when the range does not reach the present.
 */
export function evenUse(limit: Limit | undefined, range: TimeSpan, now: number): TimeSpan | null {
  const to = currentReset(limit, now)
  return to === null || range.to < now ? null : { from: to - weekMs, to }
}

/**
 * The end of the time axis of the week chart: on to the latest reset of the running weeks when the range is
 * current. A reset further ahead would stretch the axis, and with it the table, without bound.
 */
export function weekAxisEnd(range: TimeSpan, limits: readonly (Limit | undefined)[], now: number): number {
  if (range.to < now) return range.to
  return Math.max(range.to, ...limits.flatMap((l) => currentReset(l, now) ?? []))
}

/**
 * The axis of a chart. While the next range loads, the lines are those of the answer before, so the axis
 * starts where that answer starts and no line leaves it.
 */
export function chartAxis(
  asked: TimeSpan,
  answered: TimeSpan | null,
  limits: readonly (Limit | undefined)[],
  now: number,
): TimeSpan {
  const drawn = answered ?? asked
  return { from: drawn.from, to: Math.max(drawn.to, weekAxisEnd(asked, limits, now)) }
}

/**
 * The times the marker and the table read: the centers of equal steps over the axis, 15 minutes up to 1
 * day, 1 hour up to 8 days, 6 hours up to 31 days, else 1 day. `end` is where the last step ends.
 */
export function timeGrid(range: TimeSpan): { centers: number[]; end: number } {
  const length = range.to - range.from
  const step =
    length <= dayMs ? 15 * minuteMs : length <= 8 * dayMs ? hourMs : length <= 31 * dayMs ? 6 * hourMs : dayMs
  const count = Math.max(1, Math.ceil(length / step))
  return {
    centers: Array.from({ length: count }, (_, i) => range.from + step * (i + 0.5)),
    end: range.from + step * count,
  }
}

/** The value at a time, or `null` in a gap. */
export function valueAt(spans: readonly LimitSpan[], at: number): number | null {
  return spans.find((s) => s.from <= at && at < s.to)?.left ?? null
}

/**
 * Why an account has no line: the window is not in its last reading, the reading names a reason, or it has
 * a value but the range holds none.
 */
export type MissingReason = 'notListed' | 'noneInRange' | Schemas['ProviderLimitUnavailable']

export function missingReason(limit: Limit | undefined): MissingReason {
  if (!limit) return 'notListed'
  if (limit.left_percent !== null) return 'noneInRange'
  return limit.unavailable ?? 'not_reported'
}
