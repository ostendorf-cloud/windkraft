// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import {
  agentCounts,
  budgetPercent,
  isOverviewRange,
  overviewRanges,
  providerCards,
  runsByRunner,
  seriesWindow,
  splitProviderKey,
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
  started_at: '2026-12-21T11:00:00Z',
  created_at: '2026-12-21T10:59:00Z',
})

function session(id: string, runner: string, runs: Schemas['Run'][], ended = false): Schemas['Session'] {
  return {
    id,
    task_id: `task-${id}`,
    task_number: 7,
    task_title: `Title ${id}`,
    initiative_id: null,
    initiative_number: null,
    message_id: null,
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
      stepName: 'Implement',
      agentType: 'claude',
      state: 'running',
      startedAt: '2026-12-21T11:00:00Z',
    })
  })

  it('links a turn of an initiative to the initiative', () => {
    const turn: Schemas['Session'] = {
      ...session('t', 'r1', [run('running')]),
      task_id: null,
      task_number: null,
      task_title: null,
      initiative_id: 'init-1',
      initiative_number: 4,
      message_id: null,
    }
    expect(runsByRunner([turn]).get('r1')?.[0]).toMatchObject({
      kind: 'initiative',
      targetId: 'init-1',
      number: 4,
    })
  })

  it('links the sorting of a message to its session and gives it no number', () => {
    const sort: Schemas['Session'] = {
      ...session('s', 'r1', [run('running')]),
      task_id: null,
      task_number: null,
      task_title: null,
      message_id: 'message-1',
    }
    expect(runsByRunner([sort]).get('r1')?.[0]).toMatchObject({
      kind: 'sort',
      targetId: 's',
      number: null,
    })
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
  input_tokens: 100,
  output_tokens: 50,
  cache_read_tokens: 10,
  cache_creation_tokens: 5,
  cost_usd: 1.5,
  run_seconds: 60,
  ...over,
})

function series(points: { key: string | null; start: string; over?: Partial<Schemas['UsageSums']> }[]) {
  return {
    from: '2026-12-20T12:00:00Z',
    to: '2026-12-21T12:00:00Z',
    bucket: '15m',
    group_by: 'provider',
    points: points.map((p) => ({
      ...sums(p.over),
      start: p.start,
      key: p.key,
      label: p.key,
      family: null,
      merged_pull_requests: null,
    })),
    totals: sums(),
    merged_pull_requests: 0,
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

describe('providerCards', () => {
  const data = series([
    { key: 'personal/claude', start: '2026-12-21T10:15:00Z' },
    { key: 'personal/claude', start: '2026-12-21T10:00:00Z' },
    { key: 'team/codex', start: '2026-12-21T10:00:00Z', over: { cost_usd: 4 } },
  ])

  it('sums tokens and cost per provider, the dearest first, with the points in time order', () => {
    const cards = providerCards(data, [], null, now)
    expect(cards.map((c) => c.key)).toEqual(['team/codex', 'personal/claude'])
    const claude = cards[1]!
    expect(claude.tokens).toEqual({ input: 200, output: 100, cacheRead: 20, cacheWrite: 10 })
    expect(claude.tokenTotal).toBe(330)
    expect(claude.costUsd).toBe(3)
    expect(claude.points.map((p) => p.x)).toEqual([
      Date.parse('2026-12-21T10:00:00Z'),
      Date.parse('2026-12-21T10:15:00Z'),
    ])
    expect(claude.points[0]?.y).toBe(165)
    expect(claude).toMatchObject({ account: 'personal', agentType: 'claude', partial: false })
  })

  it('has no budget percent and no pause without a budget and a pause', () => {
    for (const card of providerCards(data, [], { limit_pauses: [] }, now)) {
      expect(card.budgetToday).toBeNull()
      expect(card.budgetMonth).toBeNull()
      expect(card.pausedUntil).toBeNull()
      expect(budgetPercent(card)).toBeNull()
    }
  })

  it('gives the budget of an account to its providers as percent', () => {
    const cards = providerCards(data, [budget()], null, now)
    const claude = cards.find((c) => c.key === 'personal/claude')!
    expect(claude.budgetToday).toBe(25)
    expect(claude.budgetMonth).toBe(25)
    expect(budgetPercent(claude)).toBe(25)
    const other = cards.find((c) => c.key === 'team/codex')!
    expect(other.budgetToday).toBeNull()
  })

  it('handles a budget with only one of the two amounts and one that is exceeded', () => {
    const [claude] = providerCards(
      series([{ key: 'personal/claude', start: '2026-12-21T10:00:00Z' }]),
      [budget({ daily_usd: null, spent_usd: 250 })],
      null,
      now,
    )
    expect(claude?.budgetToday).toBeNull()
    expect(claude?.budgetMonth).toBe(125)
    expect(budgetPercent(claude!)).toBe(125)
  })

  it('matches a pause by account and agent type and ignores one that is over', () => {
    const pauses = {
      limit_pauses: [
        { account: 'personal', agent_type: 'claude', paused_until: '2026-12-21T18:00:00Z' },
        { account: 'personal', agent_type: 'codex', paused_until: '2026-12-21T11:00:00Z' },
        { account: 'other', agent_type: 'claude', paused_until: '2026-12-21T19:00:00Z' },
      ],
    } satisfies Pick<Schemas['Scheduler'], 'limit_pauses'>
    const cards = providerCards(data, [], pauses, now)
    expect(cards.find((c) => c.key === 'personal/claude')?.pausedUntil).toBe('2026-12-21T18:00:00Z')
    expect(cards.find((c) => c.key === 'team/codex')?.pausedUntil).toBeNull()
    // A pause over does not make a card. A pause of an account without usage does.
    expect(cards.find((c) => c.key === 'personal/codex')).toBeUndefined()
    expect(cards.find((c) => c.key === 'other/claude')?.pausedUntil).toBe('2026-12-21T19:00:00Z')
  })

  it('marks the cost as partial when requests carry no cost', () => {
    const [card] = providerCards(
      series([{ key: 'personal/claude', start: '2026-12-21T10:00:00Z', over: { costed_requests: 1 } }]),
      [],
      null,
      now,
    )
    expect(card?.partial).toBe(true)
  })

  it('is empty without data and skips points without a key', () => {
    expect(providerCards(undefined, undefined, undefined, now)).toEqual([])
    expect(providerCards(series([{ key: null, start: '2026-12-21T10:00:00Z' }]), [], null, now)).toEqual([])
  })
})

describe('splitProviderKey', () => {
  it('cuts at the last slash', () => {
    expect(splitProviderKey('personal/claude')).toEqual({ account: 'personal', agentType: 'claude' })
    expect(splitProviderKey('a/b/codex')).toEqual({ account: 'a/b', agentType: 'codex' })
    expect(splitProviderKey('solo')).toEqual({ account: 'solo', agentType: '' })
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
    expect(statusLineLeft({ waiting: 0, working: 0 })).toEqual({ needYou: null, working: false })
    expect(statusLineLeft({ waiting: 2, working: 0 })).toEqual({ needYou: 2, working: false })
  })

  it('shows the dot while any run is running, whatever the count of the person', () => {
    expect(statusLineLeft({ waiting: 0, working: 1 })).toEqual({ needYou: null, working: true })
    expect(statusLineLeft({ waiting: 3, working: 4 })).toEqual({ needYou: 3, working: true })
  })
})
