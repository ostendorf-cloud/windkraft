// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import {
  budgetBody,
  budgetDrafts,
  costIsPartial,
  isoDay,
  lastDays,
  rangeDays,
  rangeIsValid,
  usageGroups,
  usageLines,
} from '../app/utils/usage-report'

const sums = {
  runs: 1,
  requests: 4,
  costed_requests: 4,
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

describe('usageLines', () => {
  it('sizes the bars against the highest cost', () => {
    const report = {
      from: '2026-12-01',
      to: '2026-12-02',
      approximate: true,
      group_by: 'project' as const,
      totals: sums,
      rows: [
        { ...sums, day: '2026-12-01', key: 'p1', label: 'alpha', cost_usd: 4 },
        { ...sums, day: '2026-12-01', key: 'p2', label: 'beta', cost_usd: 1 },
        { ...sums, day: '2026-12-02', key: 'p1', label: 'alpha', cost_usd: 0, costed_requests: 3 },
      ],
    }
    const lines = usageLines(report)
    expect(lines.map((line) => line.share)).toEqual([100, 25, 0])
    expect(lines.map((line) => line.label)).toEqual(['alpha', 'beta', 'alpha'])
    expect(new Set(lines.map((line) => line.id)).size).toBe(3)
    expect(lines.map((line) => line.partial)).toEqual([false, false, true])
  })

  it('gives a day without a group an empty label and no bar for zero cost', () => {
    const report = {
      from: '2026-12-01',
      to: '2026-12-01',
      approximate: true,
      group_by: null,
      totals: sums,
      rows: [{ ...sums, day: '2026-12-01', key: null, label: null, cost_usd: 0 }],
    }
    expect(usageLines(report)).toMatchObject([{ id: '2026-12-01:', label: '', share: 0 }])
    expect(usageLines({ ...report, rows: [] })).toEqual([])
  })

  it('marks a cost as partial when a request carries none', () => {
    expect(costIsPartial({ requests: 4, costed_requests: 3 })).toBe(true)
    expect(costIsPartial({ requests: 4, costed_requests: 4 })).toBe(false)
    expect(costIsPartial({ requests: 0, costed_requests: 0 })).toBe(false)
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

describe('usage groups', () => {
  it('has the groups of the server', () => {
    expect(usageGroups).toEqual(['', 'project', 'account', 'model', 'task', 'step', 'provider'])
  })

  it('carries the run time of a row into its line', () => {
    const sums = {
      runs: 1,
      requests: 1,
      costed_requests: 1,
      input_tokens: 1,
      output_tokens: 1,
      cache_read_tokens: 0,
      cache_creation_tokens: 0,
      cost_usd: 1,
      run_seconds: 90,
    }
    const lines = usageLines({
      from: '2026-12-01',
      to: '2026-12-01',
      group_by: 'provider',
      approximate: true,
      rows: [{ ...sums, day: '2026-12-01', key: 'a/claude', label: 'a/claude' }],
      totals: sums,
    })
    expect(lines[0]?.sums.run_seconds).toBe(90)
    expect(lines[0]?.label).toBe('a/claude')
  })
})
