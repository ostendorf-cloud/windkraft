// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

// Whether a limit of an account lasts until its reset, and the color that says so. The status line, the
// Providers page, the Overview and the usage page read it here, so that one limit has one color everywhere.
// Every time is in milliseconds.

type Limit = Schemas['ProviderLimit']
type AgentType = Schemas['AgentType']

/** The two lengths a limit can have. */
export type LimitWindowName = 'week' | 'five_hour'

const minuteMs = 60 * 1000
const hourMs = 60 * minuteMs
/** The programs report only the end of a week. */
export const weekMs = 7 * 24 * hourMs
/** A reading older than this says nothing about now, as for the server. */
const maxAgeMs = 6 * hourMs

/** Per length: how long the window is, how long it is too early to say, and how late still is only yellow. */
const rules: Record<LimitWindowName, { length: number; tooEarly: number; soon: number }> = {
  week: { length: weekMs, tooEarly: 12 * hourMs, soon: 24 * hourMs },
  five_hour: { length: 5 * hourMs, tooEarly: 30 * minuteMs, soon: hourMs },
}

/**
 * The length of a window, or `null` when it is not known. A limit of one model is weekly for Claude and
 * carries its length at the end of its name for Antigravity.
 */
export function limitLength(window: string, provider: AgentType): LimitWindowName | null {
  if (window === 'week' || window === 'five_hour') return window
  if (!window.startsWith('model:')) return null
  if (provider === 'claude') return 'week'
  if (provider !== 'antigravity') return null
  if (window.endsWith(' 5h')) return 'five_hour'
  return window.endsWith(' weekly') ? 'week' : null
}

/** The reset of the window that runs now, or `null` when it is not known or further ahead than its length. */
export function currentReset(limit: Limit | undefined, now: number, length: number = weekMs): number | null {
  if (!limit?.resets_at) return null
  const at = Date.parse(limit.resets_at)
  return at > now && at - now <= length ? at : null
}

export type Forecast =
  | { kind: 'runsOut'; at: number; resetsAt: number }
  | { kind: 'lasts'; resetsAt: number }
  | { kind: 'usedUp'; resetsAt: number }
  | { kind: 'tooEarly' }
  | { kind: 'none' }

/**
 * Whether the limit lasts: the average use since the window began, carried on evenly from now. The last
 * reading holds until the next one, as in the charts.
 */
export function limitForecast(limit: Limit | undefined, provider: AgentType, now: number): Forecast {
  const name = limit ? limitLength(limit.window, provider) : null
  if (!limit || name === null) return { kind: 'none' }
  const rule = rules[name]
  const resetsAt = currentReset(limit, now, rule.length)
  const left = limit.left_percent
  if (resetsAt === null || left === null) return { kind: 'none' }
  if (now - Date.parse(limit.observed_at) > maxAgeMs) return { kind: 'none' }
  if (left === 0) return { kind: 'usedUp', resetsAt }
  const elapsed = now - (resetsAt - rule.length)
  if (elapsed < rule.tooEarly) return { kind: 'tooEarly' }
  const used = 100 - left
  const at = used > 0 ? now + (left * elapsed) / used : Infinity
  return at < resetsAt ? { kind: 'runsOut', at, resetsAt } : { kind: 'lasts', resetsAt }
}

/** `early`: used up long before the reset, red. `soon`: used up shortly before it, yellow. */
export type Pace = 'early' | 'soon'

export function limitPace(forecast: Forecast, length: LimitWindowName | null): Pace | null {
  if (forecast.kind === 'usedUp') return 'early'
  if (forecast.kind !== 'runsOut' || length === null) return null
  return forecast.resetsAt - forecast.at > rules[length].soon ? 'early' : 'soon'
}

/** The length, the forecast and the pace of one limit. */
export function limitOutlook(
  limit: Limit | undefined,
  provider: AgentType,
  now: number,
): { length: LimitWindowName | null; forecast: Forecast; pace: Pace | null } {
  const length = limit ? limitLength(limit.window, provider) : null
  const forecast = limitForecast(limit, provider, now)
  return { length, forecast, pace: limitPace(forecast, length) }
}

/** The colors of each pace: for text, for the bar of the UI library and for a bar drawn as SVG. */
export const paceClasses: Record<Pace, { text: string; bar: string; fill: string }> = {
  early: {
    text: 'text-destructive',
    bar: 'bg-destructive/20 [&>div]:bg-destructive',
    fill: 'var(--destructive)',
  },
  soon: {
    text: 'text-(--pace-soon)',
    bar: 'bg-(--pace-soon)/20 [&>div]:bg-(--pace-soon)',
    fill: 'var(--pace-soon)',
  },
}
