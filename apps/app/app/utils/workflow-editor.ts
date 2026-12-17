import type { Schemas } from '@windkraft/api-client'

// The state logic of the workflow editor. Components show it. Nothing here touches the page.

export type Step = Schemas['Step']
export type StepType = Schemas['StepType']
export type Outcome = Schemas['Outcome']

/** A step in the editor. `saved` steps keep their key: tasks may stand on it. */
export interface EditorStep {
  /** A number that never changes, so that a step keeps its place in the list while it is edited. */
  uid: number
  saved: boolean
  step: Step
}

export interface EditorState {
  name: string
  steps: EditorStep[]
}

export const reservedKeys: readonly string[] = ['next', 'done', 'canceled', 'backlog']
export const keyPattern = /^[a-z][a-z0-9_]{0,39}$/

let nextUid = 1

export function fromWorkflow(workflow: Schemas['Workflow']): EditorState {
  return {
    name: workflow.name,
    steps: workflow.steps.map((step) => ({ uid: nextUid++, saved: true, step: structuredClone(step) })),
  }
}

export function emptyState(): EditorState {
  return { name: '', steps: [] }
}

/** How the outcomes of a step are edited. */
export type OutcomeMode =
  /** The keys are fixed by the kind of the step. Only the targets change. */
  | { mode: 'fixed'; keys: string[] }
  /** One outcome. Its key is fixed, its target changes. */
  | { mode: 'single' }
  /** The agent names the outcome, so the keys are free. */
  | { mode: 'free' }

export function outcomeMode(step: Step): OutcomeMode {
  if (step.type === 'check') return { mode: 'fixed', keys: ['ok', 'failed'] }
  if (step.type === 'queue') return { mode: 'single' }
  if (step.type === 'human') {
    const kind = step.human?.kind
    if (kind === 'approval') return { mode: 'fixed', keys: ['approve', 'reject'] }
    if (kind === 'answers') return { mode: 'fixed', keys: ['answered'] }
    return { mode: 'fixed', keys: ['done'] }
  }
  return { mode: 'free' }
}

/** The outcomes a new step or a step of a new type starts with. */
export function defaultOutcomes(step: Step): Outcome[] {
  const mode = outcomeMode(step)
  if (mode.mode === 'fixed') {
    return mode.keys.map((key) => ({
      key,
      to: key === 'failed' ? 'canceled' : key === 'reject' ? 'canceled' : 'next',
    }))
  }
  if (mode.mode === 'single') return [{ key: 'released', to: 'next' }]
  return [{ key: 'done', to: 'next' }]
}

/** A new step of a type with the defaults of the contract. */
export function newStep(type: StepType, steps: readonly EditorStep[], profile = ''): EditorStep {
  const taken = new Set(steps.map((item) => item.step.key))
  let n = 1
  while (taken.has(`${type}_${n}`)) n += 1
  const step: Step = {
    key: `${type}_${n}`,
    name: '',
    type,
    outcomes: [],
    skip_for_user_tasks: false,
    max_visits: null,
  }
  if (type === 'agent') step.agent = { agent_profile: profile, prompt: '', timeout_seconds: 3600 }
  if (type === 'human') step.human = { kind: 'approval', instruction: '', skip_without_questions: false }
  if (type === 'check') step.check = { action: 'wait_for_ci', timeout_seconds: 7200 }
  step.outcomes = defaultOutcomes(step)
  return { uid: nextUid++, saved: false, step }
}

/** The object of the new type replaces the object of the old one, and the outcomes start again. */
export function changeType(item: EditorStep, type: StepType, profile = ''): EditorStep {
  const fresh = newStep(type, [], profile)
  const step: Step = { ...item.step, type, outcomes: fresh.step.outcomes }
  delete step.agent
  delete step.human
  delete step.check
  if (fresh.step.agent) step.agent = fresh.step.agent
  if (fresh.step.human) step.human = fresh.step.human
  if (fresh.step.check) step.check = fresh.step.check
  return { ...item, step }
}

/** A change of the kind of a human step resets the outcomes, which the kind fixes. */
export function changeHumanKind(item: EditorStep, kind: Schemas['HumanKind']): EditorStep {
  const step: Step = {
    ...item.step,
    human: {
      kind,
      instruction: item.step.human?.instruction ?? '',
      skip_without_questions: kind === 'answers' ? (item.step.human?.skip_without_questions ?? false) : false,
    },
  }
  step.outcomes = defaultOutcomes(step)
  return { ...item, step }
}

/** A free outcome of an agent step, with a key that is not taken. At most ten outcomes. */
export function addOutcome(outcomes: readonly Outcome[]): Outcome[] {
  if (outcomes.length >= 10) return [...outcomes]
  const taken = new Set(outcomes.map((outcome) => outcome.key))
  let n = outcomes.length + 1
  while (taken.has(`outcome_${n}`)) n += 1
  return [...outcomes, { key: `outcome_${n}`, to: 'next' }]
}

/** The last outcome cannot go: a step needs one. */
export function removeOutcome(outcomes: readonly Outcome[], index: number): Outcome[] {
  return outcomes.length <= 1 ? [...outcomes] : outcomes.filter((_, position) => position !== index)
}

export function moveStep(steps: readonly EditorStep[], from: number, to: number): EditorStep[] {
  if (from === to || from < 0 || to < 0 || from >= steps.length || to >= steps.length) return [...steps]
  const result = [...steps]
  const [item] = result.splice(from, 1)
  if (item) result.splice(to, 0, item)
  return result
}

/** An outcome that led to the step that goes away leads to `next` now. */
export function removeStep(steps: readonly EditorStep[], index: number): EditorStep[] {
  const gone = steps[index]?.step.key
  return steps
    .filter((_, position) => position !== index)
    .map((item) => ({
      ...item,
      step: {
        ...item.step,
        outcomes: item.step.outcomes.map((outcome) =>
          outcome.to === gone ? { ...outcome, to: 'next' } : outcome,
        ),
      },
    }))
}

/** A new step can change its key. Outcomes that led to the old key follow it. */
export function renameKey(steps: readonly EditorStep[], uid: number, key: string): EditorStep[] {
  const target = steps.find((item) => item.uid === uid)
  if (!target || target.saved) return [...steps]
  const old = target.step.key
  return steps.map((item) => ({
    ...item,
    step: {
      ...item.step,
      key: item.uid === uid ? key : item.step.key,
      outcomes: item.step.outcomes.map((outcome) => (outcome.to === old ? { ...outcome, to: key } : outcome)),
    },
  }))
}

export interface TargetOption {
  value: string
  /** `special` targets have a text of their own. A step is named by its name or its key. */
  special: boolean
  label: string
}

/** The targets of an outcome: `next`, `done`, `canceled` and every other step. */
export function outcomeTargets(steps: readonly EditorStep[], index: number): TargetOption[] {
  const special = ['next', 'done', 'canceled'].map((value) => ({ value, special: true, label: value }))
  const others = steps
    .filter((_, position) => position !== index)
    .map((item) => ({ value: item.step.key, special: false, label: item.step.name || item.step.key }))
  return [...special, ...others]
}

/** The write body of the contract. Only the object of the type of a step goes along. */
export function toWrite(state: EditorState): Schemas['WorkflowWrite'] {
  return {
    name: state.name.trim(),
    steps: state.steps.map(({ step }) => {
      const result: Step = {
        key: step.key,
        name: step.name.trim(),
        type: step.type,
        outcomes: step.outcomes.map((outcome) => ({ key: outcome.key, to: outcome.to })),
        max_visits: step.max_visits ?? null,
        skip_for_user_tasks: step.skip_for_user_tasks ?? false,
      }
      if (step.type === 'agent' && step.agent) result.agent = { ...step.agent }
      if (step.type === 'human' && step.human) {
        result.human = { ...step.human }
        if (step.human.kind !== 'answers') result.human.skip_without_questions = false
      }
      if (step.type === 'check' && step.check) result.check = { ...step.check }
      return result
    }),
  }
}

/** True when the editor differs from what was saved. */
export function isDirty(saved: Schemas['WorkflowWrite'], state: EditorState): boolean {
  return JSON.stringify(saved) !== JSON.stringify(toWrite(state))
}

/** The write body of a workflow as the server stored it. */
export function writeOf(workflow: Schemas['Workflow']): Schemas['WorkflowWrite'] {
  return toWrite(fromWorkflow(workflow))
}

export interface FieldErrors {
  name?: string
  /** Per step index: the message key per field path inside the step, for example `outcomes[0].to`. */
  steps: Record<number, Record<string, string>>
  /** Errors that name no step and not the name, for example `steps`. */
  other: Record<string, string>
}

/** Splits the field paths of the server, such as `steps[2].outcomes[0].to`, by step. */
export function splitFieldErrors(fields: Record<string, string>): FieldErrors {
  const result: FieldErrors = { steps: {}, other: {} }
  for (const [path, key] of Object.entries(fields)) {
    const match = /^steps\[(\d+)\](?:\.(.+))?$/.exec(path)
    if (path === 'name') result.name = key
    else if (match) {
      const index = Number(match[1])
      const bucket = (result.steps[index] ??= {})
      bucket[match[2] ?? ''] = key
    } else result.other[path] = key
  }
  return result
}

/** Problems a person can see before the request. The server stays the judge. */
export function clientProblems(state: EditorState): FieldErrors {
  const fields: Record<string, string> = {}
  if (state.name.trim() === '') fields.name = 'errors.field.required'
  if (state.steps.length === 0) fields.steps = 'workflow.error.noSteps'
  const seen = new Set<string>()
  state.steps.forEach(({ step }, index) => {
    if (step.name.trim() === '') fields[`steps[${index}].name`] = 'errors.field.required'
    if (reservedKeys.includes(step.key)) fields[`steps[${index}].key`] = 'errors.field.reserved_key'
    else if (!keyPattern.test(step.key)) fields[`steps[${index}].key`] = 'errors.field.invalid_format'
    else if (seen.has(step.key)) fields[`steps[${index}].key`] = 'errors.field.not_unique'
    seen.add(step.key)
    if (step.type === 'agent' && !step.agent?.agent_profile)
      fields[`steps[${index}].agent.agent_profile`] = 'errors.field.required'
  })
  return splitFieldErrors(fields)
}

export function hasErrors(errors: FieldErrors): boolean {
  return (
    errors.name !== undefined || Object.keys(errors.steps).length > 0 || Object.keys(errors.other).length > 0
  )
}

export interface FlowRow {
  key: string
  name: string
  type: StepType
  outcomes: { key: string; to: string; label: string; special: boolean; back: boolean }[]
}

/** The workflow as rows for the read-only flow list. `back` marks a jump to this step or an earlier one. */
export function describeFlow(steps: readonly EditorStep[]): FlowRow[] {
  const position = new Map(steps.map((item, index) => [item.step.key, index]))
  return steps.map((item, index) => ({
    key: item.step.key,
    name: item.step.name || item.step.key,
    type: item.step.type,
    outcomes: item.step.outcomes.map((outcome) => {
      const target = position.get(outcome.to)
      const special = target === undefined
      const label = special ? outcome.to : steps[target]?.step.name || outcome.to
      return {
        key: outcome.key,
        to: outcome.to,
        label,
        special,
        back: target !== undefined && target <= index,
      }
    }),
  }))
}
