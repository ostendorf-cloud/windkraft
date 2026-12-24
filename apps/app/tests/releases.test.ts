// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { queryKeysForEvent } from '../app/utils/live-events'
import {
  parseRelease,
  parseVersion,
  progressSegments,
  releaseProgress,
  tagCheckView,
  tagDifference,
  taskRelease,
  versionsOf,
} from '../app/utils/releases'
import { buildTaskCreate, validateTaskForm, type TaskFormValues } from '../app/utils/task-forms'

describe('versions', () => {
  it('drops a leading v', () => {
    expect(parseVersion(' v0.9.0 ')).toBe('0.9.0')
    expect(parseRelease('next')).toBe('next')
  })
  it('refuses what is no version', () => {
    for (const bad of ['', '0.9', '00.9.0', '0.9.0-rc.1', '1234567890.0.0', 'Next']) {
      expect(parseRelease(bad), bad).toBeNull()
    }
    expect(parseVersion('next')).toBeNull()
  })
})

describe('progress', () => {
  const counts = { done: 1, late: 0, running: 1, waiting: 1, not_started: 0 }
  it('counts every group and rounds down', () => {
    expect(releaseProgress(counts)).toEqual({ done: 1, total: 3, percent: 33 })
    expect(releaseProgress({ ...counts, done: 0, running: 0, waiting: 0 }).percent).toBe(0)
  })
  it('splits the bar into the groups that have tasks', () => {
    const segments = progressSegments(counts)
    expect(segments.map((s) => s.group)).toEqual(['done', 'running', 'waiting'])
    expect(segments.at(-1)!.start + segments.at(-1)!.width).toBeCloseTo(100)
  })
})

describe('the release of a task', () => {
  it('shows the version that contains it before the planned one', () => {
    expect(taskRelease({ target_release: '0.10.0', released_in: '0.9.0' })).toBe('0.9.0')
    expect(taskRelease({ target_release: 'next', released_in: null })).toBe('next')
    expect(taskRelease({ target_release: null, released_in: null })).toBeNull()
  })
  it('lists the versions without next', () => {
    const release = (name: string) => ({ release: name, published_at: null, counts: {} as never })
    expect(versionsOf([release('next'), release('1.0.0')])).toEqual(['1.0.0'])
  })
})

describe('the events of the server', () => {
  it('read the releases again', () => {
    for (const name of ['task', 'run', 'project']) expect(queryKeysForEvent(name)).toContain('releases')
    expect(queryKeysForEvent('project')).toEqual(expect.arrayContaining(['tasks', 'task', 'inbox']))
  })
})

describe('the comparison with the tags', () => {
  it('shows one view for every state, and none of them without the GitHub App', () => {
    for (const state of ['none', 'pending', 'done', 'failed'] as const) {
      expect(tagCheckView({ available: true, state })).toBe(state === 'none' ? 'open' : state)
      expect(tagCheckView({ available: false, state })).toBe('noApp')
    }
  })
  it('says how a task differs', () => {
    expect(tagDifference({ released_in: '0.9.0', tag_version: '0.9.1' })).toBe('otherTag')
    expect(tagDifference({ released_in: '0.9.0', tag_version: null })).toBe('noTag')
    expect(tagDifference({ released_in: null, tag_version: '0.9.0' })).toBe('notContained')
  })
})

describe('the task form', () => {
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
  it('sends a release only when one is planned', () => {
    expect(buildTaskCreate(values)).not.toHaveProperty('target_release')
    expect(buildTaskCreate({ ...values, target_release: 'v1.2.3' }).target_release).toBe('1.2.3')
    expect(validateTaskForm({ ...values, target_release: '1.2' }, true)).toEqual({
      target_release: 'errors.field.invalid_format',
    })
  })
})
