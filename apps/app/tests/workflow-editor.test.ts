// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import {
  addOutcome,
  changeHumanKind,
  changeType,
  clientProblems,
  defaultOutcomes,
  describeFlow,
  emptyState,
  fromWorkflow,
  isDirty,
  moveStep,
  newStep,
  outcomeMode,
  outcomeTargets,
  removeOutcome,
  removeStep,
  splitFieldErrors,
  stepTarget,
  toWrite,
  writeOf,
  type EditorState,
} from '../app/utils/workflow-editor'

function workflow(): Schemas['Workflow'] {
  return {
    id: 'w1',
    name: 'Default',
    version: 3,
    created_at: '2026-12-01T10:00:00Z',
    updated_at: '2026-12-01T10:00:00Z',
    steps: [
      {
        key: 'plan',
        name: 'Plan',
        type: 'agent',
        agent: { agent_profile: 'claude-sonnet', prompt: 'Plan it.', timeout_seconds: 3600 },
        outcomes: [{ key: 'done', to: 'next' }],
      },
      {
        key: 'review',
        name: 'Review',
        type: 'human',
        human: { kind: 'approval', skip_without_questions: false },
        outcomes: [
          { key: 'approve', to: 'next' },
          { key: 'reject', to: 'plan' },
        ],
      },
      {
        key: 'build',
        name: 'Build',
        type: 'agent',
        agent: { agent_profile: 'claude-sonnet', prompt: 'Build it.', timeout_seconds: 3600 },
        outcomes: [{ key: 'done', to: 'done' }],
      },
    ],
  } as Schemas['Workflow']
}

const keys = (state: EditorState) => state.steps.map((item) => item.key)
const targetsOf = (state: EditorState, index: number) =>
  toWrite(state).steps[index]?.outcomes.map((o) => o.to)

describe('targets are held by the identity of the step', () => {
  it('writes the keys of the steps into the body', () => {
    const state = fromWorkflow(workflow())
    expect(state.steps[1]?.outcomes[1]?.to).toBe(stepTarget(state.steps[0]!.uid))
    expect(targetsOf(state, 1)).toEqual(['next', 'plan'])
  })

  it('follows a key that is typed letter by letter without touching other steps', () => {
    const state = fromWorkflow(workflow())
    // A new step points at "plan" and the person types the key "plan_b".
    const fresh = newStep('agent', state.steps, 'claude-sonnet')
    state.steps.push(fresh)
    state.steps[2]!.outcomes = [{ key: 'done', to: stepTarget(fresh.uid) }]
    for (const typed of ['p', 'pl', 'pla', 'plan', 'plan_', 'plan_b']) fresh.key = typed
    // The outcome that led to the new step still leads to it, and the old "plan" was not stolen.
    expect(targetsOf(state, 2)).toEqual(['plan_b'])
    expect(targetsOf(state, 1)).toEqual(['next', 'plan'])
  })

  it('does not treat a key that passes through a fixed target as that target', () => {
    const state = fromWorkflow(workflow())
    const fresh = newStep('agent', state.steps, 'claude-sonnet')
    state.steps.push(fresh)
    // Outcomes that go to "next" stay fixed while the new key goes through n, ne, nex, next, next_, next_s.
    for (const typed of ['n', 'ne', 'nex', 'next', 'next_', 'next_s']) fresh.key = typed
    expect(targetsOf(state, 0)).toEqual(['next'])
    expect(targetsOf(state, 1)).toEqual(['next', 'plan'])
    expect(toWrite(state).steps[3]?.key).toBe('next_s')
  })

  it('writes a target that points at a step that is gone as the next step', () => {
    const state = fromWorkflow(workflow())
    state.steps.splice(0, 1)
    expect(targetsOf(state, 0)).toEqual(['next', 'next'])
  })

  it('offers fixed targets and the other steps by identity', () => {
    const state = fromWorkflow(workflow())
    const options = outcomeTargets(state.steps, 1)
    expect(options.map((option) => option.value)).toEqual([
      'next',
      'done',
      'canceled',
      stepTarget(state.steps[0]!.uid),
      stepTarget(state.steps[2]!.uid),
    ])
    expect(options.find((option) => option.value === stepTarget(state.steps[2]!.uid))).toMatchObject({
      label: 'Build',
      special: false,
    })
  })
})

describe('moveStep', () => {
  it('moves a step up and down', () => {
    const state = fromWorkflow(workflow())
    expect(keys({ ...state, steps: moveStep(state.steps, 2, 1) })).toEqual(['plan', 'build', 'review'])
    expect(keys({ ...state, steps: moveStep(state.steps, 0, 1) })).toEqual(['review', 'plan', 'build'])
  })

  it('leaves the list alone at the edges and for a place that does not exist', () => {
    const state = fromWorkflow(workflow())
    expect(keys({ ...state, steps: moveStep(state.steps, 0, -1) })).toEqual(['plan', 'review', 'build'])
    expect(keys({ ...state, steps: moveStep(state.steps, 2, 3) })).toEqual(['plan', 'review', 'build'])
  })

  it('keeps the targets after a move', () => {
    const state = fromWorkflow(workflow())
    state.steps = moveStep(state.steps, 0, 2)
    expect(targetsOf(state, 0)).toEqual(['next', 'plan'])
  })
})

describe('removeStep', () => {
  it('sends the outcomes that led to the removed step to the next step', () => {
    const state = fromWorkflow(workflow())
    state.steps = removeStep(state.steps, 0)
    expect(keys(state)).toEqual(['review', 'build'])
    expect(targetsOf(state, 0)).toEqual(['next', 'next'])
  })

  it('leaves the other outcomes alone', () => {
    const state = fromWorkflow(workflow())
    state.steps = removeStep(state.steps, 1)
    expect(targetsOf(state, 0)).toEqual(['next'])
    expect(targetsOf(state, 1)).toEqual(['done'])
  })
})

describe('outcomes of a type', () => {
  it('fixes the keys by the kind of the step', () => {
    const state = fromWorkflow(workflow())
    expect(outcomeMode(state.steps[0]!)).toEqual({ mode: 'free' })
    expect(outcomeMode(state.steps[1]!)).toEqual({ mode: 'fixed', keys: ['approve', 'reject'] })
    expect(outcomeMode(newStep('check', []))).toEqual({ mode: 'fixed', keys: ['ok', 'failed'] })
    expect(outcomeMode(newStep('queue', []))).toEqual({ mode: 'single' })
  })

  it('starts a new step with outcomes that fit', () => {
    expect(newStep('human', []).outcomes.map((outcome) => outcome.key)).toEqual(['approve', 'reject'])
    expect(newStep('check', []).outcomes.map((outcome) => outcome.key)).toEqual(['ok', 'failed'])
    expect(newStep('queue', []).outcomes).toHaveLength(1)
    expect(newStep('agent', []).outcomes).toEqual([{ key: 'done', to: 'next' }])
  })

  it('gives a new step a key that is not taken', () => {
    const first = newStep('agent', [])
    const second = newStep('agent', [first])
    expect(first.key).toBe('agent_1')
    expect(second.key).toBe('agent_2')
  })

  it('starts the outcomes again when the type changes and sends no object of the old type', () => {
    const state = fromWorkflow(workflow())
    const uid = state.steps[0]!.uid
    const changed = changeType(state.steps[0]!, 'check')
    state.steps[0] = changed
    expect(changed.agent).toBeUndefined()
    expect(changed.outcomes.map((outcome) => outcome.key)).toEqual(['ok', 'failed'])
    expect(changed.key).toBe('plan')
    expect(changed.uid).toBe(uid)
    const body = toWrite(state).steps[0]!
    expect(body.agent).toBeUndefined()
    expect(body.check).toEqual({ action: 'wait_for_ci', timeout_seconds: 7200 })
  })

  it('starts the outcomes again when the kind of a human step changes', () => {
    const state = fromWorkflow(workflow())
    const changed = changeHumanKind(state.steps[1]!, 'answers')
    expect(changed.outcomes.map((outcome) => outcome.key)).toEqual(['answered'])
    expect(changed.human?.skip_without_questions).toBe(false)
  })

  it('adds and removes free outcomes within the limits', () => {
    expect(addOutcome([{ key: 'done', to: 'next' }])).toHaveLength(2)
    const ten = Array.from({ length: 10 }, (_, n) => ({ key: `o${n}`, to: 'next' }))
    expect(addOutcome(ten)).toHaveLength(10)
    expect(removeOutcome([{ key: 'done', to: 'next' }], 0)).toHaveLength(1)
    expect(removeOutcome(ten, 3)).toHaveLength(9)
  })

  it('has defaults per kind', () => {
    expect(defaultOutcomes(newStep('human', []))).toEqual([
      { key: 'approve', to: 'next' },
      { key: 'reject', to: 'canceled' },
    ])
  })
})

describe('reading other repositories', () => {
  it('survives loading and saving', () => {
    const source = workflow()
    source.steps[0]!.agent!.read_other_repositories = true
    const state = fromWorkflow(source)
    expect(state.steps[0]?.agent?.read_other_repositories).toBe(true)
    expect(state.steps[2]?.agent?.read_other_repositories).toBe(false)
    const body = toWrite(state)
    expect(body.steps[0]?.agent?.read_other_repositories).toBe(true)
    expect(body.steps[2]?.agent?.read_other_repositories).toBe(false)
  })

  it('is written only for an agent step and is off in a new one', () => {
    const state = fromWorkflow(workflow())
    expect(toWrite(state).steps[1]?.human).not.toHaveProperty('read_other_repositories')
    expect(newStep('agent', state.steps, 'claude-sonnet').agent?.read_other_repositories).toBe(false)
  })
})

describe('numbers', () => {
  it('leaves an empty timeout out, so that the default applies', () => {
    const state = fromWorkflow(workflow())
    state.steps[0]!.numbers.timeout = ''
    expect(toWrite(state).steps[0]?.agent).toEqual({
      agent_profile: 'claude-sonnet',
      prompt: 'Plan it.',
      read_other_repositories: false,
      writes: false,
    })
  })

  it('sends the timeout and the visits as numbers and no visits as null', () => {
    const state = fromWorkflow(workflow())
    state.steps[0]!.numbers = { timeout: '120', maxVisits: '5' }
    const body = toWrite(state).steps[0]!
    expect(body.agent?.timeout_seconds).toBe(120)
    expect(body.max_visits).toBe(5)
    state.steps[0]!.numbers.maxVisits = ''
    expect(toWrite(state).steps[0]?.max_visits).toBeNull()
  })

  it('refuses a number that is not an integer or out of range', () => {
    const state = fromWorkflow(workflow())
    state.steps[0]!.numbers = { timeout: '1.5', maxVisits: '0.5' }
    let errors = clientProblems(state)
    expect(errors.steps[0]?.['agent.timeout_seconds']).toBe('errors.field.invalid_format')
    expect(errors.steps[0]?.max_visits).toBe('errors.field.invalid_format')
    state.steps[0]!.numbers = { timeout: '10', maxVisits: '51' }
    errors = clientProblems(state)
    expect(errors.steps[0]?.['agent.timeout_seconds']).toBe('errors.field.out_of_range')
    expect(errors.steps[0]?.max_visits).toBe('errors.field.out_of_range')
    state.steps[0]!.numbers = { timeout: '', maxVisits: '' }
    expect(clientProblems(state).steps[0]).toBeUndefined()
  })
})

describe('dirty flag', () => {
  it('is clean right after reading a workflow', () => {
    const w = workflow()
    expect(isDirty(writeOf(w), fromWorkflow(w))).toBe(false)
  })

  it('is dirty after a change and clean again after the change is undone', () => {
    const w = workflow()
    const state = fromWorkflow(w)
    state.steps[0]!.name = 'Think'
    expect(isDirty(writeOf(w), state)).toBe(true)
    state.steps[0]!.name = 'Plan'
    expect(isDirty(writeOf(w), state)).toBe(false)
  })

  it('is dirty after a reorder', () => {
    const w = workflow()
    const state = fromWorkflow(w)
    state.steps = moveStep(state.steps, 0, 1)
    expect(isDirty(writeOf(w), state)).toBe(true)
  })

  it('is clean for a new workflow that nobody touched', () => {
    expect(isDirty(toWrite(emptyState()), emptyState())).toBe(false)
  })

  it('keeps the flag that a step writes to the repository', () => {
    const source = workflow()
    source.steps[2]!.agent!.writes = true
    const state = fromWorkflow(source)
    expect(state.steps[0]?.agent?.writes).toBe(false)
    expect(state.steps[2]?.agent?.writes).toBe(true)
    const body = toWrite(state)
    expect(body.steps[0]?.agent?.writes).toBe(false)
    expect(body.steps[2]?.agent?.writes).toBe(true)
    expect(newStep('agent', state.steps, 'claude-sonnet').agent?.writes).toBe(false)
  })

  it('sends only the object of the type of a step', () => {
    const state = fromWorkflow(workflow())
    state.steps[1]!.agent = { agent_profile: 'x', prompt: '', read_other_repositories: false, writes: false }
    expect(toWrite(state).steps[1]?.agent).toBeUndefined()
  })
})

describe('field errors', () => {
  it('splits the paths of the server by step', () => {
    const errors = splitFieldErrors({
      name: 'errors.field.required',
      'steps[2].outcomes[0].to': 'errors.field.unknown_step',
      'steps[2].key': 'errors.field.not_unique',
      'steps[0].agent.agent_profile': 'errors.field.unknown_agent_profile',
      steps: 'errors.field.required',
    })
    expect(errors.name).toBe('errors.field.required')
    expect(errors.steps[2]).toEqual({
      'outcomes[0].to': 'errors.field.unknown_step',
      key: 'errors.field.not_unique',
    })
    expect(errors.steps[0]).toEqual({ 'agent.agent_profile': 'errors.field.unknown_agent_profile' })
    expect(errors.other).toEqual({ steps: 'errors.field.required' })
  })

  it('finds the problems a person can see before the request', () => {
    const state = fromWorkflow(workflow())
    state.name = ' '
    state.steps[1]!.key = 'plan'
    state.steps[2]!.key = 'next'
    state.steps[0]!.name = ''
    const errors = clientProblems(state)
    expect(errors.name).toBe('errors.field.required')
    expect(errors.steps[0]?.name).toBe('errors.field.required')
    expect(errors.steps[1]?.key).toBe('errors.field.not_unique')
    expect(errors.steps[2]?.key).toBe('errors.field.reserved_key')
  })

  it('asks for a step, a profile and a prompt', () => {
    expect(clientProblems({ name: 'x', steps: [] }).other.steps).toBe('workflow.error.noSteps')
    const state: EditorState = { name: 'x', steps: [newStep('agent', [], '')] }
    state.steps[0]!.name = 'A'
    const errors = clientProblems(state)
    expect(errors.steps[0]?.['agent.agent_profile']).toBe('errors.field.required')
    expect(errors.steps[0]?.['agent.prompt']).toBe('errors.field.required')
  })

  it('checks the keys of free outcomes: pattern, duplicates and blocked', () => {
    const state = fromWorkflow(workflow())
    state.steps[0]!.outcomes = [
      { key: 'Bad Key', to: 'next' },
      { key: 'ok', to: 'next' },
      { key: 'ok', to: 'done' },
      { key: 'blocked', to: 'next' },
    ]
    const errors = clientProblems(state).steps[0]!
    expect(errors['outcomes[0].key']).toBe('errors.field.invalid_format')
    expect(errors['outcomes[1].key']).toBeUndefined()
    expect(errors['outcomes[2].key']).toBe('errors.field.not_unique')
    expect(errors['outcomes[3].key']).toBe('errors.field.reserved_key')
  })

  it('does not check the fixed keys of a human step against the pattern for free keys', () => {
    expect(clientProblems(fromWorkflow(workflow())).steps[1]).toBeUndefined()
  })
})

describe('describeFlow', () => {
  it('marks the jumps back', () => {
    const rows = describeFlow(fromWorkflow(workflow()).steps)
    const reject = rows[1]?.outcomes.find((outcome) => outcome.key === 'reject')
    expect(reject).toMatchObject({ label: 'Plan', special: false, back: true })
    expect(rows[1]?.outcomes.find((outcome) => outcome.key === 'approve')).toMatchObject({
      special: true,
      back: false,
    })
  })

  it('treats a jump to the same step as a jump back', () => {
    const state = fromWorkflow(workflow())
    state.steps[0]!.outcomes = [{ key: 'again', to: stepTarget(state.steps[0]!.uid) }]
    expect(describeFlow(state.steps)[0]?.outcomes[0]?.back).toBe(true)
  })

  it('names the specials by their key', () => {
    const rows = describeFlow(fromWorkflow(workflow()).steps)
    expect(rows[2]?.outcomes[0]).toMatchObject({ label: 'done', special: true })
  })
})
