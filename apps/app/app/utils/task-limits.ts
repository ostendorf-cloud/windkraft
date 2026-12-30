// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

type Limits = Schemas['TaskLimits']

/** The limits of a task as a form holds them: text, empty for "no value". The run time is in minutes. */
export interface LimitDrafts {
  tokens?: string
  cost: string
  runs: string
  minutes: string
}

export type LimitField = keyof LimitDrafts

export const emptyLimitDrafts = (): LimitDrafts => ({ cost: '', runs: '', minutes: '' })

export function limitDrafts(limits: Limits | undefined | null): LimitDrafts {
  if (!limits) return emptyLimitDrafts()
  return {
    ...(limits.tokens != null ? { tokens: String(limits.tokens) } : {}),
    cost: limits.cost_usd === null ? '' : String(limits.cost_usd),
    runs: limits.runs === null ? '' : String(limits.runs),
    minutes: limits.run_seconds === null ? '' : String(Math.round((limits.run_seconds / 60) * 100) / 100),
  }
}

function numberOf(text: string): number | null {
  const value = text.trim().replace(',', '.')
  return value === '' ? null : Number(value)
}

/**
 * The limits for the API, or the fields that are wrong: an amount that is not above zero, a number of
 * runs that is not a whole number above zero, a time of at least one second. An empty field is `null`.
 */
export function limitsBody(drafts: LimitDrafts): {
  body: Limits
  errors: Partial<Record<LimitField, string>>
} {
  const errors: Partial<Record<LimitField, string>> = {}
  const tokens = numberOf(drafts.tokens ?? '')
  if (tokens !== null && (!Number.isSafeInteger(tokens) || tokens < 0))
    errors.tokens = 'limits.problem.tokens'
  const cost = numberOf(drafts.cost)
  const runs = numberOf(drafts.runs)
  const minutes = numberOf(drafts.minutes)
  if (cost !== null && !(Number.isFinite(cost) && cost >= 0.000001 && cost <= 1e9))
    errors.cost = 'limits.problem.cost'
  if (runs !== null && !(Number.isInteger(runs) && runs >= 1 && runs <= 100000))
    errors.runs = 'limits.problem.runs'
  if (minutes !== null && !(Number.isFinite(minutes) && minutes * 60 >= 1 && minutes * 60 <= 31536000))
    errors.minutes = 'limits.problem.minutes'
  return {
    body: {
      ...(drafts.tokens !== undefined ? { tokens } : {}),
      cost_usd: cost,
      runs,
      run_seconds: minutes === null ? null : Math.round(minutes * 60),
    },
    errors,
  }
}

/** True when a limit of the effective limits is reached by what the task used. */
export function limitReached(effective: Schemas['TaskLimitsEffective']): boolean {
  return (
    (effective.tokens != null && effective.tokens > 0 && (effective.used_tokens ?? 0) >= effective.tokens) ||
    (effective.runs !== null && effective.used_runs >= effective.runs) ||
    (effective.cost_usd !== null && effective.used_cost_usd >= effective.cost_usd) ||
    (effective.run_seconds !== null && effective.used_run_seconds >= effective.run_seconds)
  )
}
