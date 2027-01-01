// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { describe, expect, it } from 'vitest'
import { requestAction, runsOfTasks, secondsSince, stepPlace, waitGroups } from '../app/utils/overview-tasks'

type Task = Pick<Schemas['TaskSummary'], 'id' | 'current_run_id' | 'step_status'>
const task = (id: string, run: string | null, status: Task['step_status'] = 'running'): Task => ({
  id,
  current_run_id: run,
  step_status: status,
})
const session = (runs: [id: string, startedAt: string | null][], runner = 'linux-server') =>
  ({
    agent_type: 'codex',
    runner_name: runner,
    runs: runs.map(([id, started_at]) => ({ id, started_at })),
  }) as Schemas['Session']

describe('runsOfTasks', () => {
  it('finds the run by the ID the task names, also when its session had earlier runs', () => {
    const found = runsOfTasks(
      [task('a', 'r2')],
      [
        session([['r9', null]], 'mini-pc'),
        session([
          ['r1', '2027-01-01T08:00:00Z'],
          ['r2', '2027-01-01T09:00:00Z'],
        ]),
      ],
    )
    expect(found.get('a')).toEqual({
      agentType: 'codex',
      runnerName: 'linux-server',
      startedAt: '2027-01-01T09:00:00Z',
    })
  })

  it('leaves out a run that no session holds yet', () => {
    expect(runsOfTasks([task('a', 'r1')], []).size).toBe(0)
  })

  it('gives a check no agent, also when the task still names its last run', () => {
    const sessions = [session([['r1', '2027-01-01T08:00:00Z']])]
    expect(runsOfTasks([task('a', 'r1', 'checking'), task('b', null, 'checking')], sessions).size).toBe(0)
  })

  it('keeps a run that has not started, without a time', () => {
    expect(runsOfTasks([task('a', 'r1')], [session([['r1', null]])]).get('a')?.startedAt).toBeNull()
  })
})

describe('waitGroups', () => {
  const counts = { total: 9, runner: 4, dependency: 2, limit: 0, person: 2, orchestrator: 0, other: 1 }

  it('leaves out the person and every reason without a task', () => {
    expect(waitGroups(counts)).toEqual([
      { reason: 'runner', count: 4 },
      { reason: 'dependency', count: 2 },
      { reason: 'other', count: 1 },
    ])
  })

  it('is empty while nothing is known', () => {
    expect(waitGroups(undefined)).toEqual([])
  })
})

describe('secondsSince', () => {
  const now = Date.parse('2027-01-01T12:00:00Z')

  it('counts whole seconds and never below zero', () => {
    expect(secondsSince('2027-01-01T11:59:58.500Z', now)).toBe(1)
    expect(secondsSince('2027-01-01T12:00:05Z', now)).toBe(0)
  })

  it('does not guess a time it does not know', () => {
    expect(secondsSince(null, now)).toBeNull()
    expect(secondsSince('soon', now)).toBeNull()
  })
})

describe('stepPlace', () => {
  const steps = [
    { key: 'plan', name: 'Plan' },
    { key: 'implement', name: 'Implement' },
  ]

  it('finds the step in the revision of the task', () => {
    expect(stepPlace(steps, 'implement')).toEqual({ index: 1, total: 2, name: 'Implement' })
  })

  it('has no place for a step the revision does not have, and without a revision', () => {
    expect(stepPlace(steps, 'gone')).toBeNull()
    expect(stepPlace(undefined, 'plan')).toBeNull()
  })
})

describe('requestAction', () => {
  it('names the known approvals and every other one as an approval', () => {
    expect(requestAction('plan_approval', 'approval').key).toBe('request.plan_approval')
    expect(requestAction('my_gate', 'approval').key).toBe('request.approval')
  })

  it('counts the questions only once they are known', () => {
    expect(requestAction('answers', 'answers', 3)).toEqual({ key: 'request.questions', count: 3 })
    expect(requestAction('answers', 'answers')).toEqual({ key: 'request.answers', count: null })
  })
})
