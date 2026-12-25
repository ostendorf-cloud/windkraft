// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { ChartPoint } from './chart'
import type { MetricsRange } from './runner-metrics'
import { costIsEstimated } from './usage-report'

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
  /** The link of the run: a task, else the session. `chat` is a turn of an earlier chat without a task. */
  kind: 'task' | 'chat' | 'sort' | 'orchestrator' | 'review'
  targetId: string
  /** Null for a run that belongs to no task. */
  number: number | null
  title: string
  /** The projects the run works on. The sorting of a message has none until it produced something. */
  projects: Schemas['SessionProject'][]
  stepName: string
  agentType: Schemas['AgentType']
  /** The provider account, empty for a session from before accounts. */
  account: string
  state: Schemas['RunState']
  startedAt: string | null
}

/** Live is a run that is starting or running. A session that ended has none. */
function liveRunOf(session: Schemas['Session']): LiveRun | null {
  if (session.ended) return null
  const run = session.runs.at(-1)
  if (!run || (run.state !== 'starting' && run.state !== 'running')) return null
  const isSort = session.message_id !== null
  const isOrchestrator = session.orchestrator_turn_id !== null
  const isReview = !!session.usage_review_id
  const isChat = !isSort && !isOrchestrator && !isReview && session.task_id === null
  const own = isSort || isOrchestrator || isReview || isChat
  return {
    sessionId: session.id,
    kind: isSort ? 'sort' : isOrchestrator ? 'orchestrator' : isReview ? 'review' : isChat ? 'chat' : 'task',
    targetId: (own ? session.id : session.task_id) ?? '',
    number: own ? null : (session.task_number ?? 0),
    title: session.task_title ?? '',
    projects: session.projects,
    stepName: session.step_name,
    agentType: session.agent_type,
    account: session.account,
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

/** The tokens of one account in the range. */
export interface ProviderTokens {
  input: number
  output: number
  cacheRead: number
  cacheWrite: number
}

type Account = Schemas['ProviderAccount']

export interface ProviderCard {
  /** The name of the account, empty for the runs without one. */
  account: string
  /** The program of the account, or `null` when only the usage names it. */
  agentType: Account['provider'] | null
  tokens: ProviderTokens
  /** All tokens of the range. */
  tokenTotal: number
  costUsd: number
  /** True when some requests carry no cost, so the cost is too low. */
  partial: boolean
  /** True when windkraft estimated a part of the cost. */
  estimated: boolean
  /** The tokens per bucket, for the line. */
  points: ChartPoint[]
  /** The part of the daily budget spent today, 0 and up, or `null` without a daily budget. */
  budgetToday: number | null
  /** The part of the monthly budget spent this month, 0 and up, or `null` without a monthly budget. */
  budgetMonth: number | null
  /** The end of the pause after a usage limit, or `null` when the account is not paused. */
  pausedUntil: string | null
  /** The account as the server lists it, or `null` when only the usage names it. */
  details: Account | null
}

const emptyTokens = (): ProviderTokens => ({ input: 0, output: 0, cacheRead: 0, cacheWrite: 0 })

/** The title of a card: the name of the agent program and the account, such as `Codex: pro`. */
export function accountTitle(
  card: Pick<ProviderCard, 'account' | 'agentType'>,
  t: (key: string) => string,
): string {
  if (card.account === '') return t('usage.noAccount')
  return card.agentType === null ? card.account : `${t(`signIn.agent.${card.agentType}`)}: ${card.account}`
}

const percentOf = (spent: number, budget: number | null) =>
  budget !== null && budget > 0 ? (spent / budget) * 100 : null

/**
 * One card per account, also without usage, sorted by cost with the largest first and then by name. The usage
 * is grouped by `account`. An account that only the usage names has a card too, and so have the runs without
 * an account, when there are any. `accounts` is `null` while they cannot be read: the usage still shows.
 */
export function providerCards(
  series: Schemas['UsageSeries'] | null | undefined,
  accounts: Account[] | null | undefined,
  budgets: Schemas['Budget'][] | null | undefined,
  now: number = Date.now(),
): ProviderCard[] {
  const cards = new Map<string, ProviderCard>()
  const requests = new Map<string, { requests: number; costed: number }>()
  const card = (account: string): ProviderCard => {
    let found = cards.get(account)
    if (!found) {
      found = {
        account,
        agentType: null,
        tokens: emptyTokens(),
        tokenTotal: 0,
        costUsd: 0,
        partial: false,
        estimated: false,
        points: [],
        budgetToday: null,
        budgetMonth: null,
        pausedUntil: null,
        details: null,
      }
      cards.set(account, found)
    }
    return found
  }

  for (const details of accounts ?? []) {
    const found = card(details.name)
    found.details = details
    found.agentType = details.provider
    const until = details.paused_until
    if (until && new Date(until).getTime() > now) found.pausedUntil = until
  }

  for (const point of series?.points ?? []) {
    if (point.key === null) continue
    const found = card(point.key)
    found.tokens.input += point.input_tokens
    found.tokens.output += point.output_tokens
    found.tokens.cacheRead += point.cache_read_tokens
    found.tokens.cacheWrite += point.cache_creation_tokens
    found.costUsd += point.cost_usd
    found.estimated ||= costIsEstimated(point)
    const count = requests.get(point.key) ?? { requests: 0, costed: 0 }
    count.requests += point.requests
    count.costed += point.costed_requests
    requests.set(point.key, count)
    found.points.push({
      x: new Date(point.start).getTime(),
      y: point.input_tokens + point.output_tokens + point.cache_read_tokens + point.cache_creation_tokens,
    })
  }

  for (const budget of budgets ?? []) {
    const found = cards.get(budget.account)
    if (!found) continue
    found.budgetToday = percentOf(budget.spent_today_usd, budget.daily_usd)
    found.budgetMonth = percentOf(budget.spent_usd, budget.monthly_usd)
  }

  for (const found of cards.values()) {
    found.tokenTotal =
      found.tokens.input + found.tokens.output + found.tokens.cacheRead + found.tokens.cacheWrite
    const count = requests.get(found.account)
    found.partial = count !== undefined && count.costed < count.requests
    found.points.sort((a, b) => a.x - b.x)
  }
  return [...cards.values()].sort((a, b) => b.costUsd - a.costUsd || a.account.localeCompare(b.account))
}

/** The worst budget of a card, in percent: the larger of today and this month, or `null` without a budget. */
export function budgetPercent(card: Pick<ProviderCard, 'budgetToday' | 'budgetMonth'>): number | null {
  const values = [card.budgetToday, card.budgetMonth].filter((v): v is number => v !== null)
  return values.length > 0 ? Math.max(...values) : null
}

export interface AgentCounts {
  waiting: number
  working: number
}

/** The agents of the status line: waiting for the person and working now. */
export function agentCounts(
  waiting: number | null | undefined,
  scheduler: Pick<Schemas['Scheduler'], 'agent_types'> | null | undefined,
): AgentCounts {
  return {
    waiting: waiting ?? 0,
    working: (scheduler?.agent_types ?? []).reduce((sum, type) => sum + type.running, 0),
  }
}

/**
 * The left side of the status line: the count of what needs the person only when it is above zero, the count
 * of running tasks, also at zero and `null` until the scheduler answered, and whether work is in progress.
 */
export function statusLineLeft(
  counts: AgentCounts,
  runningTasks?: number,
): { needYou: number | null; running: number | null; working: boolean } {
  return {
    needYou: counts.waiting > 0 ? counts.waiting : null,
    running: runningTasks ?? null,
    working: counts.working > 0,
  }
}

/** The message key that names the owner of a session that has no task, else `null`. */
export function sessionOwnerKey(
  session: Pick<Schemas['Session'], 'task_id' | 'message_id' | 'orchestrator_turn_id' | 'usage_review_id'>,
): string | null {
  if (session.usage_review_id) return 'session.usageReview'
  if (session.orchestrator_turn_id) return 'orchestrator.name'
  if (session.message_id) return 'session.sorting'
  return session.task_id === null ? 'session.earlierChat' : null
}
