// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { describe, expect, it } from 'vitest'
import { taskHistory } from '../app/utils/task-history'

const now = Date.parse('2027-01-01T12:00:00Z')
const steps = [
  { key: 'plan', name: 'Plan', type: 'agent' as const },
  { key: 'plan_approval', name: 'Plan approval', type: 'human' as const },
  { key: 'implement', name: 'Implement', type: 'agent' as const },
]
const at = (time: string) => `2027-01-01T${time}:00Z`
const session = (
  step_key: string,
  agent_type: string,
  runs: { started_at: string | null; ended_at?: string | null; state: string }[],
  rest: object = {},
) =>
  ({
    step_key,
    agent_type,
    runs,
    created_at: runs[0]?.started_at ?? at('08:00'),
    ...rest,
  }) as Schemas['Session']
const standing = (step_key: string, step_status: Schemas['StepStatus'], state = 'active') =>
  ({ step_key, step_status, state }) as Schemas['TaskSummary']
const states = (rows: { state: string }[]) => rows.map((row) => row.state)

describe('taskHistory', () => {
  it('shows what is done, what waits for the person and what comes', () => {
    const rows = taskHistory(
      steps,
      standing('plan_approval', 'waiting_for_person'),
      [session('plan', 'codex', [{ started_at: at('10:00'), ended_at: at('10:09'), state: 'succeeded' }])],
      at('11:48'),
      now,
    )
    expect(states(rows)).toEqual(['done', 'waiting', 'next'])
    expect(rows[0]).toMatchObject({ agents: ['codex'], seconds: 9 * 60 })
    expect(rows[1]!.seconds).toBe(12 * 60)
    expect(rows[2]!.seconds).toBeNull()
  })

  it('adds the runs of a step up, each agent once, and lets a live run go on', () => {
    const [, , last] = taskHistory(
      steps,
      standing('implement', 'running'),
      [
        session('implement', 'claude', [{ started_at: at('11:55'), state: 'running' }]),
        session('implement', 'codex', [
          { started_at: at('10:00'), ended_at: at('10:10'), state: 'failed' },
          { started_at: at('10:20'), ended_at: at('10:25'), state: 'succeeded' },
        ]),
      ],
      null,
      now,
    )
    expect(last).toMatchObject({ state: 'current', agents: ['codex', 'claude'], seconds: 20 * 60 })
  })

  it('leaves the runs of an opinion round out', () => {
    const [plan] = taskHistory(
      steps,
      standing('plan', 'running'),
      [session('plan', 'claude', [{ started_at: at('11:00'), state: 'running' }], { opinion_round_id: 'o' })],
      null,
      now,
    )
    expect(plan).toMatchObject({ agents: [], seconds: null })
  })

  it('calls an agent step without a run skipped, but only once the sessions are known', () => {
    const task = standing('implement', 'waiting')
    expect(states(taskHistory(steps, task, [], null, now))).toEqual(['skipped', 'done', 'current'])
    expect(states(taskHistory(steps, task, null, null, now))).toEqual(['done', 'done', 'current'])
  })

  it('does not guess the time of a run that ended without one, and of a wait without a start', () => {
    const rows = taskHistory(
      steps,
      standing('plan_approval', 'waiting_for_person'),
      [session('plan', 'codex', [{ started_at: at('10:00'), ended_at: null, state: 'lost' }])],
      null,
      now,
    )
    expect(rows[0]!.seconds).toBe(0)
    expect(rows[1]!.seconds).toBeNull()
  })

  it('has every step of a finished task behind it', () => {
    const rows = taskHistory(steps, standing('implement', null as never, 'done'), null, null, now)
    expect(states(rows)).toEqual(['done', 'done', 'done'])
  })
})
