// SPDX-License-Identifier: Elastic-2.0

import { ApiError, type Schemas } from '@windkraft/api-client'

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

/** The first letter of the product name, for the badge that stands in for a vendor mark. */
export function logoInitial(name: string): string {
  return name.trim().charAt(0).toUpperCase()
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

/** The limit with the least left among those that count, or `null` when none counts. */
export function tightestLimit(limits: readonly Limit[], now: number = Date.now()): Limit | null {
  let found: Limit | null = null
  for (const limit of limits) {
    if (!limitCounts(limit, now)) continue
    if (found === null || (limit.left_percent ?? 100) < (found.left_percent ?? 100)) found = limit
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
  /** `limit`: the tightest limit; `paused`: every account is paused; `unavailable`: nothing can be read. */
  kind: 'limit' | 'paused' | 'unavailable'
  leftPercent: number | null
  /** When the tightest limit resets, or the end of the pause. */
  until: string | null
  /** The fixed reason a limit has no value, for `unavailable`. */
  reason: Schemas['ProviderLimitUnavailable'] | null
  accounts: Account[]
}

/**
 * One item per program that has an account. A program whose accounts are all paused shows the pause, the
 * earliest end. Else it shows the limit with the least left across its accounts that are not paused. Where no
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
      out.push({ provider, kind: 'paused', leftPercent: null, until: earliest, reason: null, accounts: own })
      continue
    }
    let best: Limit | null = null
    for (const [index, account] of own.entries()) {
      if (pauses[index] !== null) continue
      const limit = tightestLimit(account.limits, now)
      if (limit && (best === null || (limit.left_percent ?? 100) < (best.left_percent ?? 100))) best = limit
    }
    if (best) {
      out.push({
        provider,
        kind: 'limit',
        leftPercent: best.left_percent,
        until: best.resets_at,
        reason: null,
        accounts: own,
      })
      continue
    }
    const reason =
      own.flatMap((account) => account.limits).find((limit) => limit.unavailable)?.unavailable ??
      'not_reported'
    out.push({ provider, kind: 'unavailable', leftPercent: null, until: null, reason, accounts: own })
  }
  return out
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
