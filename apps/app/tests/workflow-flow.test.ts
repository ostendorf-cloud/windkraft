// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import { describeFlow, runLines } from '../app/utils/workflow-flow'

const agent = (key: string, name: string, to: string, extra: Partial<Schemas['AgentStep']> = {}) =>
  ({
    key,
    name,
    type: 'agent',
    skip_for_user_tasks: false,
    agent: {
      instruction: 'Do it.',
      result_schema: 'work',
      timeout_seconds: 60,
      read_other_repositories: false,
      ...extra,
    },
    outcomes: [{ key: 'done', to }],
  }) as Schemas['Step']

describe('describeFlow', () => {
  it('marks a jump to this step or an earlier one as back', () => {
    const rows = describeFlow([agent('a', 'Write', 'b'), agent('b', 'Review', 'a')])
    expect(rows[0]?.outcomes[0]).toMatchObject({ label: 'Review', special: false, back: false })
    expect(rows[1]?.outcomes[0]).toMatchObject({ label: 'Write', special: false, back: true })
  })

  it('keeps next, done and canceled as special targets', () => {
    expect(describeFlow([agent('a', 'Write', 'done')])[0]?.outcomes[0]).toMatchObject({
      label: 'done',
      special: true,
      back: false,
    })
  })

  it('shows the result schema and the instruction of an agent step', () => {
    const rows = describeFlow([
      agent('a', 'Triage', 'next', { result_schema: 'judgment', instruction: 'Be brief.' }),
    ])
    expect(rows[0]?.instruction).toBe('Be brief.')
    expect(rows[0]?.agent).toEqual({
      resultSchema: 'judgment',
      run: null,
      fallbacks: [],
    })
  })

  it('carries the run and the fallbacks of an agent step, in order', () => {
    const run = { provider: 'claude', model: 'opus' } as const
    const fallbacks = [{ provider: 'codex' }, { provider: 'claude', account: 'work' }] as const
    const rows = describeFlow([agent('a', 'Review', 'next', { run, fallbacks: [...fallbacks] })])
    expect(rows[0]?.agent?.run).toEqual(run)
    expect(rows[0]?.agent?.fallbacks).toEqual(fallbacks)
  })

  it('shows the instruction of a human step', () => {
    const approval = {
      key: 'ok',
      name: 'Approval',
      type: 'human',
      human: { kind: 'approval', instruction: 'Read the plan.' },
      outcomes: [{ key: 'approve', to: 'next' }],
    }
    expect(describeFlow([approval as Schemas['Step']])[0]?.instruction).toBe('Read the plan.')
  })

  it('has no agent part for another step type', () => {
    const queue = {
      key: 'q',
      name: 'Wait',
      type: 'queue',
      skip_for_user_tasks: false,
      outcomes: [{ key: 'next', to: 'next' }],
    }
    expect(describeFlow([queue as Schemas['Step']])[0]?.agent).toBeUndefined()
  })
})

describe('runLines', () => {
  const codex = { provider: 'codex', model: 'gpt-5.5' } as const
  const claude = { provider: 'claude' } as const

  it('shows the run of the step, then its fallbacks', () => {
    expect(runLines({ run: claude, fallbacks: [codex] }, codex)).toEqual([
      { via: 'own', choice: claude },
      { via: 'own', choice: codex },
    ])
  })

  it('shows the default of the installation for a step without a run', () => {
    expect(runLines({ run: null, fallbacks: [] }, codex)).toEqual([{ via: 'default', choice: codex }])
  })

  it('says any provider when there is neither a run nor a default, and keeps the fallbacks', () => {
    expect(runLines({ run: null, fallbacks: [claude] }, null)).toEqual([
      { via: 'any', choice: null },
      { via: 'own', choice: claude },
    ])
  })
})

describe('a step only a person approves', () => {
  const step = (person_only: boolean): Schemas['Step'] => ({
    key: 'approval',
    name: 'Approval',
    type: 'human',
    skip_for_user_tasks: false,
    human: { kind: 'approval', skip_without_questions: false, person_only },
    outcomes: [{ key: 'approve', to: 'done' }],
  })

  it('is marked in the flow', () => {
    expect(describeFlow([step(true)])[0]?.personOnly).toBe(true)
    expect(describeFlow([step(false)])[0]?.personOnly).toBe(false)
  })
})
