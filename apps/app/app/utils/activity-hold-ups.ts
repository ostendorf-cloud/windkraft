// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { activityStarts, maxGroups } from './activity'
import type { StackBucket } from './chart'

type Tasks = Schemas['TaskActivity']
type Resources = Schemas['ResourceActivity']
export type TaskKind = Schemas['TaskActivityKind']
export type Finding = Schemas['ActivityFinding']

/** The kinds of open tasks in the order of the stack from the bottom, with the token of their color. */
export const taskKinds: readonly { key: TaskKind; color: string }[] = (
  ['running', 'checking', 'runner', 'limit', 'dependency', 'owner', 'operator'] as const
)
  .map((key, i) => ({ key: key as TaskKind, color: `var(--series-${i + 1})` }))
  .concat({ key: 'other', color: 'var(--series-other)' })

/** The reasons of the kind `other` that have a text of their own. */
export const otherReasons = [
  '',
  'new',
  'no_audience',
  'scheduler_paused',
  'billing_unknown',
  'api_without_budget',
  'not_signed_in',
  'sign_in_kind',
  'public_project',
  'same_family',
] as const

/** The message key of a reason of the kind `other`. A reason this app does not know keeps its name. */
export function reasonKey(reason: string): string | null {
  return (otherReasons as readonly string[]).includes(reason) ? `activity.reason.${reason || 'none'}` : null
}

export interface TaskSlot extends StackBucket {
  /** The average of each reason of the kind `other`. */
  other: Record<string, number>
}

/** The open tasks by kind in each bucket of the range. A bucket before the recording stays empty. */
export function taskSlots(data: Pick<Tasks, 'from' | 'to' | 'bucket' | 'points'>): TaskSlot[] {
  const slots = new Map<number, TaskSlot>(
    activityStarts(data).map((at) => [at, { at, values: {}, other: {} }]),
  )
  for (const point of data.points) {
    const slot = slots.get(Date.parse(point.start))
    if (!slot) continue
    slot.values[point.kind] = (slot.values[point.kind] ?? 0) + point.average
    if (point.kind === 'other') slot.other[point.reason] = (slot.other[point.reason] ?? 0) + point.average
  }
  return [...slots.values()]
}

export interface LineSeries {
  key: string
  label: string
  values: (number | null)[]
}

/**
 * At most seven lines: the ones with the highest average, or with the least value for the quota. The rest
 * is counted, not averaged: a line of "Other" would hide a full host.
 */
export function chosenLines(
  series: LineSeries[],
  keep: 'highest' | 'least',
): { shown: LineSeries[]; hidden: number } {
  const score = (s: LineSeries) => {
    const known = s.values.filter((v): v is number => v !== null)
    if (known.length === 0) return -Infinity
    if (keep === 'least') return -Math.min(...known)
    return known.reduce((a, b) => a + b, 0) / known.length
  }
  const sorted = series
    .filter((s) => s.values.some((v) => v !== null))
    .sort((a, b) => score(b) - score(a) || a.label.localeCompare(b.label))
  return { shown: sorted.slice(0, maxGroups), hidden: Math.max(0, sorted.length - maxGroups) }
}

function values<T extends { start: string }>(
  buckets: readonly number[],
  points: T[],
  value: (point: T) => number | null | undefined,
): (number | null)[] {
  const byStart = new Map(points.map((p) => [Date.parse(p.start), value(p) ?? null]))
  return buckets.map((at) => byStart.get(at) ?? null)
}

/** The CPU or memory of each runner as lines over the buckets. */
export function runnerLines(
  data: Resources,
  field: 'cpu_percent' | 'memory_percent',
): { buckets: number[]; series: LineSeries[] } {
  const buckets = activityStarts(data)
  return {
    buckets,
    series: data.runners.map((r) => ({
      key: r.runner_id,
      label: r.name,
      values: values(buckets, r.points, (p) => p[field]),
    })),
  }
}

/** The quota left of each account as lines over the buckets. */
export function quotaLines(data: Resources): { buckets: number[]; series: LineSeries[] } {
  const buckets = activityStarts(data)
  return {
    buckets,
    series: data.accounts.map((a) => ({
      key: a.account,
      label: a.account,
      values: values(buckets, a.points, (p) => p.left_percent),
    })),
  }
}

/** The recorded slots of all runners of the answer in each bucket, `null` where none is recorded. */
export function recordedSlots(data: Resources, buckets: readonly number[]): (number | null)[] {
  const runners = data.runners.map((r) => values(buckets, r.points, (p) => p.slots))
  return buckets.map((_, i) => {
    const known = runners.map((r) => r[i]).filter((v): v is number => v !== null && v !== undefined)
    return known.length === 0 ? null : known.reduce((a, b) => a + b, 0)
  })
}

/**
 * The values the text of a finding takes. A number the finding does not have reads as not known.
 * `quota` is the sentence about the lowest quota, empty without one.
 */
export function findingValues(
  finding: Finding,
  format: {
    duration: (seconds: number) => string
    /** A number from 0 to 100. */
    percent: (value: number) => string
    unknown: string
    /** The words of a runner reason. */
    reason: (reason: string) => string
    quota: (values: { left: string; account: string }) => string
  },
): Record<string, string> {
  const time = (v: number | undefined) => (v === undefined ? format.unknown : format.duration(v))
  const share = (v: number | undefined) => (v === undefined ? format.unknown : format.percent(v * 100))
  const percent = (v: number | undefined) => (v === undefined ? format.unknown : format.percent(v))
  return {
    recorded: time(finding.recorded_seconds),
    held: time(finding.held_seconds),
    share: share(finding.share),
    full: share(finding.full_share),
    use: share(finding.use_share),
    median: time(finding.median_seconds),
    slow: time(finding.slowest_tenth_seconds),
    runner: finding.runner_name ?? format.unknown,
    cpu: percent(finding.cpu_percent),
    memory: percent(finding.memory_percent),
    reason: finding.reason ? format.reason(finding.reason) : format.unknown,
    quota:
      finding.account !== undefined && finding.left_percent !== undefined
        ? format.quota({ left: format.percent(finding.left_percent), account: finding.account })
        : '',
  }
}

/** A length of time in seconds, minutes or hours, the last with one digit after the point. */
export function spanText(locale: string, seconds: number): string {
  const [unit, size] = seconds < 60 ? ['second', 1] : seconds < 3600 ? ['minute', 60] : ['hour', 3600]
  return new Intl.NumberFormat(locale, {
    style: 'unit',
    unit: unit as string,
    maximumFractionDigits: unit === 'hour' ? 1 : 0,
  }).format(seconds / (size as number))
}
