// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import {
  isOpenReview,
  isReviewRange,
  reviewRequest,
  reviewTokens,
  rowNumbers,
  rowSubject,
  waitMinutes,
} from '../app/utils/usage-review'

describe('usage review', () => {
  it('asks for a range that ends now', () => {
    const now = new Date('2026-03-10T12:00:00Z')
    expect(reviewRequest('24h', now)).toEqual({ from: '2026-03-09T12:00:00.000Z', to: now.toISOString() })
    expect(reviewRequest('30d', now).from).toBe('2026-02-08T12:00:00.000Z')
    expect(isReviewRange('7d')).toBe(true)
    expect(isReviewRange('1y')).toBe(false)
  })

  it('shows a wait in whole minutes and never as none when there is one', () => {
    expect([0, 0.2, 59, 60, 89, 90, 3600].map(waitMinutes)).toEqual([0, 1, 1, 1, 1, 2, 60])
  })

  it('knows the open states', () => {
    expect(isOpenReview({ state: 'waiting' })).toBe(true)
    expect(isOpenReview({ state: 'running' })).toBe(true)
    expect(isOpenReview({ state: 'done' })).toBe(false)
    expect(isOpenReview({ state: 'failed' })).toBe(false)
  })

  it('names what a row is about', () => {
    expect(rowSubject({ id: 'step:build', name: 'Build' })).toEqual({ kind: 'step', name: 'Build' })
    expect(rowSubject({ id: 'failed:timeout' })).toEqual({
      kind: 'failed',
      name: 'timeout',
      family: 'activity.results.failureReason',
    })
    expect(rowSubject({ id: 'returns:red_check' }).family).toBe('activity.results.returnReason')
    expect(rowSubject({ id: 'canceled:not_wanted' }).family).toBe('task.cancelReason')
    expect(rowSubject({ id: 'canceled:not_recorded' }).family).toBe('activity.results.returnReason')
    expect(rowSubject({ id: 'visit_limit' })).toEqual({ kind: 'visit_limit', name: '' })
    expect(rowSubject({ id: 'task:7', name: 'Fix it', task_number: 7 })).toEqual({
      kind: 'task',
      name: '#7 Fix it',
    })
    expect(rowSubject({ id: 'new_kind:x' })).toEqual({ kind: 'other', name: 'new_kind:x' })
  })

  it('lists only the numbers a row has', () => {
    expect(rowNumbers({ id: 'failed:timeout', runs: 3, total_tokens: 900, share: 0.25 })).toEqual([
      { key: 'tokens', value: 900, kind: 'number' },
      { key: 'share', value: 25, kind: 'share' },
      { key: 'runs', value: 3, kind: 'number' },
    ])
    expect(
      rowNumbers({
        id: 'filed_by_agents',
        count: 4,
        rejected: { duplicate: 1, not_wanted: 0, not_recorded: 0 },
      }).map((n) => n.key),
    ).toEqual(['count', 'duplicate', 'notWanted', 'notRecorded'])
  })

  it('adds the four kinds of tokens', () => {
    expect(
      reviewTokens({
        runs: 1,
        runs_without_usage: 0,
        requests: 1,
        costed_requests: 1,
        input_tokens: 1,
        output_tokens: 2,
        cache_read_tokens: 3,
        cache_creation_tokens: 4,
        cost_usd: 0,
      }),
    ).toBe(10)
  })

  it('shows the yield per changed line, and no value for a review stored without it', () => {
    const row = { id: 'totals', merged_tasks_with_lines: 2, tokens_per_changed_line: 40 }
    expect(rowNumbers(row).map((n) => n.key)).toEqual(['mergedWithLines', 'tokensPerLine'])
    expect(rowNumbers({ id: 'totals', merged_pull_requests: 2 }).map((n) => n.key)).toEqual(['merged'])
  })
})
