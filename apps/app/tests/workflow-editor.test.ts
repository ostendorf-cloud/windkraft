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
  renameKey,
  splitFieldErrors,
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

const keys = (state: EditorState) => state.steps.map((item) => item.step.key)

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

  it('keeps the identity of the steps', () => {
    const state = fromWorkflow(workflow())
    const moved = moveStep(state.steps, 0, 2)
    expect(moved.map((item) => item.uid).sort()).toEqual(state.steps.map((item) => item.uid).sort())
  })
})

describe('removeStep', () => {
  it('sends the outcomes that led to the removed step to the next step', () => {
    const state = fromWorkflow(workflow())
    const steps = removeStep(state.steps, 0)
    expect(keys({ ...state, steps })).toEqual(['review', 'build'])
    expect(steps[0]?.step.outcomes.find((outcome) => outcome.key === 'reject')?.to).toBe('next')
  })

  it('leaves the other outcomes alone', () => {
    const state = fromWorkflow(workflow())
    const steps = removeStep(state.steps, 1)
    expect(steps[0]?.step.outcomes).toEqual([{ key: 'done', to: 'next' }])
    expect(steps[1]?.step.outcomes).toEqual([{ key: 'done', to: 'done' }])
  })
})

describe('renameKey', () => {
  it('renames a new step and follows it with the outcomes that lead to it', () => {
    const state = fromWorkflow(workflow())
    const fresh = newStep('agent', state.steps, 'claude-sonnet')
    fresh.step.outcomes = [{ key: 'done', to: 'next' }]
    const steps = [...state.steps, fresh]
    steps[2] = { ...steps[2]!, step: { ...steps[2]!.step, outcomes: [{ key: 'done', to: fresh.step.key }] } }
    const renamed = renameKey(steps, fresh.uid, 'deploy')
    expect(renamed[3]?.step.key).toBe('deploy')
    expect(renamed[2]?.step.outcomes[0]?.to).toBe('deploy')
  })

  it('does not rename a saved step: tasks may stand on it', () => {
    const state = fromWorkflow(workflow())
    const renamed = renameKey(state.steps, state.steps[0]!.uid, 'other')
    expect(keys({ ...state, steps: renamed })).toEqual(['plan', 'review', 'build'])
  })
})

describe('outcomeTargets', () => {
  it('lists next, done, canceled and every other step', () => {
    const state = fromWorkflow(workflow())
    expect(outcomeTargets(state.steps, 1).map((target) => target.value)).toEqual([
      'next',
      'done',
      'canceled',
      'plan',
      'build',
    ])
  })

  it('names a step by its name and the specials as specials', () => {
    const state = fromWorkflow(workflow())
    const targets = outcomeTargets(state.steps, 0)
    expect(targets.find((target) => target.value === 'review')).toMatchObject({
      label: 'Review',
      special: false,
    })
    expect(targets.find((target) => target.value === 'next')?.special).toBe(true)
  })
})

describe('outcomes of a type', () => {
  it('fixes the keys by the kind of the step', () => {
    const state = fromWorkflow(workflow())
    expect(outcomeMode(state.steps[0]!.step)).toEqual({ mode: 'free' })
    expect(outcomeMode(state.steps[1]!.step)).toEqual({ mode: 'fixed', keys: ['approve', 'reject'] })
    expect(outcomeMode(newStep('check', []).step)).toEqual({ mode: 'fixed', keys: ['ok', 'failed'] })
    expect(outcomeMode(newStep('queue', []).step)).toEqual({ mode: 'single' })
  })

  it('starts a new step with outcomes that fit', () => {
    expect(newStep('human', []).step.outcomes.map((outcome) => outcome.key)).toEqual(['approve', 'reject'])
    expect(newStep('check', []).step.outcomes.map((outcome) => outcome.key)).toEqual(['ok', 'failed'])
    expect(newStep('queue', []).step.outcomes).toHaveLength(1)
    expect(newStep('agent', []).step.outcomes).toEqual([{ key: 'done', to: 'next' }])
  })

  it('gives a new step a key that is not taken', () => {
    const first = newStep('agent', [])
    const second = newStep('agent', [first])
    expect(first.step.key).toBe('agent_1')
    expect(second.step.key).toBe('agent_2')
  })

  it('starts the outcomes again when the type changes', () => {
    const state = fromWorkflow(workflow())
    const changed = changeType(state.steps[0]!, 'check')
    expect(changed.step.type).toBe('check')
    expect(changed.step.agent).toBeUndefined()
    expect(changed.step.check?.action).toBe('wait_for_ci')
    expect(changed.step.outcomes.map((outcome) => outcome.key)).toEqual(['ok', 'failed'])
    expect(changed.step.key).toBe('plan')
    expect(changed.uid).toBe(state.steps[0]!.uid)
  })

  it('starts the outcomes again when the kind of a human step changes', () => {
    const state = fromWorkflow(workflow())
    const changed = changeHumanKind(state.steps[1]!, 'answers')
    expect(changed.step.outcomes.map((outcome) => outcome.key)).toEqual(['answered'])
    expect(changed.step.human?.skip_without_questions).toBe(false)
  })

  it('adds and removes free outcomes within the limits', () => {
    expect(addOutcome([{ key: 'done', to: 'next' }])).toHaveLength(2)
    const ten = Array.from({ length: 10 }, (_, n) => ({ key: `o${n}`, to: 'next' }))
    expect(addOutcome(ten)).toHaveLength(10)
    expect(removeOutcome([{ key: 'done', to: 'next' }], 0)).toHaveLength(1)
    expect(removeOutcome(ten, 3)).toHaveLength(9)
  })

  it('has defaults per kind', () => {
    expect(defaultOutcomes(newStep('human', []).step)).toEqual([
      { key: 'approve', to: 'next' },
      { key: 'reject', to: 'canceled' },
    ])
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
    state.steps[0]!.step.name = 'Think'
    expect(isDirty(writeOf(w), state)).toBe(true)
    state.steps[0]!.step.name = 'Plan'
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

  it('sends only the object of the type of a step', () => {
    const state = fromWorkflow(workflow())
    state.steps[1]!.step.agent = { agent_profile: 'x', prompt: '', timeout_seconds: 60 }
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
    state.steps[1]!.step.key = 'plan'
    state.steps[2]!.step.key = 'next'
    state.steps[0]!.step.name = ''
    const errors = clientProblems(state)
    expect(errors.name).toBe('errors.field.required')
    expect(errors.steps[0]?.name).toBe('errors.field.required')
    expect(errors.steps[1]?.key).toBe('errors.field.not_unique')
    expect(errors.steps[2]?.key).toBe('errors.field.reserved_key')
  })

  it('asks for a step and a profile', () => {
    expect(clientProblems({ name: 'x', steps: [] }).other.steps).toBe('workflow.error.noSteps')
    const state: EditorState = { name: 'x', steps: [newStep('agent', [], '')] }
    state.steps[0]!.step.name = 'A'
    expect(clientProblems(state).steps[0]?.['agent.agent_profile']).toBe('errors.field.required')
  })
})

describe('describeFlow', () => {
  it('marks the jumps back', () => {
    const rows = describeFlow(fromWorkflow(workflow()).steps)
    const reject = rows[1]?.outcomes.find((outcome) => outcome.key === 'reject')
    expect(reject).toMatchObject({ to: 'plan', label: 'Plan', special: false, back: true })
    expect(rows[1]?.outcomes.find((outcome) => outcome.key === 'approve')).toMatchObject({
      special: true,
      back: false,
    })
  })

  it('treats a jump to the same step as a jump back', () => {
    const state = fromWorkflow(workflow())
    state.steps[0]!.step.outcomes = [{ key: 'again', to: 'plan' }]
    expect(describeFlow(state.steps)[0]?.outcomes[0]?.back).toBe(true)
  })

  it('names the specials by their key', () => {
    const rows = describeFlow(fromWorkflow(workflow()).steps)
    expect(rows[2]?.outcomes[0]).toMatchObject({ to: 'done', label: 'done', special: true })
  })
})
