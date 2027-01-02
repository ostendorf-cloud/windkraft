// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { secondsSince } from './overview-tasks.ts'

/** One step of the workflow in the history of a task. */
export interface HistoryStep {
  key: string
  name: string
  /** `waiting`: the step waits for the person. `skipped`: the task passed an agent step without a run. */
  state: 'done' | 'current' | 'waiting' | 'next' | 'skipped'
  /** The agents that worked on the step, each once, in order. */
  agents: Schemas['AgentType'][]
  /** How long the runs of the step took, and a step that waits since when. `null` when it is not known. */
  seconds: number | null
}

function runSeconds(run: Schemas['Run'], now: number): number {
  const start = run.started_at ? Date.parse(run.started_at) : Number.NaN
  if (Number.isNaN(start)) return 0
  const live = run.state === 'starting' || run.state === 'running'
  // A run that ended without a time adds nothing.
  const end = run.ended_at ? Date.parse(run.ended_at) : live ? now : start
  return Math.max(0, (end - start) / 1000)
}

/**
 * The steps of the revision a task runs on, with what the sessions of the task say about them. The sessions of
 * an opinion round are no step of the task. `sessions` is `null` while they are not known: then no step is
 * called skipped.
 */
export function taskHistory(
  steps: readonly Pick<Schemas['Step'], 'key' | 'name' | 'type'>[],
  task: Pick<Schemas['TaskSummary'], 'state' | 'step_key' | 'step_status'>,
  sessions: readonly Schemas['Session'][] | null,
  waitingSince: string | null,
  now: number,
): HistoryStep[] {
  const current = steps.findIndex((step) => step.key === task.step_key)
  return steps.map((step, index) => {
    const own = (sessions ?? [])
      .filter((session) => session.step_key === step.key && !session.opinion_round_id)
      .sort((a, b) => a.created_at.localeCompare(b.created_at))
    const runs = own.flatMap((session) => session.runs).filter((run) => run.started_at)
    const passed = task.state === 'done' || (current >= 0 && index < current)
    const waits = index === current && task.step_status === 'waiting_for_person'
    const state =
      task.state !== 'done' && index === current
        ? waits
          ? 'waiting'
          : 'current'
        : passed
          ? sessions && step.type === 'agent' && runs.length === 0
            ? 'skipped'
            : 'done'
          : 'next'
    return {
      key: step.key,
      name: step.name || step.key,
      state,
      agents: [...new Set(own.map((session) => session.agent_type))],
      seconds: waits
        ? secondsSince(waitingSince, now)
        : runs.length > 0
          ? Math.floor(runs.reduce((sum, run) => sum + runSeconds(run, now), 0))
          : null,
    }
  })
}
