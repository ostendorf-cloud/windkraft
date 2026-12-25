// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import {
  accountWindows,
  addSums,
  bucketStarts,
  byAccount,
  byModel,
  byProject,
  costIsEstimated,
  costIsPartial,
  entriesOfSeries,
  familyKey,
  rangeFor,
  tokenBuckets,
  tokensOf,
  uncostedRequests,
  yieldPerLine,
  yieldPerMerge,
  type UsageEntry,
  budgetBody,
  budgetDrafts,
  isoDay,
  lastDays,
  rangeDays,
  rangeIsValid,
} from '../app/utils/usage-report'

const sums = {
  runs: 1,
  requests: 4,
  costed_requests: 4,
  estimated_requests: 0,
  input_tokens: 10,
  output_tokens: 5,
  cache_read_tokens: 2,
  cache_creation_tokens: 1,
  cost_usd: 1,
  run_seconds: 60,
}

describe('the range of a report', () => {
  it('uses the UTC day', () => {
    expect(isoDay(new Date('2026-12-20T23:59:59Z'))).toBe('2026-12-20')
  })

  it('ends today and starts 29 days before', () => {
    expect(lastDays(new Date('2026-12-20T10:00:00Z'))).toEqual({ from: '2026-11-21', to: '2026-12-20' })
    expect(lastDays(new Date('2026-12-20T10:00:00Z'), 1)).toEqual({ from: '2026-12-20', to: '2026-12-20' })
  })

  it('counts both ends', () => {
    expect(rangeDays('2026-12-01', '2026-12-01')).toBe(1)
    expect(rangeDays('2026-12-01', '2026-12-31')).toBe(31)
    expect(rangeDays('today', '2026-12-31')).toBeNull()
    expect(rangeDays('2026-13-01', '2026-12-31')).toBeNull()
  })

  it('accepts one to 366 days', () => {
    expect(rangeIsValid('2026-12-02', '2026-12-01')).toBe(false)
    expect(rangeIsValid('2026-12-01', '2026-12-01')).toBe(true)
    expect(rangeIsValid('2026-01-01', '2026-12-31')).toBe(true)
    expect(rangeIsValid('2024-01-01', '2024-12-31')).toBe(true)
    expect(rangeIsValid('2024-01-01', '2025-01-01')).toBe(false)
    expect(rangeIsValid('', '')).toBe(false)
  })
})

describe('budgets of the form', () => {
  const budget = {
    account: 'team-api',
    monthly_usd: 12.5,
    daily_usd: null,
    spent_usd: 1,
    spent_today_usd: 0,
    period_start: '2026-12-01T00:00:00Z',
    day_start: '2026-12-21T00:00:00Z',
    exceeded: false,
  }

  it('shows the amounts as text and a missing one as empty', () => {
    expect(budgetDrafts([budget, { ...budget, account: 'b', monthly_usd: null, daily_usd: 3 }])).toEqual([
      { account: 'team-api', monthly: '12.5', daily: '' },
      { account: 'b', monthly: '', daily: '3' },
    ])
  })

  it('builds the body and takes a comma as the decimal sign', () => {
    expect(
      budgetBody([
        { account: ' team-api ', monthly: '12,5', daily: '' },
        { account: 'other', monthly: '100', daily: '2' },
        { account: 'daily-only', monthly: '', daily: '0,5' },
        { account: '', monthly: '', daily: '' },
      ]),
    ).toEqual({
      body: [
        { account: 'team-api', monthly_usd: 12.5, daily_usd: null },
        { account: 'other', monthly_usd: 100, daily_usd: 2 },
        { account: 'daily-only', monthly_usd: null, daily_usd: 0.5 },
      ],
      errors: {},
    })
  })

  it('names the row that is not valid', () => {
    const result = budgetBody([
      { account: 'a', monthly: '1', daily: '' },
      { account: 'a', monthly: '2', daily: '' },
      { account: 'Bad Name', monthly: '2', daily: '' },
      { account: 'b', monthly: '0', daily: '' },
      { account: 'c', monthly: 'abc', daily: '' },
      { account: 'd', monthly: '', daily: '' },
      { account: 'e', monthly: '1', daily: '-1' },
    ])
    expect(result.errors).toEqual({
      1: 'duplicate',
      2: 'account',
      3: 'monthly',
      4: 'monthly',
      5: 'none',
      6: 'daily',
    })
    expect(result.body).toEqual([{ account: 'a', monthly_usd: 1, daily_usd: null }])
  })
})

const entry = (key: string, tokens: number, over: Partial<UsageEntry> = {}): UsageEntry => ({
  at: Date.parse('2026-12-01T00:00:00Z'),
  key,
  label: key,
  family: 'anthropic',
  merged: null,
  changes: null,
  sums: { ...sums, input_tokens: tokens, output_tokens: 0, cache_read_tokens: 0, cache_creation_tokens: 0 },
  ...over,
})

describe('rangeFor', () => {
  const now = new Date('2026-12-21T10:30:00Z')

  it('reads a preset from the series with the bucket of its length', () => {
    expect(rangeFor({ preset: '24h' }, now)).toEqual({
      kind: 'series',
      from: '2026-12-20T11:00:00.000Z',
      to: '2026-12-21T11:00:00.000Z',
      bucket: '1h',
    })
    expect(rangeFor({ preset: '7d' }, now)).toEqual({
      kind: 'series',
      from: '2026-12-14T12:00:00.000Z',
      to: '2026-12-21T12:00:00.000Z',
      bucket: '6h',
    })
    expect(rangeFor({ preset: '30d' }, now)).toEqual({
      kind: 'series',
      from: '2026-11-22T00:00:00.000Z',
      to: '2026-12-22T00:00:00.000Z',
      bucket: '1d',
    })
  })

  it('reads 90 days from the daily report', () => {
    expect(rangeFor({ preset: '90d' }, now)).toEqual({ kind: 'report', from: '2026-09-23', to: '2026-12-21' })
  })

  it('keeps the range until the bucket ends', () => {
    expect(rangeFor({ preset: '24h' }, new Date('2026-12-21T10:59:59Z'))).toEqual(
      rangeFor({ preset: '24h' }, now),
    )
  })

  it('picks the bucket of a custom range by its length', () => {
    expect(rangeFor({ from: '2026-12-20', to: '2026-12-21' }, now)).toMatchObject({
      kind: 'series',
      bucket: '1h',
      from: '2026-12-20T00:00:00.000Z',
      to: '2026-12-22T00:00:00.000Z',
    })
    expect(rangeFor({ from: '2026-12-14', to: '2026-12-21' }, now)).toMatchObject({ bucket: '6h' })
    expect(rangeFor({ from: '2026-12-01', to: '2026-12-21' }, now)).toMatchObject({ bucket: '1d' })
    expect(rangeFor({ from: '2026-12-01', to: '2026-12-31' }, now)).toMatchObject({
      kind: 'series',
      bucket: '1d',
    })
  })

  it('uses the daily report over 31 days and gives null for a bad range', () => {
    expect(rangeFor({ from: '2026-11-30', to: '2026-12-31' }, now)).toEqual({
      kind: 'report',
      from: '2026-11-30',
      to: '2026-12-31',
    })
    expect(rangeFor({ from: '2026-12-02', to: '2026-12-01' }, now)).toBeNull()
    expect(rangeFor({ from: 'x', to: '2026-12-01' }, now)).toBeNull()
  })
})

describe('byModel', () => {
  it('sorts by share and sums to 100 percent', () => {
    const lines = byModel([
      entry('opus', 100),
      entry('gpt-6.3-astra', 300, { family: 'openai' }),
      entry('opus', 100, { at: Date.parse('2026-12-02T00:00:00Z') }),
    ])
    expect(lines.map((l) => [l.key, l.tokens, l.share, l.family])).toEqual([
      ['gpt-6.3-astra', 300, 60, 'openai'],
      ['opus', 200, 40, 'anthropic'],
    ])
  })

  it('keeps an empty model and a model without a family apart', () => {
    const lines = byModel([entry('', 10, { family: null }), entry('mystery', 30, { family: null })])
    expect(lines.map((l) => [l.key, l.empty, l.family, l.familyUnknown])).toEqual([
      ['mystery', false, 'unknown', true],
      ['', true, 'unknown', true],
    ])
  })

  it('has no share when nothing was used', () => {
    expect(byModel([entry('opus', 0)])[0]?.share).toBe(0)
    expect(byModel([])).toEqual([])
  })
})

describe('lines by project and account', () => {
  it('sums the merged pull requests of a project and leaves them null for an account', () => {
    const projects = byProject([
      entry('p', 10, { merged: 1 }),
      entry('p', 10, { merged: 2, at: Date.parse('2026-12-02T00:00:00Z') }),
    ])
    expect(projects[0]).toMatchObject({ key: 'p', merged: 3, tokens: 20, runs: 2 })
    expect(byAccount([entry('a', 5)])[0]?.merged).toBeNull()
  })
})

describe('numbers of the summary', () => {
  it('adds all four kinds of tokens', () => {
    expect(
      tokensOf({
        ...sums,
        input_tokens: 1,
        output_tokens: 2,
        cache_read_tokens: 3,
        cache_creation_tokens: 4,
      }),
    ).toBe(10)
  })

  it('counts the requests without a price apart', () => {
    expect(uncostedRequests({ requests: 5, costed_requests: 3 })).toBe(2)
    expect(uncostedRequests({ requests: 5, costed_requests: 5 })).toBe(0)
    expect(costIsPartial({ requests: 4, costed_requests: 3 })).toBe(true)
  })

  it('marks sums that hold an estimate of windkraft, also after adding them up', () => {
    const estimated = { ...sums, estimated_requests: 1 }
    expect(costIsEstimated(sums)).toBe(false)
    expect(addSums(sums, estimated).estimated_requests).toBe(1)
    expect(costIsEstimated(addSums(sums, estimated))).toBe(true)
  })

  it('has no yield without a merged pull request', () => {
    expect(yieldPerMerge(1000, 0)).toBeNull()
    expect(yieldPerMerge(1000, 4)).toBe(250)
  })

  it('gives the tokens of one changed line, and no value without a line', () => {
    expect(yieldPerLine(1000, 0)).toBeNull()
    expect(yieldPerLine(1000, 3)).toBe(333)
  })

  it('adds up the changes of a project', () => {
    const changes = (lines: number) => ({ tasks: 1, lines_added: lines, lines_removed: 1, tokens: 100 })
    const [project, none] = byProject([
      entry('p', 10, { changes: changes(4) }),
      entry('p', 10, { changes: changes(9), at: Date.parse('2026-12-02T00:00:00Z') }),
      entry('q', 1),
    ])
    expect(project?.changes).toEqual({ tasks: 2, lines_added: 13, lines_removed: 2, tokens: 200 })
    expect(none?.changes).toBeNull()
  })

  it('colors a family the server does not know as unknown', () => {
    expect(familyKey('openai')).toBe('openai')
    expect(familyKey('other')).toBe('unknown')
    expect(familyKey(null)).toBe('unknown')
  })
})

describe('accountWindows', () => {
  it('maps each limit to a window with its reset and reading time', () => {
    expect(
      accountWindows({
        limits: [
          {
            window: 'five_hour',
            left_percent: 40,
            resets_at: '2026-12-21T12:00:00Z',
            observed_at: '2026-12-21T10:00:00Z',
            unavailable: null,
          },
        ],
      }),
    ).toEqual([
      {
        window: 'five_hour',
        left_percent: 40,
        resets_at: '2026-12-21T12:00:00Z',
        observed_at: '2026-12-21T10:00:00Z',
        unavailable: null,
      },
    ])
  })

  it('keeps the reason of a window that has no value', () => {
    const [window] = accountWindows({
      limits: [
        {
          window: 'week',
          left_percent: null,
          resets_at: null,
          observed_at: '2026-12-21T10:00:00Z',
          unavailable: 'api_key',
        },
      ],
    })
    expect(window).toMatchObject({ window: 'week', left_percent: null, unavailable: 'api_key' })
  })

  it('has no window without limits', () => {
    expect(accountWindows({ limits: [] })).toEqual([])
  })
})

describe('buckets of the chart', () => {
  it('has every bucket of the range, also the empty ones', () => {
    const range = rangeFor({ preset: '24h' }, new Date('2026-12-21T10:30:00Z'))!
    expect(bucketStarts(range)).toHaveLength(24)
    const series = {
      from: range.from,
      to: range.to,
      bucket: '1h' as const,
      group_by: null,
      merged_pull_requests: 0,
      merged_changes: { tasks: 0, lines_added: 0, lines_removed: 0, tokens: 0 },
      totals: sums,
      points: [
        {
          ...sums,
          start: '2026-12-21T09:00:00Z',
          key: null,
          label: null,
          family: null,
          merged_pull_requests: 0,
          merged_changes: null,
        },
        {
          ...sums,
          start: '2026-12-21T09:00:00Z',
          key: null,
          label: null,
          family: null,
          merged_pull_requests: 0,
          merged_changes: null,
        },
      ],
    }
    const buckets = tokenBuckets(range, entriesOfSeries(series))
    expect(buckets).toHaveLength(24)
    const filled = buckets.filter((b) => b.values.input! > 0)
    expect(filled).toHaveLength(1)
    expect(filled[0]).toMatchObject({
      at: Date.parse('2026-12-21T09:00:00Z'),
      values: { input: 20, output: 10 },
    })
  })
})
