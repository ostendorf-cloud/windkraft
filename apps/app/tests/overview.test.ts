// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import {
  accountTitle,
  agentCounts,
  budgetPercent,
  isOverviewRange,
  overviewRanges,
  providerCards,
  runsByRunner,
  sessionOwnerKey,
  seriesWindow,
  statusLineLeft,
} from '../app/utils/overview'

const now = Date.parse('2026-12-21T12:00:30Z')

describe('seriesWindow', () => {
  const cases = [
    { range: '1h', hours: 1, bucket: '1m', seconds: 60 },
    { range: '24h', hours: 24, bucket: '15m', seconds: 900 },
    { range: '7d', hours: 168, bucket: '1h', seconds: 3600 },
    { range: '30d', hours: 720, bucket: '6h', seconds: 21_600 },
  ] as const

  for (const c of cases) {
    it(`covers ${c.range} with at most 1000 buckets`, () => {
      const window = seriesWindow(c.range, now)
      const span = Date.parse(window.to) - Date.parse(window.from)
      expect(span).toBe(c.hours * 3_600_000)
      expect(window.bucket).toBe(c.bucket)
      expect(window.bucketSeconds).toBe(c.seconds)
      expect(span / 1000 / c.seconds).toBeLessThanOrEqual(1000)
    })
  }

  it('ends at the next whole minute, so the request holds for a minute', () => {
    expect(seriesWindow('24h', now).to).toBe('2026-12-21T12:01:00.000Z')
    expect(seriesWindow('24h', now + 20_000).to).toBe('2026-12-21T12:01:00.000Z')
    expect(seriesWindow('24h', Date.parse('2026-12-21T12:01:00Z')).to).toBe('2026-12-21T12:01:00.000Z')
  })
})

describe('isOverviewRange', () => {
  it('knows the four ranges and nothing else', () => {
    for (const range of overviewRanges) expect(isOverviewRange(range)).toBe(true)
    for (const other of ['365d', '', 'week', null, undefined]) expect(isOverviewRange(other)).toBe(false)
  })
})

const run = (state: Schemas['RunState']): Schemas['Run'] => ({
  id: `run-${state}`,
  session_id: 's',
  attempt: 1,
  state,
  cols: 80,
  rows: 24,
  recording_size: 0,
  brief_bytes: null,
  plugins: null,
  skills: null,
  started_at: '2026-12-21T11:00:00Z',
  created_at: '2026-12-21T10:59:00Z',
})

function session(id: string, runner: string, runs: Schemas['Run'][], ended = false): Schemas['Session'] {
  return {
    id,
    task_id: `task-${id}`,
    task_number: 7,
    task_title: `Title ${id}`,
    message_id: null,
    opinion_round_id: null,
    orchestrator_turn_id: null,
    usage_review_id: null,
    projects: [{ id: `project-${id}`, name: `Project ${id}` }],
    step_key: 'implement',
    step_name: 'Implement',
    runner_id: runner,
    runner_name: 'workstation',
    account: 'personal',
    agent_type: 'claude',
    model: 'sonnet',
    thinking: '',
    runs,
    ended,
    created_at: '2026-12-21T10:00:00Z',
    updated_at: '2026-12-21T11:00:00Z',
  }
}

describe('runsByRunner', () => {
  it('keeps live runs, groups them by runner and ignores the rest', () => {
    const map = runsByRunner([
      session('a', 'r1', [run('running')]),
      session('b', 'r1', [run('starting')]),
      session('c', 'r2', [run('running')]),
      session('d', 'r2', [run('failed'), run('succeeded')]),
      session('e', 'r3', [run('running')], true),
      session('f', 'r3', []),
    ])
    expect([...map.keys()].sort()).toEqual(['r1', 'r2'])
    expect(map.get('r1')?.map((r) => r.sessionId)).toEqual(['a', 'b'])
    expect(map.get('r2')?.map((r) => r.sessionId)).toEqual(['c'])
  })

  it('judges a session by its last run', () => {
    const map = runsByRunner([session('a', 'r1', [run('failed'), run('running')])])
    expect(map.get('r1')?.[0]).toMatchObject({
      kind: 'task',
      targetId: 'task-a',
      number: 7,
      title: 'Title a',
      projects: [{ id: 'project-a', name: 'Project a' }],
      stepName: 'Implement',
      agentType: 'claude',
      state: 'running',
      startedAt: '2026-12-21T11:00:00Z',
    })
  })

  it('links a turn of an earlier chat without a task to its session', () => {
    const turn: Schemas['Session'] = {
      ...session('t', 'r1', [run('running')]),
      task_id: null,
      task_number: null,
      task_title: null,
      message_id: null,
      opinion_round_id: null,
    }
    expect(runsByRunner([turn]).get('r1')?.[0]).toMatchObject({
      kind: 'chat',
      targetId: 't',
      number: null,
    })
    expect(sessionOwnerKey(turn)).toBe('session.earlierChat')
    expect(sessionOwnerKey({ ...turn, task_id: 'task-4' })).toBeNull()
  })

  it('links the sorting of a message to its session and gives it no number', () => {
    const sort: Schemas['Session'] = {
      ...session('s', 'r1', [run('running')]),
      task_id: null,
      task_number: null,
      task_title: null,
      message_id: 'message-1',
      opinion_round_id: null,
    }
    expect(runsByRunner([sort]).get('r1')?.[0]).toMatchObject({
      kind: 'sort',
      targetId: 's',
      number: null,
    })
  })

  it('names a turn of the orchestrator, links its session and gives it no number', () => {
    const turn: Schemas['Session'] = {
      ...session('o', 'r1', [run('running')]),
      task_id: null,
      task_number: null,
      task_title: null,
      orchestrator_turn_id: 'turn-1',
      usage_review_id: null,
    }
    expect(runsByRunner([turn]).get('r1')?.[0]).toMatchObject({
      kind: 'orchestrator',
      targetId: 'o',
      number: null,
    })
    expect(sessionOwnerKey(turn)).toBe('orchestrator.name')
    expect(
      sessionOwnerKey({ task_id: null, message_id: 'm', orchestrator_turn_id: null, usage_review_id: null }),
    ).toBe('session.sorting')
    expect(
      sessionOwnerKey({ task_id: 't', message_id: null, orchestrator_turn_id: null, usage_review_id: null }),
    ).toBeNull()
    expect(
      sessionOwnerKey({ task_id: null, message_id: null, orchestrator_turn_id: null, usage_review_id: 'r' }),
    ).toBe('session.usageReview')
  })

  it('falls back to the creation of a run that has not started', () => {
    const waiting = { ...run('starting'), started_at: null }
    expect(runsByRunner([session('a', 'r1', [waiting])]).get('r1')?.[0]?.startedAt).toBe(
      '2026-12-21T10:59:00Z',
    )
  })
})

const sums = (over: Partial<Schemas['UsageSums']> = {}): Schemas['UsageSums'] => ({
  runs: 1,
  requests: 2,
  costed_requests: 2,
  estimated_requests: 0,
  input_tokens: 100,
  output_tokens: 50,
  cache_read_tokens: 10,
  cache_creation_tokens: 5,
  cache_share: null,
  split_requests: 0,
  cost_by_kind: null,
  cache_saved_usd: null,
  cost_usd: 1.5,
  run_seconds: 60,
  ...over,
})

function series(points: { key: string | null; start: string; over?: Partial<Schemas['UsageSums']> }[]) {
  return {
    from: '2026-12-20T12:00:00Z',
    to: '2026-12-21T12:00:00Z',
    bucket: '15m',
    group_by: 'account',
    points: points.map((p) => ({
      ...sums(p.over),
      start: p.start,
      key: p.key,
      label: p.key,
      family: null,
      merged_pull_requests: null,
      merged_changes: null,
    })),
    totals: sums(),
    merged_pull_requests: 0,
    merged_changes: { tasks: 0, lines_added: 0, lines_removed: 0, tokens: 0 },
    groups: [],
    previous: null,
    averages: null,
    failed_or_repeated: null,
  } satisfies Schemas['UsageSeries']
}

const budget = (over: Partial<Schemas['Budget']> = {}): Schemas['Budget'] => ({
  account: 'personal',
  monthly_usd: 200,
  daily_usd: 20,
  spent_usd: 50,
  spent_today_usd: 5,
  period_start: '2026-12-01T00:00:00Z',
  day_start: '2026-12-21T00:00:00Z',
  exceeded: false,
  ...over,
})

const account = (name: string, over: Partial<Schemas['ProviderAccount']> = {}) =>
  ({
    name,
    provider: 'claude',
    paused_until: null,
    limits: [],
    runners: [],
    reserve_percent: 10,
    ...over,
  }) as Schemas['ProviderAccount']

describe('providerCards', () => {
  const data = series([
    { key: 'personal', start: '2026-12-21T10:15:00Z' },
    { key: 'personal', start: '2026-12-21T10:00:00Z' },
    { key: 'team', start: '2026-12-21T10:00:00Z', over: { cost_usd: 4 } },
  ])
  const accounts = [account('personal'), account('team', { provider: 'codex' })]

  it('sums tokens and cost per account, the dearest first, with the points in time order', () => {
    const cards = providerCards(data, accounts, [], now)
    expect(cards.map((c) => c.account)).toEqual(['team', 'personal'])
    const claude = cards[1]!
    expect(claude.tokens).toEqual({ input: 200, output: 100, cacheRead: 20, cacheWrite: 10 })
    expect(claude.tokenTotal).toBe(330)
    expect(claude.costUsd).toBe(3)
    expect(claude.points.map((p) => p.x)).toEqual([
      Date.parse('2026-12-21T10:00:00Z'),
      Date.parse('2026-12-21T10:15:00Z'),
    ])
    expect(claude.points[0]?.y).toBe(165)
    expect(claude).toMatchObject({ agentType: 'claude', partial: false })
  })

  it('has a card for an account without usage and without a runner, sorted by name', () => {
    const cards = providerCards(data, [...accounts, account('zulu'), account('alpha')], [], now)
    expect(cards.map((c) => c.account)).toEqual(['team', 'personal', 'alpha', 'zulu'])
    expect(cards[2]).toMatchObject({ tokenTotal: 0, costUsd: 0, partial: false })
    expect(cards[2]?.details?.runners).toEqual([])
  })

  it('shows an account only the usage names and the runs without an account', () => {
    const cards = providerCards(
      series([
        { key: 'removed', start: '2026-12-21T10:00:00Z' },
        { key: '', start: '2026-12-21T10:00:00Z' },
      ]),
      [],
      [],
      now,
    )
    expect(cards.map((c) => c.account)).toEqual(['', 'removed'])
    expect(cards.every((c) => c.details === null && c.agentType === null)).toBe(true)
  })

  it('has no card for runs without an account when there are none', () => {
    expect(providerCards(data, accounts, [], now).some((c) => c.account === '')).toBe(false)
  })

  it('still shows the usage when the accounts cannot be read', () => {
    expect(providerCards(data, null, [], now).map((c) => c.account)).toEqual(['team', 'personal'])
  })

  it('has no budget percent and no pause without a budget and a pause', () => {
    for (const card of providerCards(data, accounts, [], now)) {
      expect(card.budgetToday).toBeNull()
      expect(card.budgetMonth).toBeNull()
      expect(card.pausedUntil).toBeNull()
      expect(budgetPercent(card)).toBeNull()
    }
  })

  it('gives the budget of an account to its card as percent', () => {
    const cards = providerCards(data, accounts, [budget()], now)
    const claude = cards.find((c) => c.account === 'personal')!
    expect(claude.budgetToday).toBe(25)
    expect(claude.budgetMonth).toBe(25)
    expect(budgetPercent(claude)).toBe(25)
    expect(cards.find((c) => c.account === 'team')?.budgetToday).toBeNull()
  })

  it('handles a budget with only one of the two amounts and one that is exceeded', () => {
    const [claude] = providerCards(
      series([{ key: 'personal', start: '2026-12-21T10:00:00Z' }]),
      accounts.slice(0, 1),
      [budget({ daily_usd: null, spent_usd: 250 })],
      now,
    )
    expect(claude?.budgetToday).toBeNull()
    expect(claude?.budgetMonth).toBe(125)
    expect(budgetPercent(claude!)).toBe(125)
  })

  it('takes the pause from the account and ignores one that is over', () => {
    const cards = providerCards(
      undefined,
      [
        account('personal', { paused_until: '2026-12-21T18:00:00Z' }),
        account('team', { paused_until: '2026-12-21T11:00:00Z' }),
      ],
      [],
      now,
    )
    expect(cards.map((c) => c.pausedUntil)).toEqual(['2026-12-21T18:00:00Z', null])
  })

  it('marks the cost as partial when requests carry no cost', () => {
    const [card] = providerCards(
      series([{ key: 'personal', start: '2026-12-21T10:00:00Z', over: { costed_requests: 1 } }]),
      [],
      [],
      now,
    )
    expect(card?.partial).toBe(true)
  })

  it('marks the cost that windkraft estimated', () => {
    const [own, estimated] = providerCards(
      series([
        { key: 'personal', start: '2026-12-21T10:00:00Z', over: { cost_usd: 3 } },
        { key: 'team', start: '2026-12-21T10:00:00Z', over: { estimated_requests: 2 } },
      ]),
      [],
      [],
      now,
    )
    expect([own?.estimated, estimated?.estimated]).toEqual([false, true])
  })

  it('is empty without data and skips points without a key', () => {
    expect(providerCards(undefined, undefined, undefined, now)).toEqual([])
    expect(providerCards(series([{ key: null, start: '2026-12-21T10:00:00Z' }]), [], null, now)).toEqual([])
  })
})

describe('accountTitle', () => {
  const t = (key: string) => key

  it('names the program and the account', () => {
    expect(accountTitle({ account: 'pro', agentType: 'codex' }, t)).toBe('signIn.agent.codex: pro')
  })

  it('names an account without a program by itself, and the runs without an account', () => {
    expect(accountTitle({ account: 'old', agentType: null }, t)).toBe('old')
    expect(accountTitle({ account: '', agentType: null }, t)).toBe('usage.noAccount')
  })
})

describe('agentCounts', () => {
  it('sums the running agents of all types', () => {
    const scheduler = {
      agent_types: [
        { agent_type: 'claude', slots: 2, running: 1 },
        { agent_type: 'codex', slots: 2, running: 2 },
      ],
    } satisfies Pick<Schemas['Scheduler'], 'agent_types'>
    expect(agentCounts(3, scheduler)).toEqual({ waiting: 3, working: 3 })
  })

  it('counts zero for what is not loaded', () => {
    expect(agentCounts(undefined, undefined)).toEqual({ waiting: 0, working: 0 })
  })
})

describe('statusLineLeft', () => {
  it('shows what needs the person only when there is something', () => {
    expect(statusLineLeft({ waiting: 0, working: 0 })).toMatchObject({ needYou: null, working: false })
    expect(statusLineLeft({ waiting: 2, working: 0 })).toMatchObject({ needYou: 2, working: false })
  })

  it('shows the dot while any run is running, whatever the count of the person', () => {
    expect(statusLineLeft({ waiting: 0, working: 1 })).toMatchObject({ needYou: null, working: true })
    expect(statusLineLeft({ waiting: 3, working: 4 })).toMatchObject({ needYou: 3, working: true })
  })

  it('shows the running tasks also at zero, and nothing before the scheduler answered', () => {
    const counts = { waiting: 0, working: 0 }
    expect(statusLineLeft(counts).running).toBeNull()
    for (const n of [0, 1, 24]) expect(statusLineLeft(counts, n).running).toBe(n)
  })
})
