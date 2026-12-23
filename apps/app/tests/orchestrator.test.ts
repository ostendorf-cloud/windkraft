// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { describe, expect, it } from 'vitest'
import { changeRows } from '../app/utils/orchestrator'

function entry(
  operation: string,
  request: Record<string, unknown>,
  before: Record<string, unknown> | null = null,
): Schemas['OrchestratorLogEntry'] {
  return { operation, request, before } as Schemas['OrchestratorLogEntry']
}

const limits = (runs: number | null) => ({ runs, cost_usd: null, run_seconds: null })

describe('changeRows', () => {
  it('shows each field of an update with the value before', () => {
    expect(
      changeRows(
        entry('updateTask', { title: 'New', limits: limits(20) }, { title: 'Old', limits: limits(10) }),
      ),
    ).toEqual([
      { field: 'title', subject: null, from: 'Old', to: 'New' },
      { field: 'limits', subject: null, from: 'runs: 10', to: 'runs: 20' },
    ])
  })

  it('names the accounts whose budgets change, and a removed one', () => {
    const budgets = (list: object[]) => ({ budgets: list })
    expect(
      changeRows(
        entry(
          'replaceBudgets',
          budgets([{ account: 'a', monthly_usd: 9 }]),
          budgets([
            { account: 'a', monthly_usd: 5, daily_usd: null },
            { account: 'b', monthly_usd: 3, daily_usd: null },
          ]),
        ),
      ),
    ).toEqual([
      { field: 'monthly_usd', subject: 'a', from: '5', to: '9' },
      { field: 'monthly_usd', subject: 'b', from: '3', to: null },
    ])
  })

  it('takes of a workflow only the changed time limit and account', () => {
    expect(
      changeRows(
        entry(
          'replaceWorkflow',
          { steps: [{ key: 'build', agent: { timeout_seconds: 120, instruction: 'Do it.' } }] },
          { steps: [{ key: 'build', timeout_seconds: 60, account: null }] },
        ),
      ),
    ).toEqual([{ field: 'timeout_seconds', subject: 'build', from: '60', to: '120' }])
  })

  it('shows the step and each answer of a response', () => {
    expect(
      changeRows(
        entry(
          'respondToTask',
          { request_id: 'r', outcome: 'answered', answers: [{ question_id: 'q1', answer: 'cursor' }] },
          { step_name: 'Answers' },
        ),
      ),
    ).toEqual([
      { field: 'step', subject: null, from: null, to: 'Answers' },
      { field: 'outcome', subject: null, from: null, to: 'answered' },
      { field: 'answer', subject: 'q1', from: null, to: 'cursor' },
    ])
  })
})
