// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { describe, expect, it } from 'vitest'
import de from '../i18n/locales/de-DE.json'
import en from '../i18n/locales/en-US.json'
import { changeRows, endingOperations, operationKeys } from '../app/utils/orchestrator'

function entry(
  operation: string,
  request: Record<string, unknown>,
  before: Record<string, unknown> | null = null,
  names: Record<string, string> = {},
  workflow_id: string | null = null,
): Schemas['OrchestratorLogEntry'] {
  return { operation, request, before, names, workflow_id } as Schemas['OrchestratorLogEntry']
}

const limits = (runs: number | null) => ({ runs, cost_usd: null, run_seconds: null })

describe('changeRows', () => {
  it('shows each model of a round of opinions and the most runs', () => {
    const models = [
      { provider: 'claude', account: 'a', model: 'opus', thinking: 'high' },
      { provider: 'codex', model: null },
    ]
    expect(changeRows(entry('requestTaskOpinions', { models }))).toEqual([
      {
        field: 'model',
        subject: '1',
        from: null,
        to: 'provider: claude, account: a, model: opus, thinking: high',
      },
      { field: 'model', subject: '2', from: null, to: 'provider: codex' },
      { field: 'max_runs', subject: null, from: null, to: '6' },
    ])
  })

  it('shows the text of a rule that a proposal changes, also when the text stays', () => {
    const before = { text: 'Never file a task on a Friday.', project_id: null, enabled: false }
    expect(changeRows(entry('updateOrchestratorRule', { enabled: true }, before))).toEqual([
      { field: 'other', subject: 'text', from: null, to: before.text },
      { field: 'other', subject: 'enabled', from: 'false', to: 'true' },
    ])
    expect(changeRows(entry('updateOrchestratorRule', { text: 'New.' }, before))).toEqual([
      { field: 'other', subject: 'text', from: before.text, to: 'New.' },
    ])
  })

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

  it('names every task whose target release changes', () => {
    const names = { a: '#1 First', b: '#2 Second' }
    const before = {
      tasks: [
        { id: 'a', target_release: '1.0.0' },
        { id: 'b', target_release: null },
      ],
    }
    expect(
      changeRows(entry('setTargetRelease', { task_ids: ['a', 'b'], target_release: '2.0.0' }, before, names)),
    ).toEqual([
      { field: 'target_release', subject: '#1 First', from: '1.0.0', to: '2.0.0' },
      { field: 'target_release', subject: '#2 Second', from: '–', to: '2.0.0' },
    ])
  })

  it('names the workflow of a step', () => {
    expect(
      changeRows(
        entry(
          'replaceWorkflow',
          { steps: [{ key: 'build', agent: { timeout_seconds: 120 } }] },
          { steps: [{ key: 'build', timeout_seconds: 60, account: null }] },
          { w: 'Releases' },
          'w',
        ),
      )[0]?.subject,
    ).toBe('Releases · build')
  })

  it('names the workflows of a switch and the steps of a person that go away', () => {
    const names = { a: 'Default', b: 'Short' }
    const before = {
      workflow_id: 'a',
      removed_person_steps: ['Approve plan', 'Answers'],
      added_merge_steps: ['Merge'],
    }
    expect(changeRows(entry('updateProject', { workflow_id: 'b' }, before, names))).toEqual([
      { field: 'workflow_id', subject: null, from: 'Default', to: 'Short' },
      { field: 'removed_person_steps', subject: null, from: null, to: 'Approve plan, Answers' },
      { field: 'added_merge_steps', subject: null, from: null, to: 'Merge' },
    ])
    expect(
      changeRows(
        entry('updateProject', { workflow_id: 'b' }, { workflow_id: 'a', removed_person_steps: [] }, names),
      ),
    ).toHaveLength(1)
  })

  it('shows both priority groups, also when one is none', () => {
    expect(
      changeRows(
        entry(
          'setProjectPriorityGroup',
          { priority_group_id: null },
          { priority_group_id: 'g' },
          { g: 'First' },
        ),
      ),
    ).toEqual([{ field: 'priority_group_id', subject: null, from: 'First', to: null }])
  })

  it('shows whether a runner takes work and each changed slot', () => {
    const slots = (n: number, m: number) => [
      { agent_type: 'claude', account: 'a', slots: n },
      { agent_type: 'codex', account: null, slots: m },
    ]
    expect(
      changeRows(
        entry(
          'replaceRunner',
          { enabled: false, capacity: slots(0, 3) },
          { enabled: true, capacity: slots(2, 1) },
        ),
      ),
    ).toEqual([
      { field: 'enabled', subject: null, from: 'true', to: 'false' },
      { field: 'slots', subject: 'claude · a', from: '2', to: '0' },
      { field: 'slots', subject: 'codex', from: '1', to: '3' },
    ])
  })

  it('names the project, the runner and what a task waits for', () => {
    const names = { p: 'Shop', r: 'Runner 1', a: '#1 First' }
    expect(changeRows(entry('createTask', { project_id: 'p' }, null, names))[0]?.to).toBe('Shop')
    expect(changeRows(entry('rebindTask', { runner_id: 'r' }, null, names))[0]?.to).toBe('Runner 1')
    expect(
      changeRows(entry('updateTask', { blocked_by: ['a', 'gone'] }, { blocked_by: [] }, names))[0]?.to,
    ).toBe('#1 First, gone')
  })
})

describe('operationKeys', () => {
  it('names the steering operations in both languages, and none ends work', () => {
    for (const operation of ['updateProject', 'setProjectPriorityGroup', 'replaceRunner'] as const) {
      expect(operationKeys[operation]).toBe(`orchestrator.operation.${operation}`)
      expect(en.orchestrator.operation[operation]).toBeTruthy()
      expect(de.orchestrator.operation[operation]).toBeTruthy()
      expect(endingOperations).not.toContain(operation)
    }
  })

  it('names a park and a start in both languages, and neither ends work', () => {
    for (const operation of ['deferTask', 'activateTask'] as const) {
      expect(operationKeys[operation]).toBe(`orchestrator.operation.${operation}`)
      expect(en.orchestrator.operation[operation]).toBeTruthy()
      expect(de.orchestrator.operation[operation]).toBeTruthy()
      expect(endingOperations).not.toContain(operation)
    }
  })
})
