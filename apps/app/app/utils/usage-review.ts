// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

type Review = Schemas['UsageReview']
type Row = Schemas['UsageReviewRow']

/** The ranges "Review now" offers, in hours. */
export const reviewRanges = ['24h', '7d', '30d'] as const
export type ReviewRange = (typeof reviewRanges)[number]
export const defaultReviewRange: ReviewRange = '7d'

const rangeHours: Record<ReviewRange, number> = { '24h': 24, '7d': 7 * 24, '30d': 30 * 24 }

export function isReviewRange(value: string): value is ReviewRange {
  return (reviewRanges as readonly string[]).includes(value)
}

/** The body of a request: the range that ends now. */
export function reviewRequest(range: ReviewRange, now: Date): { from: string; to: string } {
  return {
    from: new Date(now.getTime() - rangeHours[range] * 3_600_000).toISOString(),
    to: now.toISOString(),
  }
}

/** At most one review is open: it waits for its run or runs. */
export function isOpenReview(review: Pick<Review, 'state'>): boolean {
  return review.state === 'waiting' || review.state === 'running'
}

export const rowKinds = [
  'totals',
  'account',
  'step',
  'project',
  'task',
  'failed',
  'after_failure',
  'another_round',
  'blocked',
  'canceled',
  'visit_limit',
  'returns',
  'check',
  'filed_by_agents',
  'skill',
] as const
export type RowKind =
  | (typeof rowKinds)[number]
  | 'pluginSet'
  | 'pluginsNone'
  | 'pluginsUnknown'
  | 'skillsNone'
  | 'skillsUnknown'
  | 'other'

/** The ids of rows that name no plugin set and no skill. */
const fixedRows: Record<string, RowKind> = {
  'plugins:none': 'pluginsNone',
  'plugins:unknown': 'pluginsUnknown',
  'skills:none': 'skillsNone',
  'skills:unknown': 'skillsUnknown',
}

/** The families of values a row can end in, by its kind. */
const rowValues = {
  failed: 'activity.results.failureReason',
  returns: 'activity.results.returnReason',
  canceled: 'task.cancelReason',
} as const

export interface RowSubject {
  kind: RowKind
  name: string
  /** Set when the name is a value of the contract, which has a text in each language. */
  family?: (typeof rowValues)[keyof typeof rowValues]
  /** Of a plugin set: the plugins that the name does not list. */
  further?: number
}

/**
 * What a row of the input is about: its kind from the id and the name to show, which is the name of the row or
 * else the part of the id after the colon.
 */
export function rowSubject(
  row: Pick<Row, 'id' | 'name' | 'task_number' | 'plugins' | 'further_plugins'>,
): RowSubject {
  const fixed = fixedRows[row.id]
  if (fixed) return { kind: fixed, name: '' }
  if (row.id.startsWith('plugins:')) {
    return { kind: 'pluginSet', name: (row.plugins ?? []).join(', '), further: row.further_plugins }
  }
  const colon = row.id.indexOf(':')
  const prefix = colon < 0 ? row.id : row.id.slice(0, colon)
  const kind = (rowKinds as readonly string[]).includes(prefix) ? (prefix as RowKind) : 'other'
  const rest = colon < 0 ? '' : row.id.slice(colon + 1)
  if (kind === 'task') {
    const number = `#${row.task_number ?? rest}`
    return { kind, name: row.name ? `${number} ${row.name}` : number }
  }
  if (!row.name && (kind === 'failed' || kind === 'returns' || kind === 'canceled')) {
    // A cancel without a reason is no value of the tasks, so it takes the text of the returns.
    const family = rest === 'not_recorded' ? rowValues.returns : rowValues[kind]
    return { kind, name: rest, family }
  }
  return { kind, name: row.name || (kind === 'other' ? row.id : rest) }
}

export type NumberKind = 'number' | 'cost' | 'share' | 'bytes'
export interface RowNumber {
  key: string
  value: number
  kind: NumberKind
}

/** The numbers a row has, in the order they show. A field the row does not have is left out. */
export function rowNumbers(row: Row): RowNumber[] {
  const out: RowNumber[] = []
  const add = (key: string, value: number | null | undefined, kind: NumberKind = 'number') => {
    if (value !== undefined && value !== null) out.push({ key, value, kind })
  }
  add('tokens', row.total_tokens)
  add('share', row.share === undefined ? undefined : row.share * 100, 'share')
  add('cost', row.cost_usd, 'cost')
  add('runs', row.runs)
  add('tokensPerRun', row.tokens_per_run)
  add('briefRuns', row.brief_runs)
  add('averageBrief', row.average_brief_bytes, 'bytes')
  add('largestBrief', row.largest_brief_bytes, 'bytes')
  add('tasks', row.tasks)
  add('tokensPerTask', row.tokens_per_task)
  add('rounds', row.rounds)
  add('merged', row.merged_pull_requests)
  add('tokensPerMerge', row.tokens_per_merged_pull_request)
  add('mergedWithLines', row.merged_tasks_with_lines)
  add('linesAdded', row.lines_added)
  add('linesRemoved', row.lines_removed)
  add('tokensOfMerged', row.tokens_of_merged_tasks)
  add('tokensPerLine', row.tokens_per_changed_line)
  add('count', row.count)
  add('passedOnRepeat', row.passed_on_repeat)
  add('done', row.done)
  add('backlog', row.backlog)
  if (row.rejected) {
    add('duplicate', row.rejected.duplicate)
    add('notWanted', row.rejected.not_wanted)
    add('notRecorded', row.rejected.not_recorded)
  }
  return out
}

/**
 * Seconds as whole minutes. A wait above 0 and below one minute is 1 minute, so that it does not show as no
 * wait. The command line tool rounds the same way.
 */
export function waitMinutes(seconds: number): number {
  return seconds > 0 ? Math.max(1, Math.round(seconds / 60)) : 0
}

/** The tokens the runs of the review itself used. */
export function reviewTokens(usage: Schemas['UsageReviewUsage']): number {
  return usage.input_tokens + usage.output_tokens + usage.cache_read_tokens + usage.cache_creation_tokens
}
