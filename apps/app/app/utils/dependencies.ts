// SPDX-License-Identifier: Elastic-2.0

import { ApiError, type Schemas } from '@windkraft/api-client'

// The rules of the dependencies of a task. Components show the result and send the request.

/** The most tasks one task may depend on. */
export const dependencyMax = 50

/** A task a person chose in the picker. */
export type TaskPick = Pick<Schemas['TaskDependency'], 'id' | 'number' | 'title'>

const finished: readonly Schemas['TaskState'][] = ['done', 'canceled']

/** The numbers a row names before it counts the rest. */
const rowNumbers = 3

/**
 * The text of a row that waits: at most three numbers and then the count of the others. `null` when
 * the task is finished or no link is open: a link is open while it is not waived and the other task
 * is not done.
 */
export function waitingFor(
  task: Pick<Schemas['TaskSummary'], 'state' | 'blocked_by'>,
): { numbers: string; more: number } | null {
  if (finished.includes(task.state)) return null
  const open = task.blocked_by.filter((item) => !item.waived && item.state !== 'done')
  if (open.length === 0) return null
  return {
    numbers: open
      .slice(0, rowNumbers)
      .map((item) => `#${item.number}`)
      .join(', '),
    more: Math.max(0, open.length - rowNumbers),
  }
}

export function taskPicks(links: readonly Schemas['TaskDependency'][]): TaskPick[] {
  return links.map(({ id, number, title }) => ({ id, number, title }))
}

/**
 * The list an update sends, or `undefined` when the person did not change it. An absent field keeps
 * the links, so a link somebody else added in the meantime stays.
 */
export function dependencyChange(
  task: Pick<Schemas['Task'], 'blocked_by'>,
  picks: readonly TaskPick[],
): string[] | undefined {
  const before = new Set(task.blocked_by.map((item) => item.id))
  if (picks.length === before.size && picks.every((pick) => before.has(pick.id))) return undefined
  return picks.map((pick) => pick.id)
}

/**
 * What the server names with a refused dependency: the number of a canceled task, or the path of a
 * cycle. The detail of an unknown task is an ID, which tells a person nothing.
 */
export function dependencyDetail(error: unknown): string | undefined {
  if (!(error instanceof ApiError)) return undefined
  const details = (error.problem?.errors ?? [])
    .filter((item) => item.code === 'dependency_cycle' || item.code === 'task_canceled')
    .map((item) => item.detail)
    .filter(Boolean)
  return details.length > 0 ? details.join(', ') : undefined
}
