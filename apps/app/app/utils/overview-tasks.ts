// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

// What the overview shows of the tasks that need the person, run or wait, without the view.

type TaskSummary = Schemas['TaskSummary']
type Session = Schemas['Session']

/** The run a task has now: its agent, its runner and when it started. */
export interface TaskRun {
  agentType: Schemas['AgentType']
  runnerName: string
  startedAt: string | null
}

/**
 * The run of each task, by the ID of the run the task names. A session that belongs to another run, such as
 * an opinion or a turn of the orchestrator, is no run of the task. A check has no run.
 */
export function runsOfTasks(
  tasks: readonly Pick<TaskSummary, 'id' | 'current_run_id' | 'step_status'>[],
  sessions: readonly Session[],
): Map<string, TaskRun> {
  const byRun = new Map<string, { session: Session; run: Session['runs'][number] }>()
  for (const session of sessions) for (const run of session.runs) byRun.set(run.id, { session, run })
  const out = new Map<string, TaskRun>()
  for (const task of tasks) {
    const found =
      task.step_status === 'running' && task.current_run_id ? byRun.get(task.current_run_id) : undefined
    if (found)
      out.set(task.id, {
        agentType: found.session.agent_type,
        runnerName: found.session.runner_name,
        startedAt: found.run.started_at ?? null,
      })
  }
  return out
}

/** The reasons a task waits for, besides the person: what needs the person stands in its own list. */
export const waitReasons = ['runner', 'dependency', 'limit', 'orchestrator', 'other'] as const
export type WaitReason = (typeof waitReasons)[number]

/** The reasons with the number of their tasks. A reason without a task is left out. */
export function waitGroups(
  waiting: Schemas['ActivityWaitingCounts'] | null | undefined,
): { reason: WaitReason; count: number }[] {
  if (!waiting) return []
  return waitReasons.map((reason) => ({ reason, count: waiting[reason] })).filter((group) => group.count > 0)
}

/** Whole seconds since a moment, or `null` when it is not known. A clock that runs ahead gives 0. */
export function secondsSince(at: string | null | undefined, now: number): number | null {
  const start = at ? Date.parse(at) : Number.NaN
  return Number.isNaN(start) ? null : Math.max(0, Math.floor((now - start) / 1000))
}

/** The place of a step in its workflow, or `null` when the workflow does not have the step. */
export function stepPlace(
  steps: readonly Pick<Schemas['Step'], 'key' | 'name'>[] | undefined,
  key: string | null | undefined,
): { index: number; total: number; name: string } | null {
  const index = steps?.findIndex((step) => step.key === key) ?? -1
  return steps && index >= 0 ? { index, total: steps.length, name: steps[index]!.name } : null
}

const approvals = ['plan_approval', 'concept_approval', 'triage_approval'] as const

/** What the person does with a request, as a message key and, for questions, their number. */
export function requestAction(
  stepKey: string | null | undefined,
  kind: Schemas['HumanKind'],
  questions: number | null = null,
): { key: string; count: number | null } {
  if (kind === 'action') return { key: 'request.action', count: null }
  if (kind === 'answers')
    return questions === null
      ? { key: 'request.answers', count: null }
      : { key: 'request.questions', count: questions }
  const known = approvals.find((key) => key === stepKey)
  return { key: known ? `request.${known}` : 'request.approval', count: null }
}
