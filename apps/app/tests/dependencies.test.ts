// SPDX-License-Identifier: Elastic-2.0

import { ApiError, type Schemas } from '@windkraft/api-client'
import { describe, expect, it } from 'vitest'
import { dependencyChange, dependencyDetail, taskPicks, waitingFor } from '../app/utils/dependencies'
import { buildTaskCreate, type TaskFormValues } from '../app/utils/task-forms'

const link = (number: number, extra: Partial<Schemas['TaskDependency']> = {}): Schemas['TaskDependency'] => ({
  id: `t${number}`,
  number,
  project_id: 'p',
  title: `Task ${number}`,
  state: 'active',
  pull_request_url: null,
  created_by: 'user',
  waived: false,
  ...extra,
})

describe('waitingFor', () => {
  it('names at most three open tasks and counts the others', () => {
    const blocked_by = [1, 2, 3, 4, 5].map((n) => link(n))
    expect(waitingFor({ state: 'active', blocked_by })).toEqual({ numbers: '#1, #2, #3', more: 2 })
    expect(waitingFor({ state: 'backlog', blocked_by: [link(758)] })).toEqual({ numbers: '#758', more: 0 })
  })

  it('keeps a canceled task open and leaves out done and waived links', () => {
    const blocked_by = [link(1, { state: 'done' }), link(2, { waived: true }), link(3, { state: 'canceled' })]
    expect(waitingFor({ state: 'needs_attention', blocked_by })).toEqual({ numbers: '#3', more: 0 })
    expect(waitingFor({ state: 'active', blocked_by: blocked_by.slice(0, 2) })).toBeNull()
  })

  it('says nothing for a finished task', () => {
    expect(waitingFor({ state: 'done', blocked_by: [link(1)] })).toBeNull()
    expect(waitingFor({ state: 'canceled', blocked_by: [link(1)] })).toBeNull()
  })
})

describe('the dependencies of the task form', () => {
  const values: TaskFormValues = {
    project_id: 'p',
    workflow_id: '',
    title: 't',
    description: '',
    priority: 'normal',
    ask_level: 'everything',
    branch: '',
    backlog: false,
    target_release: '',
    blocked_by: [],
  }

  it('sends them with a new task only when some are chosen', () => {
    expect(buildTaskCreate(values)).not.toHaveProperty('blocked_by')
    expect(buildTaskCreate({ ...values, blocked_by: taskPicks([link(1), link(2)]) }).blocked_by).toEqual([
      't1',
      't2',
    ])
  })

  it('sends the list of an edited task only when it changed', () => {
    const task = { blocked_by: [link(1), link(2)] }
    expect(dependencyChange(task, taskPicks([link(2), link(1)]))).toBeUndefined()
    expect(dependencyChange(task, taskPicks([link(1)]))).toEqual(['t1'])
    expect(dependencyChange(task, taskPicks([link(1), link(3)]))).toEqual(['t1', 't3'])
    expect(dependencyChange(task, [])).toEqual([])
  })

  it('shows the path of a cycle and not the ID of an unknown task', () => {
    const refused = (code: Schemas['FieldErrorCode'], detail: string) =>
      new ApiError('validation_failed', 400, 'no', {
        type: 'about:blank',
        title: 'no',
        status: 400,
        code: 'validation_failed',
        errors: [{ field: 'blocked_by', code, detail }],
      })
    expect(dependencyDetail(refused('dependency_cycle', '#1 → #2 → #1'))).toBe('#1 → #2 → #1')
    expect(dependencyDetail(refused('unknown_task', 'an-id'))).toBeUndefined()
    expect(dependencyDetail(new Error('offline'))).toBeUndefined()
  })
})
