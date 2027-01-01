// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { describe, expect, it } from 'vitest'
import {
  budgetsWith,
  needsBudget,
  newAccount,
  preselectAccount,
  programState,
  programMissing,
  runnerMissing,
  verdict,
} from '../app/utils/host-runner'

type Runner = Schemas['Runner']
type Capacity = Schemas['RunnerCapacityState']
type Account = Schemas['ProviderAccount']

const now = Date.parse('2026-12-22T12:00:00Z')

function capacity(over: Partial<Capacity> = {}, signIn: Partial<Schemas['RunnerSignIn']> = {}): Capacity {
  return {
    agent_type: 'claude',
    slots: 1,
    account: 'claude-a',
    sign_in_command: 'claude auth login',
    sign_in: {
      state: 'signed_in',
      kind: 'subscription',
      ends_at: null,
      reason: null,
      checked_at: null,
      checking: false,
      ...signIn,
    },
    ...over,
  }
}

function account(over: Partial<Account> = {}): Account {
  return {
    name: 'claude-a',
    family: 'anthropic',
    provider: 'claude',
    billing: 'subscription',
    reserve_percent: 20,
    public_projects: false,
    limits: [],
    runners: [],
    usage: { today_tokens: 0, week_tokens: 0 },
    ...over,
  } as Account
}

function runner(over: Partial<Runner> = {}): Runner {
  return {
    id: 'r1',
    name: 'r1',
    enabled: true,
    read_access: true,
    priority: 0,
    connected: true,
    live_runs: 0,
    live_checks: 0,
    hours: null,
    outside_hours_until: null,
    agent_types: ['claude', 'codex', 'opencode'],
    capacity: [capacity()],
    problems: [],
    created_at: '2026-12-22T00:00:00Z',
    updated_at: '2026-12-22T00:00:00Z',
    ...over,
  }
}

const states = (r: Runner, accounts: Account[]) => r.capacity.map((c) => programState(r, c, accounts))
const judge = (r: Runner, accounts: Account[] = [account()]) => verdict(r, states(r, accounts), now)
const missing = (c: Capacity, accounts: Account[] = [account()], r: Runner = runner()) =>
  programState(r, c, accounts).missing

describe('the preselected account', () => {
  const second = account({ name: 'claude-b' })
  const other = account({ name: 'codex-a', provider: 'codex', family: 'openai' })

  it('is the account of the capacity', () => {
    expect(preselectAccount(capacity({ account: 'claude-b' }), [account(), second])).toBe('claude-b')
  })
  it('is a new account when the program has none', () => {
    expect(preselectAccount(capacity({ account: null }), [other])).toBe(newAccount)
  })
  it('is the only account of the program', () => {
    expect(preselectAccount(capacity({ account: null }), [account(), other])).toBe('claude-a')
  })
  it('is nothing when several accounts fit', () => {
    expect(preselectAccount(capacity({ account: null }), [account(), second])).toBe('')
  })
})

describe('what a program misses', () => {
  it('is nothing for a signed-in program with an account', () => {
    expect(missing(capacity())).toEqual([])
  })
  it.each([
    ['noSlots', capacity({ slots: 0 })],
    ['noAccount', capacity({ account: null })],
    ['signedOut', capacity({}, { state: 'signed_out', kind: null })],
    ['signInKind', capacity({}, { kind: 'api_key' })],
    ['notFound', capacity({ agent_type: 'antigravity', account: null })],
  ])('names %s', (reason, c) => {
    expect(missing(c)).toContain(reason)
  })
  it.each(['billing_unknown', 'api_without_budget', 'limit_pause', 'budget_spent', 'below_reserve'] as const)(
    'passes on %s of the account',
    (reason) => {
      expect(
        missing(capacity({}, { state: 'unknown', kind: null }), [account({ blocked_by: reason })]),
      ).toEqual([reason])
    },
  )
  it('does not say that the runner cannot tell for a signed-out program', () => {
    const c = capacity({}, { state: 'signed_out', kind: null })
    expect(programState(runner(), c, [account()]).signIn).toBe('none')
  })
  it('does not judge the old sign-in state while a check runs', () => {
    expect(missing(capacity({}, { state: 'signed_out', checking: true }))).toEqual([])
  })
})

describe('what the runner misses', () => {
  it.each([
    ['disabled', { enabled: false }],
    ['disconnected', { connected: false }],
    ['notReady', { not_ready: { cause: 'disk', reason: 'full', since: '2026-12-22T00:00:00Z' } }],
    ['refused', { refused: { reason: 'busy', until: '2026-12-22T13:00:00Z' } }],
  ] as const)('names %s and is not ready', (reason, over) => {
    const r = runner(over)
    expect(runnerMissing(r, now)).toEqual([reason])
    expect(judge(r)).toBe('notReady')
  })
  it('names the hours of an enabled runner only', () => {
    const until = '2026-12-22T18:00:00Z'
    expect(runnerMissing(runner({ outside_hours_until: until }), now)).toEqual(['outsideHours'])
    expect(runnerMissing(runner({ enabled: false, outside_hours_until: until }), now)).toEqual(['disabled'])
  })
  it('forgets a refusal that is over', () => {
    expect(judge(runner({ refused: { reason: 'busy', until: '2026-12-22T11:00:00Z' } }))).toBe('ready')
  })
})

describe('the verdict', () => {
  it('is ready with one ready program and one that is not', () => {
    const r = runner({ capacity: [capacity(), capacity({ agent_type: 'codex', account: null })] })
    expect(judge(r)).toBe('ready')
  })
  it('is never plain ready for a sign-in the runner cannot tell', () => {
    expect(judge(runner({ capacity: [capacity({}, { state: 'unknown', kind: null })] }))).toBe(
      'readyWithNotes',
    )
  })
  it('has notes when the runner reports problems', () => {
    expect(judge(runner({ problems: ['mise is old'] }))).toBe('readyWithNotes')
  })
  it('is checking while the only complete program is asked', () => {
    expect(judge(runner({ capacity: [capacity({}, { checking: true })] }))).toBe('checking')
  })
  it('is not ready while a program is asked that misses more', () => {
    expect(judge(runner({ capacity: [capacity({ account: null }, { checking: true })] }))).toBe('notReady')
  })
  it('is ready for a program without a login', () => {
    const open = account({ name: 'open', provider: 'opencode', family: 'other' })
    const c = capacity({ agent_type: 'opencode', account: 'open' }, { state: 'unknown', kind: null })
    expect(judge(runner({ capacity: [c] }), [open])).toBe('ready')
  })
  it('is not ready without a program', () => {
    expect(judge(runner({ capacity: [] }))).toBe('notReady')
  })
})

describe('budgets', () => {
  const old = {
    account: 'older',
    daily_usd: null,
    monthly_usd: 50,
    spent_usd: 1,
    spent_today_usd: 0,
  } as Schemas['Budget']

  it('is needed for an account that pays per use and has none', () => {
    expect(needsBudget('api', 'new', [old])).toBe(true)
    expect(needsBudget('api', 'older', [old])).toBe(false)
    expect(needsBudget('subscription', 'new', [])).toBe(false)
  })
  it('keeps the other budgets', () => {
    expect(budgetsWith([old], 'new', { daily: '5', monthly: '' })).toEqual({
      body: [
        { account: 'older', daily_usd: null, monthly_usd: 50 },
        { account: 'new', daily_usd: 5, monthly_usd: null },
      ],
      problem: null,
    })
  })
  it('names the problem of the new amounts', () => {
    expect(budgetsWith([old], 'new', { daily: '', monthly: '' }).problem).toBe('none')
    expect(budgetsWith([old], 'new', { daily: '-1', monthly: '' }).problem).toBe('daily')
  })
})

it('distinguishes registration, an empty report and recovery even while offline', () => {
  const status = capacity({}, { state: 'signed_in' }).sign_in
  const registered = runner({ connected: false, version: null, last_seen_at: null, agent_types: [] })
  expect(programMissing(registered, 'codex', status)).toBe(false)
  const refused = { ...registered, version: '1' }
  expect(programMissing(refused, 'codex', status)).toBe(false)
  const reported = { ...refused, last_seen_at: '2026-12-22T00:00:00Z' }
  expect(programMissing(reported, 'codex', status)).toBe(true)
  expect(programMissing({ ...reported, agent_types: ['codex'] }, 'codex', status)).toBe(false)
  expect(programMissing(undefined, 'codex', { ...status, reason: 'program_missing' })).toBe(true)
})
