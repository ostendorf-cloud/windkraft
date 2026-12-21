// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { ChartPoint } from './chart'
import type { MetricsRange } from './runner-metrics'

type Bucket = Schemas['UsageSeries']['bucket']

/** The ranges of the overview, in the order of the select. */
export const overviewRanges = ['1h', '24h', '7d', '30d'] as const
export type OverviewRange = (typeof overviewRanges)[number]
export const defaultOverviewRange: OverviewRange = '24h'

/** Whether a text is one of the ranges of the overview. */
export function isOverviewRange(value: string | null | undefined): value is OverviewRange {
  return (overviewRanges as readonly string[]).includes(value ?? '')
}

const minuteMs = 60_000
const rangeMs: Record<OverviewRange, number> = {
  '1h': 60 * minuteMs,
  '24h': 24 * 60 * minuteMs,
  '7d': 7 * 24 * 60 * minuteMs,
  '30d': 30 * 24 * 60 * minuteMs,
}
const bucketOf: Record<OverviewRange, Bucket> = { '1h': '1m', '24h': '15m', '7d': '1h', '30d': '6h' }
/** The size of a bucket in seconds, for the gaps of a line. */
const bucketSecondsOf: Record<Bucket, number> = {
  '1m': 60,
  '5m': 300,
  '15m': 900,
  '1h': 3600,
  '6h': 21_600,
  '1d': 86_400,
}

/** The range of the runner metrics that shows the same time as the range of the overview. */
export function metricsRangeOf(range: OverviewRange): MetricsRange {
  return range
}

/**
 * The window of the usage series for a range that ends now. The end moves to the next whole minute, so the
 * request stays the same for a minute and the query is not read again at every render. `to` is exclusive.
 */
export function seriesWindow(
  range: OverviewRange,
  now: number,
): { from: string; to: string; bucket: Bucket; bucketSeconds: number } {
  const to = Math.ceil(now / minuteMs) * minuteMs
  const bucket = bucketOf[range]
  return {
    from: new Date(to - rangeMs[range]).toISOString(),
    to: new Date(to).toISOString(),
    bucket,
    bucketSeconds: bucketSecondsOf[bucket],
  }
}

/** One run that is live on a host. */
export interface LiveRun {
  sessionId: string
  /** The link of the run: a task, or an initiative for a turn. */
  kind: 'task' | 'initiative'
  targetId: string
  number: number
  title: string
  stepName: string
  agentType: Schemas['AgentType']
  state: Schemas['RunState']
  startedAt: string | null
}

/** Live is a run that is starting or running. A session that ended has none. */
function liveRunOf(session: Schemas['Session']): LiveRun | null {
  if (session.ended) return null
  const run = session.runs.at(-1)
  if (!run || (run.state !== 'starting' && run.state !== 'running')) return null
  const isTurn = session.task_id === null
  return {
    sessionId: session.id,
    kind: isTurn ? 'initiative' : 'task',
    targetId: (isTurn ? session.initiative_id : session.task_id) ?? '',
    number: (isTurn ? session.initiative_number : session.task_number) ?? 0,
    title: session.task_title ?? '',
    stepName: session.step_name,
    agentType: session.agent_type,
    state: run.state,
    startedAt: run.started_at ?? run.created_at,
  }
}

/** The live runs of each host by the id of its runner. A host without a live run has no entry. */
export function runsByRunner(sessions: Schemas['Session'][]): Map<string, LiveRun[]> {
  const out = new Map<string, LiveRun[]>()
  for (const session of sessions) {
    const live = liveRunOf(session)
    if (!live) continue
    const list = out.get(session.runner_id) ?? []
    list.push(live)
    out.set(session.runner_id, list)
  }
  return out
}

/** The tokens of one provider in the range. */
export interface ProviderTokens {
  input: number
  output: number
  cacheRead: number
  cacheWrite: number
}

export interface ProviderCard {
  /** The key of the usage API: the account and the agent type, `personal/claude`. */
  key: string
  label: string
  account: string
  agentType: string
  tokens: ProviderTokens
  /** All tokens of the range. */
  tokenTotal: number
  costUsd: number
  /** True when some requests carry no cost, so the cost is too low. */
  partial: boolean
  /** The tokens per bucket, for the line. */
  points: ChartPoint[]
  /** The part of the daily budget spent today, 0 and up, or `null` without a daily budget. */
  budgetToday: number | null
  /** The part of the monthly budget spent this month, 0 and up, or `null` without a monthly budget. */
  budgetMonth: number | null
  /** The end of the pause after a usage limit, or `null` when the provider is not paused. */
  pausedUntil: string | null
}

const emptyTokens = (): ProviderTokens => ({ input: 0, output: 0, cacheRead: 0, cacheWrite: 0 })

/** The account and the agent type of a key such as `personal/claude`. An account may hold a slash. */
export function splitProviderKey(key: string): { account: string; agentType: string } {
  const cut = key.lastIndexOf('/')
  return cut < 0
    ? { account: key, agentType: '' }
    : { account: key.slice(0, cut), agentType: key.slice(cut + 1) }
}

const percentOf = (spent: number, budget: number | null) =>
  budget !== null && budget > 0 ? (spent / budget) * 100 : null

/**
 * One card per provider that has usage in the range, a budget or a pause, sorted by cost with the largest
 * first. The usage is grouped by `provider`. A budget belongs to an account and counts for each of its
 * providers; a pause belongs to an account and an agent type, as the key does.
 */
export function providerCards(
  series: Schemas['UsageSeries'] | null | undefined,
  budgets: Schemas['Budget'][] | null | undefined,
  scheduler: Pick<Schemas['Scheduler'], 'limit_pauses'> | null | undefined,
  now: number = Date.now(),
): ProviderCard[] {
  const cards = new Map<string, ProviderCard>()
  const requests = new Map<string, { requests: number; costed: number }>()
  const card = (key: string, label: string | null): ProviderCard => {
    let found = cards.get(key)
    if (!found) {
      const { account, agentType } = splitProviderKey(key)
      found = {
        key,
        label: label ?? key,
        account,
        agentType,
        tokens: emptyTokens(),
        tokenTotal: 0,
        costUsd: 0,
        partial: false,
        points: [],
        budgetToday: null,
        budgetMonth: null,
        pausedUntil: null,
      }
      cards.set(key, found)
    }
    return found
  }

  for (const point of series?.points ?? []) {
    if (point.key === null) continue
    const found = card(point.key, point.label)
    found.tokens.input += point.input_tokens
    found.tokens.output += point.output_tokens
    found.tokens.cacheRead += point.cache_read_tokens
    found.tokens.cacheWrite += point.cache_creation_tokens
    found.costUsd += point.cost_usd
    const count = requests.get(point.key) ?? { requests: 0, costed: 0 }
    count.requests += point.requests
    count.costed += point.costed_requests
    requests.set(point.key, count)
    found.points.push({
      x: new Date(point.start).getTime(),
      y: point.input_tokens + point.output_tokens + point.cache_read_tokens + point.cache_creation_tokens,
    })
  }

  // A provider with a pause or a budget shows even without usage in the range.
  for (const pause of scheduler?.limit_pauses ?? []) {
    if (new Date(pause.paused_until).getTime() <= now) continue
    const key = `${pause.account}/${pause.agent_type}`
    const found = card(key, null)
    if (found.pausedUntil === null || pause.paused_until > found.pausedUntil) {
      found.pausedUntil = pause.paused_until
    }
  }
  for (const budget of budgets ?? []) {
    const matching = [...cards.values()].filter((c) => c.account === budget.account)
    for (const found of matching) {
      found.budgetToday = percentOf(budget.spent_today_usd, budget.daily_usd)
      found.budgetMonth = percentOf(budget.spent_usd, budget.monthly_usd)
    }
  }

  for (const found of cards.values()) {
    found.tokenTotal =
      found.tokens.input + found.tokens.output + found.tokens.cacheRead + found.tokens.cacheWrite
    const count = requests.get(found.key)
    found.partial = count !== undefined && count.costed < count.requests
    found.points.sort((a, b) => a.x - b.x)
  }
  return [...cards.values()].sort((a, b) => b.costUsd - a.costUsd || a.key.localeCompare(b.key))
}

/** The worst budget of a card, in percent: the larger of today and this month, or `null` without a budget. */
export function budgetPercent(card: Pick<ProviderCard, 'budgetToday' | 'budgetMonth'>): number | null {
  const values = [card.budgetToday, card.budgetMonth].filter((v): v is number => v !== null)
  return values.length > 0 ? Math.max(...values) : null
}

export interface AgentCounts {
  waiting: number
  working: number
  done: number
}

/** The agents of the status line: waiting for the person, working now and finished but not seen. */
export function agentCounts(
  waiting: number | null | undefined,
  scheduler: Pick<Schemas['Scheduler'], 'agent_types'> | null | undefined,
  done: number | null | undefined,
): AgentCounts {
  return {
    waiting: waiting ?? 0,
    working: (scheduler?.agent_types ?? []).reduce((sum, type) => sum + type.running, 0),
    done: done ?? 0,
  }
}

/** What the status line shows about a provider: a pause after a usage limit or the share of a budget. */
export interface StatusItem {
  key: string
  kind: 'paused' | 'budget'
  /** The account and the agent type for a pause, the account for a budget. */
  provider: string
  /** The end of the pause, for `paused`. */
  until: string | null
  /** The budget spent in percent, the larger of today and this month, for `budget`. */
  percent: number | null
}

/** The pauses that are not over and the budgets, each once. A budget without an amount shows nothing. */
export function statusItems(
  budgets: Schemas['Budget'][] | null | undefined,
  scheduler: Pick<Schemas['Scheduler'], 'limit_pauses'> | null | undefined,
  now: number = Date.now(),
): StatusItem[] {
  const items: StatusItem[] = []
  for (const pause of scheduler?.limit_pauses ?? []) {
    if (new Date(pause.paused_until).getTime() <= now) continue
    const provider = `${pause.account}/${pause.agent_type}`
    items.push({
      key: `paused:${provider}`,
      kind: 'paused',
      provider,
      until: pause.paused_until,
      percent: null,
    })
  }
  for (const budget of budgets ?? []) {
    const percent = budgetPercent({
      budgetToday: percentOf(budget.spent_today_usd, budget.daily_usd),
      budgetMonth: percentOf(budget.spent_usd, budget.monthly_usd),
    })
    if (percent === null) continue
    items.push({
      key: `budget:${budget.account}`,
      kind: 'budget',
      provider: budget.account,
      until: null,
      percent,
    })
  }
  return items
}
