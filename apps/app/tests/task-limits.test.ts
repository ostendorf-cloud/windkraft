// SPDX-License-Identifier: Elastic-2.0

import { inheritedTokenFields } from '../app/utils/token-fields'
import { describe, expect, it } from 'vitest'
import { emptyLimitDrafts, limitDrafts, limitReached, limitsBody } from '../app/utils/task-limits'

describe('limits of the form', () => {
  it('shows the values as text and a missing one as empty', () => {
    expect(limitDrafts({ cost_usd: 5.5, runs: 12, run_seconds: 5400 })).toEqual({
      cost: '5.5',
      runs: '12',
      minutes: '90',
    })
    expect(limitDrafts({ cost_usd: null, runs: null, run_seconds: 90 })).toEqual({
      cost: '',
      runs: '',
      minutes: '1.5',
    })
    expect(limitDrafts(undefined)).toEqual(emptyLimitDrafts())
  })

  it('builds the body: empty is null, minutes become seconds, a comma is a decimal sign', () => {
    expect(limitsBody({ cost: '', runs: '', minutes: '' })).toEqual({
      body: { cost_usd: null, runs: null, run_seconds: null },
      errors: {},
    })
    expect(limitsBody({ cost: ' 5,50 ', runs: '12', minutes: '1.5' })).toEqual({
      body: { cost_usd: 5.5, runs: 12, run_seconds: 90 },
      errors: {},
    })
  })

  it('names the field that is not valid', () => {
    const result = limitsBody({ cost: '0', runs: '1.5', minutes: '-3' })
    expect(Object.keys(result.errors).sort()).toEqual(['cost', 'minutes', 'runs'])
    expect(limitsBody({ cost: 'abc', runs: '0', minutes: '0' }).errors).toEqual({
      cost: 'limits.problem.cost',
      runs: 'limits.problem.runs',
      minutes: 'limits.problem.minutes',
    })
    expect(limitsBody({ cost: '', runs: '100001', minutes: '' }).errors.runs).toBe('limits.problem.runs')
  })

  it('distinguishes inherited, disabled and reached token limits', () => {
    const form = limitDrafts({ runs: null, cost_usd: null, run_seconds: null, tokens: 0 })
    expect(limitsBody(form).body.tokens).toBe(0)
    expect(limitsBody({ ...form, tokens: '' }).body.tokens).toBeNull()
    expect(limitsBody({ ...form, tokens: '-1' }).errors.tokens).toBeTruthy()
  })
  it('says when a limit is reached', () => {
    const base = {
      cost_usd: null,
      runs: null,
      run_seconds: null,
      used_cost_usd: 5,
      used_runs: 3,
      used_run_seconds: 100,
    }
    expect(limitReached({ ...base, tokens: 7, used_tokens: 7 })).toBe(true)
    expect(limitReached({ ...base, tokens: 0, used_tokens: 7 })).toBe(false)
    expect(limitReached(base)).toBe(false)
    expect(limitReached({ ...base, runs: 3 })).toBe(true)
    expect(limitReached({ ...base, runs: 4 })).toBe(false)
    expect(limitReached({ ...base, cost_usd: 5 })).toBe(true)
    expect(limitReached({ ...base, run_seconds: 101 })).toBe(false)
    expect(limitReached({ ...base, run_seconds: 100 })).toBe(true)
  })
})

describe('inherited step limits', () => {
  it('keeps zero and fills missing values from the step', () => {
    expect(inheritedTokenFields('review', { run_warning_tokens: 0, task_limits: { tokens: 0 } })).toEqual({
      command_output_chars: 30000,
      run_warning_tokens: 0,
      run_stop_tokens: 1000000,
      task_limit_tokens: 0,
    })
    expect(inheritedTokenFields('custom').run_stop_tokens).toBe(2900000)
  })
})
