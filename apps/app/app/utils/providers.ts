// SPDX-License-Identifier: Elastic-2.0

import { ApiError, type Schemas } from '@windkraft/api-client'
import { limitOutlook, type Forecast, type Pace } from './limit-pace'

type Account = Schemas['ProviderAccount']
type Limit = Schemas['ProviderLimit']
type AgentType = Schemas['AgentType']

/** The product the account signs in with, in the order the page lists them. */
export const providerOrder: readonly AgentType[] = ['claude', 'codex', 'antigravity', 'opencode']

/** The family an account of a program has. The server derives the program from it. */
export const familyOfProvider: Record<AgentType, Schemas['ProviderFamily']> = {
  claude: 'anthropic',
  codex: 'openai',
  antigravity: 'google',
  opencode: 'other',
}

/** The accounts of each program, each program once, in the order of the page. Programs without an account have an empty list. */
export function accountsByProvider(
  accounts: readonly Account[],
): { provider: AgentType; accounts: Account[] }[] {
  return providerOrder.map((provider) => ({
    provider,
    accounts: accounts.filter((account) => account.provider === provider),
  }))
}

/** The key of the message for a window: `five_hour`, `week` or one of a model, which has its own name. */
export function limitWindow(window: string): { key: 'five_hour' | 'week' | 'model'; model: string } {
  if (window === 'five_hour') return { key: 'five_hour', model: '' }
  if (window === 'week') return { key: 'week', model: '' }
  return { key: 'model', model: window.replace(/^model:/, '') }
}

/** A limit counts when it has a value and did not reset since the runner read it. */
export function limitCounts(limit: Limit, now: number = Date.now()): boolean {
  if (limit.left_percent === null) return false
  return !limit.resets_at || new Date(limit.resets_at).getTime() > now
}

/** The order of the paces: the limit that will not last comes first. */
const paceRank: Record<Pace, number> = { early: 0, soon: 1 }

/** Whether the first limit is shown before the second: red before yellow before no color, then the lower rest. */
function tighter(a: ShownLimit, b: ShownLimit): boolean {
  const byPace = (a.pace ? paceRank[a.pace] : 2) - (b.pace ? paceRank[b.pace] : 2)
  return byPace !== 0 ? byPace < 0 : (a.limit.left_percent ?? 100) < (b.limit.left_percent ?? 100)
}

/** A limit with its forecast. */
export interface ShownLimit {
  limit: Limit
  forecast: Forecast
  pace: Pace | null
}

/**
 * The limit to show among those that count, by pace and then by the least left, or `null` when none counts.
 * Of two equal ones the first stays.
 */
export function tightestLimit(
  limits: readonly Limit[],
  provider: AgentType,
  now: number = Date.now(),
): ShownLimit | null {
  let found: ShownLimit | null = null
  for (const limit of limits) {
    if (!limitCounts(limit, now)) continue
    const { forecast, pace } = limitOutlook(limit, provider, now)
    const next = { limit, forecast, pace }
    if (found === null || tighter(next, found)) found = next
  }
  return found
}

/** Whether the limit is at or below the reserve of the account. */
export function belowReserve(limit: Limit, account: Pick<Account, 'reserve_percent'>): boolean {
  return limit.left_percent !== null && limit.left_percent <= account.reserve_percent
}

/** An account is paused while the server says so and the end is ahead. */
export function pausedUntil(account: Pick<Account, 'paused_until'>, now: number = Date.now()): string | null {
  const until = account.paused_until
  return until && new Date(until).getTime() > now ? until : null
}

/** What the status line shows of one program. */
export interface ProviderStatus {
  provider: AgentType
  /** `limit`: one limit, see `tightestLimit`; `paused`: every account is paused; `unavailable`: nothing can be read. */
  kind: 'limit' | 'paused' | 'unavailable'
  leftPercent: number | null
  /** The limit that is shown with its account and forecast, for `limit`. */
  shown: (ShownLimit & { account: Account }) | null
  /** When the shown limit resets, or the end of the pause. */
  until: string | null
  /** The fixed reason a limit has no value, for `unavailable`. */
  reason: Schemas['ProviderLimitUnavailable'] | null
  accounts: Account[]
}

/**
 * One item per program that has an account. A program whose accounts are all paused shows the pause, the
 * earliest end. Else it shows one limit of its accounts that are not paused, see `tightestLimit`. Where no
 * limit has a value, it shows that and the reason of the first limit. The budget is never shown in its place.
 */
export function providerStatuses(
  accounts: readonly Account[] | null | undefined,
  now: number = Date.now(),
): ProviderStatus[] {
  const out: ProviderStatus[] = []
  for (const { provider, accounts: own } of accountsByProvider(accounts ?? [])) {
    if (own.length === 0) continue
    const pauses = own.map((account) => pausedUntil(account, now))
    if (pauses.every((until) => until !== null)) {
      const earliest = [...(pauses as string[])].sort()[0] ?? null
      out.push({
        provider,
        kind: 'paused',
        leftPercent: null,
        shown: null,
        until: earliest,
        reason: null,
        accounts: own,
      })
      continue
    }
    let best: (ShownLimit & { account: Account }) | null = null
    for (const [index, account] of own.entries()) {
      if (pauses[index] !== null) continue
      const found = tightestLimit(account.limits, provider, now)
      if (found && (best === null || tighter(found, best))) best = { ...found, account }
    }
    if (best) {
      out.push({
        provider,
        kind: 'limit',
        leftPercent: best.limit.left_percent,
        shown: best,
        until: best.limit.resets_at,
        reason: null,
        accounts: own,
      })
      continue
    }
    const reason =
      own.flatMap((account) => account.limits).find((limit) => limit.unavailable)?.unavailable ??
      'not_reported'
    out.push({
      provider,
      kind: 'unavailable',
      leftPercent: null,
      shown: null,
      until: null,
      reason,
      accounts: own,
    })
  }
  return out
}

/**
 * The one program to show where there is room for one: a pause first, then the limit `tighter` puts first. Of
 * two equal ones the first stays. A program without a readable limit never counts, so the answer is `null`
 * when there is nothing else.
 */
export function worstStatus(statuses: readonly ProviderStatus[]): ProviderStatus | null {
  const paused = statuses.find((status) => status.kind === 'paused')
  if (paused) return paused
  let found: ProviderStatus | null = null
  for (const status of statuses) {
    if (!status.shown) continue
    if (!found?.shown || tighter(status.shown, found.shown)) found = status
  }
  return found
}

/** Whether a program can start nothing now: every account is paused, or the limit that counts is used up. */
export function isStopped(status: ProviderStatus): boolean {
  return status.kind === 'paused' || status.shown?.forecast.kind === 'usedUp'
}

/** Whole seconds until a time, never below zero. */
export function secondsUntil(time: string | null | undefined, now: number = Date.now()): number {
  if (!time) return 0
  return Math.max(0, Math.floor((new Date(time).getTime() - now) / 1000))
}

/** The tokens of an account as short as the number allows: `1.2 M`, `34 k`, `800`. */
export function shortTokens(value: number): { unit: '' | 'k' | 'm'; amount: number } {
  if (value >= 1_000_000) return { unit: 'm', amount: Math.round(value / 100_000) / 10 }
  if (value >= 1_000) return { unit: 'k', amount: Math.round(value / 100) / 10 }
  return { unit: '', amount: value }
}

/** The server refuses to put an account on a runner whose capacity holds another account of the program. */
export function isReplaceConflict(error: unknown): boolean {
  return error instanceof ApiError && error.code === 'invalid_state'
}

/** The line for a thinking level, such as "High thinking", or nothing for the default level. */
export function thinkingLine(
  t: (key: string, params?: Record<string, unknown>) => string,
  level: string,
): string {
  return level === '' ? '' : t('runChoice.thinking.line', { level: t(`runChoice.thinking.${level}`) })
}

/** The names of the projects of a session, for a line of text, or nothing when it has none. */
export function sessionProjects(session: Pick<Schemas['Session'], 'projects'>): string {
  return session.projects.map((project) => project.name).join(', ')
}

/**
 * What ran a session, for a line of text: program, account, model and the label of the thinking level. A
 * default model and a default level are left out.
 */
export function sessionAgent(
  session: Pick<Schemas['Session'], 'agent_type' | 'account' | 'model'>,
  thinking = '',
): string {
  return [session.agent_type, session.account, session.model, thinking]
    .filter((part) => part !== '')
    .join(' · ')
}
