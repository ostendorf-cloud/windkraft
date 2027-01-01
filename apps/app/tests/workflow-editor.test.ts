// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import { applyTimeLimit } from '../app/utils/run-choice'
import { lineBlocks } from '../app/utils/workflow-compare'
import {
  addOutcome,
  changeHumanKind,
  changeType,
  clientProblems,
  fromWorkflow,
  hasErrors,
  isDirty,
  moveStep,
  newStep,
  outcomeTargets,
  publicationProblem,
  removeStep,
  splitFieldErrors,
  toWrite,
  writeOf,
} from '../app/utils/workflow-editor'

const agent = (key: string, extra: Partial<Schemas['AgentStep']> = {}): Schemas['Step'] => ({
  key,
  name: key,
  type: 'agent',
  skip_for_user_tasks: false,
  agent: {
    instruction: `Do ${key}.`,
    result_schema: 'work',
    timeout_seconds: 3600,
    read_other_repositories: false,
    push: true,
    ...extra,
  },
  outcomes: [{ key: 'done', to: 'next' }],
})

/** A copy of `Default` in short: two agent steps, a person and a check. */
const workflow = {
  id: 'w',
  name: 'Default (own)',
  version: 1,
  revision: 1,
  origin: null,
  rules: 'Keep main green.',
  built_in: false,
  release: null,
  steps: [
    agent('plan', { run: { provider: 'claude', model: 'opus' }, independent: true }),
    {
      key: 'approval',
      name: 'Approval',
      type: 'human',
      skip_for_user_tasks: false,
      human: { kind: 'approval', skip_without_questions: false, person_only: false },
      outcomes: [
        { key: 'approve', to: 'next' },
        { key: 'reject', to: 'plan' },
      ],
    },
    agent('implement', { fallbacks: [{ provider: 'codex' }] }),
    {
      key: 'ci',
      name: 'CI',
      type: 'check',
      skip_for_user_tasks: false,
      check: { action: 'wait_for_ci', timeout_seconds: 7200 },
      outcomes: [
        { key: 'ok', to: 'done' },
        { key: 'failed', to: 'implement' },
      ],
    },
  ],
  created_at: '2026-12-01T10:00:00Z',
  updated_at: '2026-12-01T10:00:00Z',
} satisfies Schemas['Workflow']

describe('a step only a person approves', () => {
  const approval = () => fromWorkflow(workflow).steps[1]!
  const locked = () => ({ ...approval(), human: { ...approval().human!, person_only: true } })

  it('is written for the kind approval', () => {
    const state = fromWorkflow(workflow)
    state.steps[1] = locked()
    expect(toWrite(state).steps[1]?.human?.person_only).toBe(true)
  })

  it('loses the setting when the kind changes', () => {
    const changed = changeHumanKind(locked(), 'action')
    expect(changed.human?.person_only).toBe(false)
    expect(changeHumanKind(changed, 'approval').human?.person_only).toBe(false)
  })
})

describe('the state of the editor', () => {
  it('writes back what it read, with the run settings it did not touch', () => {
    const body = writeOf(workflow)
    expect(body.rules).toBe('Keep main green.')
    expect(body.steps[0]?.agent).toEqual(workflow.steps[0]?.agent)
    // Fallbacks without a run stay, although the form shows them only with a run.
    expect(body.steps[2]?.agent?.fallbacks).toEqual([{ provider: 'codex' }])
    expect(body.steps[1]?.outcomes[1]).toEqual({ key: 'reject', to: 'plan' })
    expect(isDirty(body, fromWorkflow(workflow))).toBe(false)
  })

  it('sends a run that was changed', () => {
    const state = fromWorkflow(workflow)
    const plan = state.steps[0]!
    plan.agent!.run = { run: { provider: 'codex', account: '', model: '', thinking: '' }, fallbacks: [] }
    expect(toWrite(state).steps[0]?.agent?.run).toEqual({ provider: 'codex' })
    expect(isDirty(writeOf(workflow), state)).toBe(true)
  })

  it('builds a workflow with one agent step from a copy of Default', () => {
    const state = fromWorkflow(workflow)
    let steps = state.steps
    for (const key of ['ci', 'approval', 'plan']) {
      steps = removeStep(
        steps,
        steps.findIndex((item) => item.key === key),
      )
    }
    state.steps = steps
    state.steps[0]!.outcomes = [{ key: 'done', to: 'done' }]
    expect(hasErrors(clientProblems(state))).toBe(false)
    const body = toWrite(state)
    expect(body.steps.map((step) => step.key)).toEqual(['implement'])
    expect(body.steps[0]?.outcomes).toEqual([{ key: 'done', to: 'done' }])
  })

  it('leads an outcome to the next step when its target goes away', () => {
    const state = fromWorkflow(workflow)
    state.steps = removeStep(state.steps, 0)
    expect(toWrite(state).steps[0]?.outcomes[1]).toEqual({ key: 'reject', to: 'next' })
  })

  it('keeps a target on its step when the steps move and a new key is typed', () => {
    const state = fromWorkflow(workflow)
    state.steps = moveStep(state.steps, 0, 2)
    const added = newStep('agent', state.steps)
    state.steps = [...state.steps, { ...added, key: 'review', name: 'Review' }]
    state.steps[0]!.outcomes = state.steps[0]!.outcomes.map((outcome) => ({
      ...outcome,
      to: `step:${added.uid}`,
    }))
    expect(toWrite(state).steps[0]?.outcomes[0]?.to).toBe('review')
  })

  it('gives a step of a new type or kind the outcomes it needs', () => {
    const step = fromWorkflow(workflow).steps[0]!
    expect(changeType(step, 'check').outcomes.map((outcome) => outcome.key)).toEqual(['ok', 'failed'])
    const human = changeHumanKind(changeType(step, 'human'), 'answers')
    expect(human.outcomes.map((outcome) => outcome.key)).toEqual(['answered'])
    expect(addOutcome(step.outcomes)).toHaveLength(2)
  })

  it('names the fields that are wrong before the request', () => {
    const state = fromWorkflow(workflow)
    state.name = ' '
    state.steps[0]!.agent!.instruction = ''
    state.steps[0]!.numbers.timeout = '5'
    state.steps[0]!.agent!.run = {
      run: { provider: 'claude', account: 'gone', model: '', thinking: '' },
      fallbacks: [],
    }
    const errors = clientProblems(state, [{ name: 'personal', provider: 'claude' }])
    expect(errors.name).toBe('errors.field.required')
    expect(errors.steps[0]).toEqual({
      'agent.instruction': 'errors.field.required',
      'agent.run.account': 'errors.field.unknown_provider_account',
      'agent.timeout_seconds': 'errors.field.out_of_range',
    })
  })

  it('sorts the field paths of the server by step', () => {
    expect(splitFieldErrors({ name: 'a', rules: 'b', 'steps[2].outcomes[0].to': 'c', steps: 'd' })).toEqual({
      name: 'a',
      rules: 'b',
      steps: { 2: { 'outcomes[0].to': 'c' } },
      other: { steps: 'd' },
    })
  })
})

describe('lineBlocks', () => {
  it('closes equal lines away from a change and keeps the lines around it', () => {
    const same = (n: number) => ({ kind: 'same' as const, text: String(n) })
    const lines = [...Array.from({ length: 10 }, (_, n) => same(n)), { kind: 'added' as const, text: '+' }]
    expect(lineBlocks(lines).map((block) => [block.closed, block.lines.length])).toEqual([
      [true, 7],
      [false, 4],
    ])
  })
})

describe('the time limit of the run dialog', () => {
  const stored = agent('implement').agent!

  it('takes the number of the field', () => {
    expect(applyTimeLimit(stored, ' 5400 ').timeout_seconds).toBe(5400)
  })

  it('leaves the stored limit out when the field is empty', () => {
    expect(applyTimeLimit(stored, '')).not.toHaveProperty('timeout_seconds')
  })
})

describe('outcomeTargets', () => {
  it('offers the step itself, which an outcome may lead back to', () => {
    const state = fromWorkflow(workflow)
    const values = outcomeTargets(state.steps).map((target) => target.value)
    expect(values).toContain(`step:${state.steps[0]!.uid}`)
  })
})

describe('the push of a step', () => {
  it('is on unless the workflow turns it off, and is written as it was edited', () => {
    const read = fromWorkflow({
      name: 'Own',
      rules: '',
      steps: [agent('review', { push: false }), agent('implement', { push: undefined })],
    } as unknown as Schemas['Workflow'])
    expect(read.steps.map((step) => step.agent?.push)).toEqual([false, true])
    expect(newStep('agent', read.steps).agent?.push).toBe(true)
    expect(toWrite(read).steps.map((step) => step.agent?.push)).toEqual([false, true])
  })
})

it('preserves explicit publication choices and absence', () => {
  for (const value of [true, false, undefined]) {
    const state = fromWorkflow({ ...workflow, steps: [agent('open_pr', { runner_publication: value })] })
    expect(toWrite(state).steps[0]?.agent?.runner_publication).toBe(value)
  }
})

it('keeps publication requirements in the localized field message', () => {
  const format = (key: string, values: Record<string, string>) => [key, ...Object.values(values)].join(' ')
  expect(publicationProblem('Add the opened outcome to open_pr.', format)).toBe(
    'workflow.agent.publicationOutcome opened open_pr',
  )
  expect(publicationProblem('Add the security agent step.', format)).toBe(
    'workflow.agent.publicationStep security',
  )
  expect(publicationProblem('Route review.approved to security.', format)).toBe(
    'workflow.agent.publicationRoute review.approved security',
  )
})
