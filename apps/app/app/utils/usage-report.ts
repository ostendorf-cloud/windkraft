// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { StackBucket } from './chart'

type Report = Schemas['UsageReport']
type Sums = Schemas['UsageSums']
type Budget = Schemas['Budget']

/** The longest range the server answers. */
export const maxRangeDays = 366

const dayMs = 24 * 60 * 60 * 1000

/** Whose usage the page counts. `all` is what the server does without the parameter. */
export const usageSessions = ['all', 'runs', 'external'] as const
export type UsageSessions = (typeof usageSessions)[number]

export function isUsageSessions(value: string | null | undefined): value is UsageSessions {
  return (usageSessions as readonly string[]).includes(value ?? '')
}

/** The key of the sessions outside windkraft where a report splits by project, task or step. */
export const externalKey = '@external'

/** The UTC days a range touches, both included. */
export function daysOfRange(range: { from: string; to: string; kind: 'series' | 'report' }) {
  if (range.kind === 'report') return { from: range.from, to: range.to }
  // The end of a series is not part of it.
  return { from: isoDay(new Date(range.from)), to: isoDay(new Date(Date.parse(range.to) - 1)) }
}

/** Nothing to show: no run ended, no request was reported and no pull request was merged. */
export function usageIsEmpty(sums: Pick<Sums, 'runs' | 'requests'>, merged: number): boolean {
  return sums.runs === 0 && sums.requests === 0 && merged === 0
}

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
  return days !== null && days >= 1 && days <= maxRangeDays
}

/** True when some requests carry no cost, so the cost is too low. */
export function costIsPartial(sums: Pick<Sums, 'requests' | 'costed_requests'>): boolean {
  return sums.costed_requests < sums.requests
}

/** True when windkraft estimated a part of the cost, because the agent reported none. */
export function costIsEstimated(sums: Pick<Sums, 'estimated_requests'>): boolean {
  return sums.estimated_requests > 0
}

/** The ranges of the switch. `custom` shows the two date fields. */
export const usagePresets = ['24h', '7d', '30d', '90d', 'custom'] as const
export type UsagePreset = (typeof usagePresets)[number]
export const defaultUsagePreset: UsagePreset = '30d'

export function isUsagePreset(value: string | null | undefined): value is UsagePreset {
  return (usagePresets as readonly string[]).includes(value ?? '')
}

type Bucket = Schemas['UsageSeries']['bucket']

/**
 * What to ask the server for a range: the series with a bucket, or the daily report. The series answers
 * ranges of up to 31 days, so the longer ranges use the daily report.
 */
export type UsageRange =
  { kind: 'series'; from: string; to: string; bucket: Bucket } | { kind: 'report'; from: string; to: string }

const hourMs = 60 * 60 * 1000

/** The next multiple of `size` milliseconds after `ms`, so a range keeps its key until the bucket ends. */
function nextBoundary(ms: number, size: number): number {
  return (Math.floor(ms / size) + 1) * size
}

/**
 * The range of the switch: a preset counts back from the end of the current bucket, a custom range of
 * UTC days uses the bucket that fits its length: 1 hour up to 2 days, 6 hours up to 8 days, else 1 day.
 * Over 31 days it is the daily report. `null` for a custom range that is not valid.
 */
export function rangeFor(
  choice: { preset: Exclude<UsagePreset, 'custom'> } | { from: string; to: string },
  now: Date,
): UsageRange | null {
  if ('preset' in choice) {
    switch (choice.preset) {
      case '24h': {
        const to = nextBoundary(now.getTime(), hourMs)
        return {
          kind: 'series',
          from: new Date(to - 24 * hourMs).toISOString(),
          to: new Date(to).toISOString(),
          bucket: '1h',
        }
      }
      case '7d': {
        const to = nextBoundary(now.getTime(), 6 * hourMs)
        return {
          kind: 'series',
          from: new Date(to - 7 * 24 * hourMs).toISOString(),
          to: new Date(to).toISOString(),
          bucket: '6h',
        }
      }
      case '30d': {
        const to = nextBoundary(now.getTime(), 24 * hourMs)
        return {
          kind: 'series',
          from: new Date(to - 30 * 24 * hourMs).toISOString(),
          to: new Date(to).toISOString(),
          bucket: '1d',
        }
      }
      case '90d':
        return { kind: 'report', ...lastDays(now, 90) }
    }
  }
  const days = rangeDays(choice.from, choice.to)
  if (days === null || !rangeIsValid(choice.from, choice.to)) return null
  if (days > 31) return { kind: 'report', from: choice.from, to: choice.to }
  const start = Date.parse(`${choice.from}T00:00:00Z`)
  const end = start + days * 24 * hourMs
  const bucket: Bucket = days <= 2 ? '1h' : days <= 8 ? '6h' : '1d'
  return { kind: 'series', from: new Date(start).toISOString(), to: new Date(end).toISOString(), bucket }
}

/** The family keys of the colors. A model or an account with no family, or `other`, is `unknown`. */
export type FamilyKey = 'anthropic' | 'openai' | 'google' | 'unknown'

export function familyKey(family: string | null | undefined): FamilyKey {
  return family === 'anthropic' || family === 'openai' || family === 'google' ? family : 'unknown'
}

/** The merged tasks with line counts, their changed lines and the tokens of all their runs. */
export type Changes = Schemas['UsageMergedChanges']

/** One row of a report or one point of a series, as the view reads both. */
export interface UsageEntry {
  /** The start of the day or of the bucket in milliseconds. */
  at: number
  key: string
  label: string
  family: string | null
  merged: number | null
  changes: Changes | null
  sums: Sums
}

const sumsOf = (row: Sums): Sums => ({
  runs: row.runs,
  requests: row.requests,
  costed_requests: row.costed_requests,
  estimated_requests: row.estimated_requests,
  input_tokens: row.input_tokens,
  output_tokens: row.output_tokens,
  cache_read_tokens: row.cache_read_tokens,
  cache_creation_tokens: row.cache_creation_tokens,
  cost_usd: row.cost_usd,
  run_seconds: row.run_seconds,
  cache_share: row.cache_share,
  split_requests: row.split_requests,
  cost_by_kind: row.cost_by_kind,
  cache_saved_usd: row.cache_saved_usd,
})

/** The entries of a daily report. */
export function entriesOfReport(report: Report): UsageEntry[] {
  return report.rows.map((row) => ({
    at: Date.parse(`${row.day}T00:00:00Z`),
    key: row.key ?? '',
    label: row.label ?? '',
    family: row.family,
    merged: row.merged_pull_requests,
    changes: row.merged_changes,
    sums: sumsOf(row),
  }))
}

/** The entries of a series. */
export function entriesOfSeries(series: Schemas['UsageSeries']): UsageEntry[] {
  return series.points.map((point) => ({
    at: Date.parse(point.start),
    key: point.key ?? '',
    label: point.label ?? '',
    family: point.family,
    merged: point.merged_pull_requests,
    changes: point.merged_changes,
    sums: sumsOf(point),
  }))
}

export const emptySums: Sums = {
  runs: 0,
  requests: 0,
  costed_requests: 0,
  estimated_requests: 0,
  input_tokens: 0,
  output_tokens: 0,
  cache_read_tokens: 0,
  cache_creation_tokens: 0,
  cost_usd: 0,
  run_seconds: 0,
  cache_share: null,
  split_requests: 0,
  cost_by_kind: null,
  cache_saved_usd: null,
}

/** All tokens of the sums: input, output, cache read and cache write. */
export function tokensOf(sums: Sums): number {
  return sums.input_tokens + sums.output_tokens + sums.cache_read_tokens + sums.cache_creation_tokens
}

/** The requests that carry no price. The cost does not include them. */
export function uncostedRequests(sums: Pick<Sums, 'requests' | 'costed_requests'>): number {
  return Math.max(0, sums.requests - sums.costed_requests)
}

/** The lines that were added and removed. */
export function changedLines(changes: Pick<Changes, 'lines_added' | 'lines_removed'>): number {
  return changes.lines_added + changes.lines_removed
}

/** The tokens of one changed line, or `null` without a changed line. */
export function yieldPerLine(tokens: number, lines: number): number | null {
  return lines > 0 ? Math.round(tokens / lines) : null
}

/** One line of a table by key: a model, an agent program, a step, a project or an account. */
export interface UsageLine {
  key: string
  label: string
  /** True when the key is empty: a session without a model or a step. The view says what it is. */
  empty: boolean
  /** True for the line of the sessions outside windkraft. The view names it and links nowhere. */
  external: boolean
  family: FamilyKey
  /** True when the server gave no family for the line. */
  familyUnknown: boolean
  sums: Sums
  tokens: number
  cost: number
  runs: number
  /** The part of all tokens in percent, with one digit. */
  share: number
  /** The share of the input that came from the cache, 0 to 1, `null` without input. */
  cacheShare: number | null
  uncosted: number
  merged: number | null
  changes: Changes | null
}

/**
 * One line per group of the server: a model, an agent program, a step, a project, an account or a task. The
 * server adds the runs up, `totals` are those of the whole range. Most tokens first.
 */
export function linesOf(groups: readonly Schemas['UsageGroup'][], totals: Sums | null): UsageLine[] {
  const total = totals ? tokensOf(totals) : 0
  return groups
    .map((group) => {
      const tokens = tokensOf(group)
      return {
        key: group.key,
        label: group.label || group.key,
        empty: group.key === '',
        external: group.key === externalKey,
        family: familyKey(group.family),
        familyUnknown: group.family === null,
        sums: sumsOf(group),
        tokens,
        cost: group.cost_usd,
        runs: group.runs,
        share: total > 0 ? Math.round((tokens / total) * 1000) / 10 : 0,
        cacheShare: group.cache_share,
        uncosted: uncostedRequests(group),
        merged: group.merged_pull_requests,
        changes: group.merged_changes,
      }
    })
    .sort((a, b) => b.tokens - a.tokens || a.label.localeCompare(b.label))
}

/** The columns a table of lines sorts by, and the order. */
export interface LineSort {
  column: 'tokens' | 'cacheShare' | 'cost'
  descending: boolean
}

export const defaultLineSort: LineSort = { column: 'tokens', descending: true }

/** A click on a header: the same column turns its order, another one starts with the highest first. */
export function nextSort(sort: LineSort, column: LineSort['column']): LineSort {
  return { column, descending: sort.column === column ? !sort.descending : true }
}

/** The lines in the order of a column. Lines without a value come last in both directions. */
export function sortLines(lines: readonly UsageLine[], sort: LineSort): UsageLine[] {
  return [...lines].sort((a, b) => {
    const left = a[sort.column]
    const right = b[sort.column]
    if (left === null || right === null) return Number(left === null) - Number(right === null)
    return (sort.descending ? right - left : left - right) || b.tokens - a.tokens
  })
}

/** The change of the cache share against the period before in percentage points, or `null` without both. */
export function shareChange(now: number | null, before: number | null | undefined): number | null {
  if (now === null || before === null || before === undefined) return null
  // One digit, so a change below it reads as none and not as "+0.0".
  return Math.round((now - before) * 1000) / 10
}

/** One window of the limits of an account: a share left, or the reason there is none. */
export interface AccountWindow {
  window: string
  left_percent: number | null
  resets_at: string | null
  observed_at: string
  unavailable: Schemas['ProviderLimit']['unavailable']
}

/**
 * The windows of the limits of an account, as the runners read them: five hours, week, one per model. The
 * tightest window comes first, as the server sorts them. A window with no value keeps its reason.
 */
export function accountWindows(account: Pick<Schemas['ProviderAccount'], 'limits'>): AccountWindow[] {
  return account.limits.map((limit) => ({
    window: limit.window,
    left_percent: limit.left_percent,
    resets_at: limit.resets_at,
    observed_at: limit.observed_at,
    unavailable: limit.unavailable,
  }))
}

/** A budget as the form holds it: the amounts are text until they are saved. */
export interface BudgetDraft {
  account: string
  monthly: string
  daily: string
}

export type BudgetProblem = 'account' | 'monthly' | 'daily' | 'none' | 'duplicate'

export function budgetDrafts(budgets: Budget[]): BudgetDraft[] {
  return budgets.map((budget) => ({
    account: budget.account,
    monthly: budget.monthly_usd === null ? '' : String(budget.monthly_usd),
    daily: budget.daily_usd === null ? '' : String(budget.daily_usd),
  }))
}

/** An amount in text: `null` when empty, `NaN` when it is not an amount above zero. */
function amountOf(text: string): number | null {
  const value = text.trim().replace(',', '.')
  if (value === '') return null
  const amount = Number(value)
  return Number.isFinite(amount) && amount > 0 ? amount : Number.NaN
}

/**
 * The body of `PUT /budgets`, or the problems of the form: an account that is empty or twice in the list, an
 * amount that is not above zero, a row with neither a daily nor a monthly amount. A row without any value is a
 * row the person did not fill in and is dropped.
 */
export function budgetBody(drafts: BudgetDraft[]): {
  body: Schemas['BudgetUpdate'][]
  errors: Record<number, BudgetProblem>
} {
  const body: Schemas['BudgetUpdate'][] = []
  const errors: Record<number, BudgetProblem> = {}
  const seen = new Set<string>()
  drafts.forEach((draft, index) => {
    const account = draft.account.trim()
    if (account === '' && draft.monthly.trim() === '' && draft.daily.trim() === '') return
    const monthly = amountOf(draft.monthly)
    const daily = amountOf(draft.daily)
    if (!/^[a-z0-9][a-z0-9._-]*$/.test(account) || account.length > 60) errors[index] = 'account'
    else if (Number.isNaN(monthly)) errors[index] = 'monthly'
    else if (Number.isNaN(daily)) errors[index] = 'daily'
    else if (monthly === null && daily === null) errors[index] = 'none'
    else if (seen.has(account)) errors[index] = 'duplicate'
    else {
      seen.add(account)
      body.push({ account, monthly_usd: monthly, daily_usd: daily })
    }
  })
  return { body, errors }
}

/** The four kinds of tokens, in the order of the stack from the bottom, with the token of their color. */
export const tokenSeries = [
  { key: 'input', field: 'input_tokens', color: 'var(--usage-input)' },
  { key: 'output', field: 'output_tokens', color: 'var(--usage-output)' },
  { key: 'cacheRead', field: 'cache_read_tokens', color: 'var(--usage-cache-read)' },
  { key: 'cacheWrite', field: 'cache_creation_tokens', color: 'var(--usage-cache-write)' },
] as const satisfies readonly { key: string; field: keyof Sums; color: string }[]

/** The color of a model family, as a CSS value. */
export function familyColor(family: FamilyKey): string {
  return `var(--family-${family})`
}

const bucketMs: Record<Bucket, number> = {
  '1m': 60_000,
  '5m': 300_000,
  '15m': 900_000,
  '1h': hourMs,
  '6h': 6 * hourMs,
  '1d': 24 * hourMs,
}

/** The size of a bucket of the range in milliseconds: one day for the daily report. */
export function bucketSizeMs(range: UsageRange): number {
  return range.kind === 'series' ? bucketMs[range.bucket] : 24 * hourMs
}

/** The start of every bucket of the range, also the ones without a run, so the axis shows the whole range. */
export function bucketStarts(range: UsageRange): number[] {
  const size = bucketSizeMs(range)
  const start = Date.parse(range.kind === 'series' ? range.from : `${range.from}T00:00:00Z`)
  const end = range.kind === 'series' ? Date.parse(range.to) : Date.parse(`${range.to}T00:00:00Z`) + size
  const out: number[] = []
  for (let at = start; at < end; at += size) out.push(at)
  return out
}

/** The bucket an entry belongs to. */
function bucketOf(range: UsageRange): (at: number) => number {
  const size = bucketSizeMs(range)
  const origin = bucketStarts(range)[0] ?? 0
  return (at) => origin + Math.floor((at - origin) / size) * size
}

/** The tokens of each kind in each bucket of the range, from the entries without a split. */
export function tokenBuckets(range: UsageRange, entries: UsageEntry[]): StackBucket[] {
  const bucket = bucketOf(range)
  const values = new Map<number, Record<string, number>>()
  for (const entry of entries) {
    const at = bucket(entry.at)
    const sum = values.get(at) ?? {}
    for (const t of tokenSeries) sum[t.key] = (sum[t.key] ?? 0) + entry.sums[t.field]
    values.set(at, sum)
  }
  return bucketStarts(range).map((at) => ({
    at,
    values: values.get(at) ?? Object.fromEntries(tokenSeries.map((t) => [t.key, 0])),
  }))
}

/** The cache share of each bucket in percent, `null` where no run had input. The server computes it. */
export function cacheShareBuckets(range: UsageRange, entries: UsageEntry[]): (number | null)[] {
  const bucket = bucketOf(range)
  const shares = new Map<number, number>()
  for (const entry of entries) {
    if (entry.sums.cache_share !== null) shares.set(bucket(entry.at), entry.sums.cache_share * 100)
  }
  return bucketStarts(range).map((at) => shares.get(at) ?? null)
}

/** Daily reports include the last day. The attribution query ends just after it. */
export function summaryWindow(range: UsageRange) {
  if (range.kind === 'series') return { from: range.from, to: range.to }
  return {
    from: new Date(range.from).toISOString(),
    to: new Date(Date.parse(range.to) + 86400000).toISOString(),
  }
}
