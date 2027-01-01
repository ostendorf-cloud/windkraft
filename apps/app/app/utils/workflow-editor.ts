// SPDX-License-Identifier: Elastic-2.0

import { tokenFields, type TokenFields } from './token-fields'
import type { Schemas } from '@windkraft/api-client'
import { applyStepRun, stepRunValues, validateStepRun, type StepRunValues } from './run-choice'
import { specialTargets } from './workflow-flow'

// The state logic of the workflow editor. Components show it. Nothing here touches the page.
//
// An outcome points at a step by the identity of the step (`step:<uid>`), never by its key. The key of a
// new step can change while a person types it, and a target must not follow every letter. The keys are
// written into the body of the request only when the body is built.

export type StepType = Schemas['StepType']
export type HumanKind = Schemas['HumanKind']
export type CheckAction = Schemas['CheckAction']
export type ResultSchema = Schemas['ResultSchema']

/** `next`, `done` and `canceled` are fixed targets. A step is `step:<uid>`. Anything else is kept as it came. */
export type Target = string

export const stepTarget = (uid: number): Target => `step:${uid}`
const stepUid = (target: Target): number | null => {
  const match = /^step:(\d+)$/.exec(target)
  return match ? Number(match[1]) : null
}
export const isSpecial = (target: Target): boolean => (specialTargets as readonly string[]).includes(target)

export interface EditorOutcome {
  key: string
  to: Target
}

/** The numbers of a step as typed. Empty means that the default of the server applies. */
export interface StepNumbers {
  /** The timeout of an agent step or a check step. */
  timeout: string
  maxVisits: string
}

export interface EditorAgent {
  invalidTokens?: boolean
  controls?: TokenFields
  instruction: string
  resultSchema: ResultSchema
  runnerPublication?: boolean
  independent: boolean
  readOtherRepositories: boolean
  /** The runner pushes the branch after the step. */
  push: boolean
  run: StepRunValues
  /** The agent step as it was read. It keeps a run choice the person did not touch as it is stored. */
  stored?: Schemas['AgentStep']
}

/** A step in the editor. `saved` steps keep their key: tasks may stand on it. */
export interface EditorStep {
  /** A number that never changes, so that a step keeps its place while it is edited. */
  uid: number
  saved: boolean
  key: string
  name: string
  type: StepType
  agent?: EditorAgent
  human?: { kind: HumanKind; instruction: string; skip_without_questions: boolean; person_only: boolean }
  check?: { action: CheckAction }
  outcomes: EditorOutcome[]
  skipForUserTasks: boolean
  numbers: StepNumbers
}

export interface EditorState {
  name: string
  rules: string
  steps: EditorStep[]
}

export const reservedKeys: readonly string[] = ['next', 'done', 'canceled', 'backlog']
export const keyPattern = /^[a-z][a-z0-9_]{0,39}$/

let nextUid = 1

const text = (value: number | null | undefined): string =>
  value === null || value === undefined ? '' : String(value)

export function fromWorkflow(workflow: Schemas['Workflow']): EditorState {
  const steps = workflow.steps
  const uids = new Map(steps.map((step) => [step.key, nextUid++]))
  return {
    name: workflow.name,
    rules: workflow.rules,
    steps: steps.map((step) => {
      const item: EditorStep = {
        uid: uids.get(step.key) ?? nextUid++,
        saved: true,
        key: step.key,
        name: step.name,
        type: step.type,
        outcomes: step.outcomes.map((outcome) => {
          const uid = uids.get(outcome.to)
          return { key: outcome.key, to: uid === undefined ? outcome.to : stepTarget(uid) }
        }),
        skipForUserTasks: step.skip_for_user_tasks ?? false,
        numbers: {
          timeout: text(step.type === 'agent' ? step.agent?.timeout_seconds : step.check?.timeout_seconds),
          maxVisits: text(step.max_visits),
        },
      }
      if (step.agent) {
        item.agent = {
          instruction: step.agent.instruction,
          controls: tokenFields(step.agent),
          resultSchema: step.agent.result_schema ?? 'work',
          runnerPublication: step.agent.runner_publication,
          independent: step.agent.independent ?? false,
          readOtherRepositories: step.agent.read_other_repositories ?? false,
          push: step.agent.push ?? true,
          run: stepRunValues(step.agent),
          stored: step.agent,
        }
      }
      if (step.human) {
        item.human = {
          kind: step.human.kind,
          instruction: step.human.instruction ?? '',
          skip_without_questions: step.human.skip_without_questions ?? false,
          person_only: step.human.person_only ?? false,
        }
      }
      if (step.check) item.check = { action: step.check.action }
      return item
    }),
  }
}

/** How the outcomes of a step are edited. */
export type OutcomeMode =
  /** The keys are fixed by the kind of the step. Only the targets change. */
  | { mode: 'fixed'; keys: string[] }
  /** One outcome. Its key is fixed, its target changes. */
  | { mode: 'single' }
  /** The agent names the outcome, so the keys are free. */
  | { mode: 'free' }

export function outcomeMode(step: Pick<EditorStep, 'type' | 'human'>): OutcomeMode {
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
export function defaultOutcomes(step: Pick<EditorStep, 'type' | 'human'>): EditorOutcome[] {
  const mode = outcomeMode(step)
  if (mode.mode === 'fixed') {
    return mode.keys.map((key) => ({ key, to: key === 'failed' || key === 'reject' ? 'canceled' : 'next' }))
  }
  if (mode.mode === 'single') return [{ key: 'released', to: 'next' }]
  return [{ key: 'done', to: 'next' }]
}

/** A new step of a type with the defaults of the contract. */
export function newStep(type: StepType, steps: readonly EditorStep[]): EditorStep {
  const taken = new Set(steps.map((item) => item.key))
  let n = 1
  while (taken.has(`${type}_${n}`)) n += 1
  const item: EditorStep = {
    uid: nextUid++,
    saved: false,
    key: `${type}_${n}`,
    name: '',
    type,
    outcomes: [],
    skipForUserTasks: false,
    numbers: { timeout: type === 'agent' ? '3600' : type === 'check' ? '7200' : '', maxVisits: '' },
  }
  if (type === 'agent') {
    item.agent = {
      instruction: '',
      resultSchema: 'work',
      independent: false,
      readOtherRepositories: false,
      push: true,
      run: { run: null, fallbacks: [] },
    }
  }
  if (type === 'human')
    item.human = { kind: 'approval', instruction: '', skip_without_questions: false, person_only: false }
  if (type === 'check') item.check = { action: 'wait_for_ci' }
  item.outcomes = defaultOutcomes(item)
  return item
}

/** The object of the new type replaces the object of the old one, and the outcomes start again. */
export function changeType(item: EditorStep, type: StepType): EditorStep {
  const fresh = newStep(type, [])
  const { agent: _agent, human: _human, check: _check, ...rest } = item
  return {
    ...rest,
    type,
    ...(fresh.agent ? { agent: fresh.agent } : {}),
    ...(fresh.human ? { human: fresh.human } : {}),
    ...(fresh.check ? { check: fresh.check } : {}),
    outcomes: fresh.outcomes,
    numbers: { ...item.numbers, timeout: fresh.numbers.timeout },
  }
}

/** A change of the kind of a human step resets the outcomes, which the kind fixes. */
export function changeHumanKind(item: EditorStep, kind: HumanKind): EditorStep {
  const next: EditorStep = {
    ...item,
    human: {
      kind,
      instruction: item.human?.instruction ?? '',
      skip_without_questions: kind === 'answers' ? (item.human?.skip_without_questions ?? false) : false,
      person_only: false,
    },
  }
  next.outcomes = defaultOutcomes(next)
  return next
}

/** A free outcome of an agent step, with a key that is not taken. At most ten outcomes. */
export function addOutcome(outcomes: readonly EditorOutcome[]): EditorOutcome[] {
  if (outcomes.length >= 10) return [...outcomes]
  const taken = new Set(outcomes.map((outcome) => outcome.key))
  let n = outcomes.length + 1
  while (taken.has(`outcome_${n}`)) n += 1
  return [...outcomes, { key: `outcome_${n}`, to: 'next' }]
}

/** The last outcome cannot go: a step needs one. */
export function removeOutcome(outcomes: readonly EditorOutcome[], index: number): EditorOutcome[] {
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
  const gone = steps[index]
  if (!gone) return [...steps]
  const target = stepTarget(gone.uid)
  return steps
    .filter((_, position) => position !== index)
    .map((item) => ({
      ...item,
      outcomes: item.outcomes.map((outcome) =>
        outcome.to === target ? { ...outcome, to: 'next' } : outcome,
      ),
    }))
}

export interface TargetOption {
  /** What the select holds: a fixed target or `step:<uid>`. */
  value: Target
  /** A fixed target has a text of its own. A step is named by its name or its key. */
  special: boolean
  label: string
}

/** The targets of an outcome: `next`, `done`, `canceled` and every other step. */
export function outcomeTargets(steps: readonly EditorStep[]): TargetOption[] {
  const special = specialTargets.map((value) => ({
    value: value as Target,
    special: true,
    label: value as string,
  }))
  // A step can be its own target: the server accepts an outcome that leads back to it.
  const all = steps.map((item) => ({
    value: stepTarget(item.uid),
    special: false,
    label: item.name || item.key,
  }))
  return [...special, ...all]
}

function numberOrOmit(value: string): number | undefined {
  return value.trim() === '' ? undefined : Number(value)
}

function agentBody(agent: EditorAgent, timeout: number | undefined): Schemas['AgentStep'] {
  const stored = agent.stored
  const body = {
    ...agent.controls,
    instruction: agent.instruction,
    result_schema: agent.resultSchema,
    read_other_repositories: agent.readOtherRepositories,
    push: agent.push,
    ...(agent.runnerPublication !== undefined ? { runner_publication: agent.runnerPublication } : {}),
    ...(agent.independent ? { independent: true } : {}),
    ...(stored?.run ? { run: stored.run } : {}),
    ...(stored?.fallbacks ? { fallbacks: stored.fallbacks } : {}),
    ...(timeout !== undefined ? { timeout_seconds: timeout } : {}),
  } as Schemas['AgentStep']
  const untouched = JSON.stringify(agent.run) === JSON.stringify(stepRunValues(stored))
  return untouched ? body : applyStepRun(body, agent.run)
}

/** The write body of the contract. Targets become keys here. Only the object of the type of a step goes along. */
export function toWrite(state: EditorState): Schemas['WorkflowWrite'] {
  const keys = new Map(state.steps.map((item) => [item.uid, item.key]))
  const resolve = (target: Target): string => {
    const uid = stepUid(target)
    if (uid === null) return target
    return keys.get(uid) ?? 'next'
  }
  return {
    name: state.name.trim(),
    rules: state.rules,
    steps: state.steps.map((item) => {
      const result: Schemas['Step'] = {
        key: item.key,
        name: item.name.trim(),
        type: item.type,
        outcomes: item.outcomes.map((outcome) => ({ key: outcome.key, to: resolve(outcome.to) })),
        max_visits: numberOrOmit(item.numbers.maxVisits) ?? null,
        skip_for_user_tasks: item.skipForUserTasks,
      }
      // An empty number is left out, so that the default of the server applies. The generated type
      // lists the defaults as required, which is why the objects are cast.
      const timeout = numberOrOmit(item.numbers.timeout)
      if (item.type === 'agent' && item.agent) result.agent = agentBody(item.agent, timeout)
      if (item.type === 'human' && item.human) {
        result.human = {
          kind: item.human.kind,
          skip_without_questions: item.human.kind === 'answers' && item.human.skip_without_questions,
          person_only: item.human.kind === 'approval' && item.human.person_only,
          ...(item.human.instruction !== '' ? { instruction: item.human.instruction } : {}),
        }
      }
      if (item.type === 'check' && item.check) {
        result.check = {
          action: item.check.action,
          ...(timeout !== undefined ? { timeout_seconds: timeout } : {}),
        } as Schemas['CheckStep']
      }
      return result
    }),
  }
}

/** True when the editor differs from what was saved. */
export function isDirty(saved: Schemas['WorkflowWrite'], state: EditorState): boolean {
  return (
    state.steps.some((step) => step.agent?.invalidTokens) ||
    JSON.stringify(saved) !== JSON.stringify(toWrite(state))
  )
}

/** The write body of a workflow as the server stored it. */
export function writeOf(workflow: Schemas['Workflow']): Schemas['WorkflowWrite'] {
  return toWrite(fromWorkflow(workflow))
}

export interface FieldErrors {
  name?: string
  rules?: string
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
    else if (path === 'rules') result.rules = key
    else if (match) {
      const index = Number(match[1])
      const bucket = (result.steps[index] ??= {})
      bucket[match[2] ?? ''] = key
    } else result.other[path] = key
  }
  return result
}

function isInteger(value: string): boolean {
  return /^-?\d+$/.test(value.trim())
}

/** Problems a person can see before the request, with the messages of the codes the server answers with. */
export function clientProblems(
  state: EditorState,
  accounts: readonly Pick<Schemas['ProviderAccount'], 'name' | 'provider'>[] = [],
): FieldErrors {
  const fields: Record<string, string> = {}
  if (state.name.trim() === '') fields.name = 'errors.field.required'
  else if (state.name.trim().length > 100) fields.name = 'errors.field.too_long'
  if (state.rules.length > 20000) fields.rules = 'errors.field.too_long'
  if (state.steps.length === 0) fields.steps = 'workflow.error.noSteps'
  const seen = new Set<string>()
  state.steps.forEach((item, index) => {
    const at = (path: string) => `steps[${index}].${path}`
    if (item.name.trim() === '') fields[at('name')] = 'errors.field.required'
    if (reservedKeys.includes(item.key)) fields[at('key')] = 'errors.field.reserved_key'
    else if (!keyPattern.test(item.key)) fields[at('key')] = 'errors.field.invalid_format'
    else if (seen.has(item.key)) fields[at('key')] = 'errors.field.not_unique'
    seen.add(item.key)
    if (item.type === 'agent' && item.agent) {
      if (item.agent.invalidTokens) fields[at('agent.controls')] = 'errors.field.invalid_format'
      if (item.agent.instruction.trim() === '') fields[at('agent.instruction')] = 'errors.field.required'
      else if (item.agent.instruction.length > 20000)
        fields[at('agent.instruction')] = 'errors.field.too_long'
      // Accounts that are not loaded yet are left to the server.
      if (accounts.length > 0) {
        for (const [path, key] of Object.entries(validateStepRun(item.agent.run, accounts))) {
          fields[at(`agent.${path}`)] = key
        }
      }
    }
    if (item.type === 'human' && (item.human?.instruction.length ?? 0) > 2000) {
      fields[at('human.instruction')] = 'errors.field.too_long'
    }
    // The keys of a free outcome. A fixed key comes from the kind of the step.
    const mode = outcomeMode(item)
    const outcomeKeys = new Set<string>()
    item.outcomes.forEach((outcome, row) => {
      if (mode.mode === 'free') {
        if (outcome.key === 'blocked') fields[at(`outcomes[${row}].key`)] = 'errors.field.reserved_key'
        else if (!keyPattern.test(outcome.key))
          fields[at(`outcomes[${row}].key`)] = 'errors.field.invalid_format'
      }
      if (outcomeKeys.has(outcome.key)) fields[at(`outcomes[${row}].key`)] = 'errors.field.not_unique'
      outcomeKeys.add(outcome.key)
    })
    const timeout = item.numbers.timeout.trim()
    if (timeout !== '' && item.type !== 'human' && item.type !== 'queue') {
      const limit = item.type === 'agent' ? [60, 86400] : [60, 604800]
      const n = Number(timeout)
      if (!isInteger(timeout)) fields[at(`${item.type}.timeout_seconds`)] = 'errors.field.invalid_format'
      else if (n < (limit[0] ?? 0) || n > (limit[1] ?? 0))
        fields[at(`${item.type}.timeout_seconds`)] = 'errors.field.out_of_range'
    }
    const visits = item.numbers.maxVisits.trim()
    if (visits !== '') {
      if (!isInteger(visits)) fields[at('max_visits')] = 'errors.field.invalid_format'
      else if (Number(visits) < 1 || Number(visits) > 50)
        fields[at('max_visits')] = 'errors.field.out_of_range'
    }
  })
  return splitFieldErrors(fields)
}

export function hasErrors(errors: FieldErrors): boolean {
  return (
    errors.name !== undefined ||
    errors.rules !== undefined ||
    Object.keys(errors.steps).length > 0 ||
    Object.keys(errors.other).length > 0
  )
}

// The server returns one detail per unmet requirement on the same checkbox.
export function publicationProblem(
  detail: string,
  t: (key: string, values: Record<string, string>) => string,
): string {
  const outcome = /^Add the (\w+) outcome to (\w+)\.$/.exec(detail)
  if (outcome) return t('workflow.agent.publicationOutcome', { outcome: outcome[1]!, step: outcome[2]! })
  const route = /^Route (\w+\.\w+) to (\w+)\.$/.exec(detail)
  if (route) return t('workflow.agent.publicationRoute', { path: route[1]!, target: route[2]! })
  const step = /^Add the (\w+) agent step\.$/.exec(detail)?.[1]
  if (step) return t('workflow.agent.publicationStep', { step })
  const independent = /^Mark (\w+) as independent\.$/.exec(detail)?.[1]
  if (independent) return t('workflow.agent.publicationIndependent', { step: independent })
  const personal = /^Run (\w+) for personal tasks too\.$/.exec(detail)?.[1]
  if (personal) return t('workflow.agent.publicationPersonal', { step: personal })
  return t('workflow.agent.runnerPublicationError', {})
}
