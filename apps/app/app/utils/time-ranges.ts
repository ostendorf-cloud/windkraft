// SPDX-License-Identifier: Elastic-2.0

/** The longest range the server answers. */
export const maxRangeDays = 366

const dayMs = 24 * 60 * 60 * 1000

/** A date as `YYYY-MM-DD` in UTC, the form of the API and of the date field. */
export function isoDay(date: Date): string {
  return date.toISOString().slice(0, 10)
}

/** The last `days` days up to and including today, in UTC. */
export function lastDays(now: Date, days = 30): { from: string; to: string } {
  const from = new Date(now.getTime() - (days - 1) * dayMs)
  return { from: isoDay(from), to: isoDay(now) }
}

/** The number of days of a range, both ends included, or `null` when a date is not valid. */
export function rangeDays(from: string, to: string): number | null {
  const pattern = /^\d{4}-\d{2}-\d{2}$/
  if (!pattern.test(from) || !pattern.test(to)) return null
  const start = Date.parse(`${from}T00:00:00Z`)
  const end = Date.parse(`${to}T00:00:00Z`)
  if (Number.isNaN(start) || Number.isNaN(end)) return null
  return Math.round((end - start) / dayMs) + 1
}

/** True when the server accepts the range: at least one day, at most `maxRangeDays`. */
export function rangeIsValid(from: string, to: string): boolean {
  const days = rangeDays(from, to)
  return validDays(days)
}

const hourMs = dayMs / 24
export const bucketMs = {
  '1m': 60000,
  '5m': 300000,
  '15m': 900000,
  '1h': hourMs,
  '6h': 6 * hourMs,
  '1d': dayMs,
}
const durations = { '1h': hourMs, '24h': dayMs, '7d': 7 * dayMs, '30d': 30 * dayMs, '90d': 90 * dayMs }

function windowOf(start: number, end: number) {
  return { from: new Date(start).toISOString(), to: new Date(end).toISOString() }
}

export function presetWindow<B extends keyof typeof bucketMs>(
  preset: keyof typeof durations,
  now: number,
  bucket: B,
  rounding: 'minute' | 'nextBucket',
) {
  const size = bucketMs[bucket]
  const end =
    rounding === 'minute'
      ? Math.ceil(now / bucketMs['1m']) * bucketMs['1m']
      : (Math.floor(now / size) + 1) * size
  return { ...windowOf(end - durations[preset], end), bucket }
}

function validDays(days: number | null): days is number {
  return days !== null && days >= 1 && days <= maxRangeDays
}

export function customWindow({ from, to }: { from: string; to: string }) {
  const days = rangeDays(from, to)
  if (!validDays(days)) return null
  const start = Date.parse(from + 'T00:00:00Z')
  return { days, window: windowOf(start, start + days * dayMs) }
}

export function startsBetween(start: number, end: number, size: number) {
  const out: number[] = []
  for (let at = start; at < end; at += size) out.push(at)
  return out
}
