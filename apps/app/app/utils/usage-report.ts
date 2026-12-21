// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

type Report = Schemas['UsageReport']
type Sums = Schemas['UsageSums']
type Budget = Schemas['Budget']

/** The dimensions the report can split a day by. The empty value is "none". */
export const usageGroups = ['', 'project', 'account', 'model', 'task', 'step', 'provider'] as const
export type UsageGroup = (typeof usageGroups)[number]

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
  return days !== null && days >= 1 && days <= maxRangeDays
}

/** True when some requests carry no cost, so the cost is too low. */
export function costIsPartial(sums: Pick<Sums, 'requests' | 'costed_requests'>): boolean {
  return sums.costed_requests < sums.requests
}

/** One line of the table with what the view needs on top of the server's row. */
export interface UsageLine {
  id: string
  day: string
  label: string
  sums: Sums
  /** The cost against the line with the highest cost, 0 to 100. */
  share: number
  partial: boolean
}

/** The lines of a report with the share of each cost against the largest one. */
export function usageLines(report: Report): UsageLine[] {
  const highest = Math.max(0, ...report.rows.map((row) => row.cost_usd))
  return report.rows.map((row) => ({
    id: `${row.day}:${row.key ?? ''}`,
    day: row.day,
    label: row.label ?? '',
    sums: row,
    share: highest > 0 ? Math.round((row.cost_usd / highest) * 100) : 0,
    partial: costIsPartial(row),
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
