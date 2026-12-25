// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { opinionRuns } from './opinions'

/**
 * What an entry of the log of the orchestrator changes, as rows for a person. Every value is text
 * of an agent or of a person: it is shown as text only.
 */

type Entry = Schemas['OrchestratorLogEntry']
type Record_ = Record<string, unknown>

export interface ChangeRow {
  /** The message key of the field, under `orchestrator.field`. */
  field: string
  /** What the row is about, for example the account of a budget. */
  subject: string | null
  /** The value before, or `null` when the entry holds none. */
  from: string | null
  /** The value the action sets, or `null` when it removes the value. */
  to: string | null
}

/** The message keys of the operations. An operation the app does not know shows its own name. */
export const operationKeys: Record<string, string> = {
  createTask: 'orchestrator.operation.createTask',
  createComment: 'orchestrator.operation.createComment',
  updateTask: 'orchestrator.operation.updateTask',
  setTargetRelease: 'orchestrator.operation.setTargetRelease',
  respondToTask: 'orchestrator.operation.respondToTask',
  passOnTask: 'orchestrator.operation.passOnTask',
  setTaskLevel: 'orchestrator.operation.setTaskLevel',
  cancelTask: 'orchestrator.operation.cancelTask',
  retryTask: 'orchestrator.operation.retryTask',
  moveTask: 'orchestrator.operation.moveTask',
  rebindTask: 'orchestrator.operation.rebindTask',
  startTaskAnyway: 'orchestrator.operation.startTaskAnyway',
  holdTask: 'orchestrator.operation.holdTask',
  endTaskHold: 'orchestrator.operation.endTaskHold',
  stopRun: 'orchestrator.operation.stopRun',
  deferTask: 'orchestrator.operation.deferTask',
  activateTask: 'orchestrator.operation.activateTask',
  updateProject: 'orchestrator.operation.updateProject',
  setProjectPriorityGroup: 'orchestrator.operation.setProjectPriorityGroup',
  replaceRunner: 'orchestrator.operation.replaceRunner',
  replaceWorkflow: 'orchestrator.operation.replaceWorkflow',
  replaceBudgets: 'orchestrator.operation.replaceBudgets',
  requestTaskOpinions: 'orchestrator.operation.requestTaskOpinions',
  createOrchestratorRule: 'orchestrator.operation.createOrchestratorRule',
  updateOrchestratorRule: 'orchestrator.operation.updateOrchestratorRule',
}

/** The operations that end work: accepting one asks once more. */
export const endingOperations: readonly string[] = ['cancelTask', 'stopRun']

const record = (value: unknown): Record_ =>
  typeof value === 'object' && value !== null && !Array.isArray(value) ? (value as Record_) : {}

const list = (value: unknown): Record_[] => (Array.isArray(value) ? value.map(record) : [])

function text(value: unknown): string | null {
  if (value === undefined || value === null || value === '') return null
  if (typeof value === 'string') return value
  if (Array.isArray(value)) return value.length === 0 ? null : value.map(text).join(', ')
  if (typeof value === 'object') {
    const parts = Object.entries(value)
      .filter(([, v]) => v !== null)
      .map(([k, v]) => `${k}: ${text(v)}`)
    return parts.length === 0 ? null : parts.join(', ')
  }
  return String(value)
}

function row(field: string, from: unknown, to: unknown, subject: string | null = null): ChangeRow {
  return { field, subject, from: text(from), to: text(to) }
}

/** A value with the name of what it mentions by ID, or itself when the entry names none. */
function named(value: unknown, names: Entry['names']): unknown {
  if (Array.isArray(value)) return value.map((v) => named(v, names))
  return typeof value === 'string' ? (names[value] ?? value) : value
}

/** The fields of a request that hold the ID of something with a name. */
const references = [
  'project_id',
  'runner_id',
  'blocked_by',
  'until_task_id',
  'workflow_id',
  'priority_group_id',
]

const knownFields = [
  'title',
  'description',
  'priority',
  'blocked_by',
  'limits',
  'project_id',
  'state',
  'target_release',
  'body',
  'outcome',
  'comment',
  'reason',
  'step_key',
  'runner_id',
  'until_task_id',
  'workflow_id',
  'priority_group_id',
]

/** The fields of a request that are no field of the thing it changes. */
const ignored = ['request_id', 'task_ids']

function requestRows(request: Record_, before: Record_, names: Entry['names']): ChangeRow[] {
  return Object.entries(request)
    .filter(([key, value]) => !ignored.includes(key) && (value !== null || key in before))
    .map(([key, value]) => {
      const show = (v: unknown) => (references.includes(key) ? named(v, names) : v)
      return knownFields.includes(key)
        ? row(key, show(before[key]), show(value))
        : row('other', show(before[key]), show(value), key)
    })
}

function budgetRows(request: Record_, before: Record_): ChangeRow[] {
  const next = new Map(list(request.budgets).map((b) => [String(b.account), b]))
  const old = new Map(list(before.budgets).map((b) => [String(b.account), b]))
  const rows: ChangeRow[] = []
  for (const account of new Set([...old.keys(), ...next.keys()])) {
    for (const field of ['monthly_usd', 'daily_usd']) {
      const from = old.get(account)?.[field] ?? null
      const to = next.get(account)?.[field] ?? null
      if (from !== to) rows.push(row(field, from, to, account))
    }
  }
  return rows
}

function stepRows(request: Record_, before: Record_, workflow: string | null): ChangeRow[] {
  const steps = new Map(list(request.steps).map((s) => [String(s.key), s]))
  const rows: ChangeRow[] = []
  for (const old of list(before.steps)) {
    const key = String(old.key)
    const agent = record(steps.get(key)?.agent)
    const account = record(agent.run).account ?? null
    const timeout = agent.timeout_seconds ?? null
    // Two workflows can have a step with the same key.
    const subject = workflow ? `${workflow} · ${key}` : key
    if (timeout !== old.timeout_seconds)
      rows.push(row('timeout_seconds', old.timeout_seconds, timeout, subject))
    if (account !== old.account) rows.push(row('account', old.account, account, subject))
  }
  return rows
}

/** Whether the runner takes work and one row per program and account whose slots change. */
function runnerRows(request: Record_, before: Record_): ChangeRow[] {
  const rows: ChangeRow[] = []
  if (typeof request.enabled === 'boolean') rows.push(row('enabled', before.enabled, request.enabled))
  const of = (c: Record_) => [c.agent_type, c.account].filter(Boolean).join(' · ')
  const old = new Map(list(before.capacity).map((c) => [of(c), c.slots]))
  for (const c of list(request.capacity)) rows.push(row('slots', old.get(of(c)), c.slots, of(c)))
  return rows
}

/** The models a round would ask, one row each, and the most runs it can take. */
function opinionRows(request: Record_): ChangeRow[] {
  const models = list(request.models)
  if (models.length === 0) return []
  return [
    ...models.map((model, index) => row('model', null, model, String(index + 1))),
    row('max_runs', null, opinionRuns(models.length).max),
  ]
}

/** The name of the project or runner that an entry is about, or `null`. */
export function targetName(entry: Entry): string | null {
  const id = entry.project_id ?? entry.runner_id
  return id ? (entry.names[id] ?? null) : null
}

export function changeRows(entry: Entry): ChangeRow[] {
  const request = record(entry.request)
  const before = record(entry.before)
  switch (entry.operation) {
    case 'requestTaskOpinions':
      return opinionRows(request)
    case 'replaceBudgets':
      return budgetRows(request, before)
    case 'updateProject': {
      const rows = requestRows(request, before, entry.names)
      for (const field of ['removed_person_steps', 'added_merge_steps']) {
        const steps = text(before[field])
        if (steps) rows.push(row(field, null, steps))
      }
      return rows
    }
    case 'setProjectPriorityGroup':
      // Both sides always show: `null` is no group.
      return [
        {
          field: 'priority_group_id',
          subject: null,
          from: text(named(before.priority_group_id, entry.names)),
          to: text(named(request.priority_group_id, entry.names)),
        },
      ]
    case 'replaceRunner':
      return runnerRows(request, before)
    case 'replaceWorkflow':
      return stepRows(request, before, entry.workflow_id && (entry.names[entry.workflow_id] ?? null))
    case 'setTargetRelease':
      // One row per task: an entry about several names no task of its own.
      return list(before.tasks).map((task) =>
        row(
          'target_release',
          task.target_release ?? '–',
          request.target_release,
          String(named(task.id, entry.names)),
        ),
      )
    case 'respondToTask': {
      const answers = list(request.answers).map((a) =>
        row('answer', null, a.answer ?? a.choice ?? a.choices, String(a.question_id)),
      )
      const { answers: _answers, ...others } = request
      const rest = requestRows(others, {}, entry.names)
      return [row('step', null, before.step_name), ...rest, ...answers]
    }
    case 'passOnTask':
    case 'setTaskLevel': {
      // The level is in the result too: passing on without one sets it as well.
      const { level, ...others } = request
      const rows = requestRows(others, before, entry.names)
      const to = record(entry.result).level ?? level
      return to ? [...rows, row('level', before.level, to)] : rows
    }
    case 'updateOrchestratorRule': {
      const rows = requestRows(request, before, entry.names)
      // A person who accepts sees which rule it is, also when its text stays.
      return 'text' in request ? rows : [row('other', null, before.text, 'text'), ...rows]
    }
    default:
      return requestRows(request, before, entry.names)
  }
}
