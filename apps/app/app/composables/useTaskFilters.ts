// SPDX-License-Identifier: Elastic-2.0

import { priorities, taskStates, type Schemas } from '@windkraft/api-client'
import { parseRelease } from '../utils/releases'
import { maxSearchLength } from './useTaskSearch'

type TaskState = Schemas['TaskState']

/** The value of the State filter for every task that is not done and not canceled. */
export const openTaskFilter = 'open'
/** The values of the State filter that stand for what happens in the step of an active task. */
export const runningTaskFilter = 'running'
export const waitingTaskFilter = 'waiting'

function oneOf<T extends string>(value: string | null, allowed: readonly T[]): T | undefined {
  return allowed.find((candidate) => candidate === value)
}

/** The states a value of the State filter stands for. An unknown value stands for none. */
export function statesForFilter(value: string | null): TaskState[] | undefined {
  if (value === openTaskFilter) return taskStates.filter((s) => s !== 'done' && s !== 'canceled')
  const single = oneOf(value, taskStates)
  return single ? [single] : undefined
}

/** The step statuses a value of the State filter stands for. Only active tasks have one. */
export function stepStatusesForFilter(value: string | null): Schemas['StepStatus'][] | undefined {
  if (value === runningTaskFilter) return ['running', 'checking']
  return value === waitingTaskFilter ? ['waiting'] : undefined
}

/** The words of `q` as a request takes them, or `undefined` for no search. */
export function searchWords(value: string | null): string | undefined {
  // The API counts characters, so an emoji at the limit stays whole.
  return (
    Array.from(value?.trim() ?? '')
      .slice(0, maxSearchLength)
      .join('') || undefined
  )
}

/** The filters of the task list. They live in the URL, so a reload shows the same list. */
export function useTaskFilters() {
  const state = useQueryParam('state')
  const priority = useQueryParam('priority')
  const project = useQueryParam('project')
  const release = useQueryParam('release')
  const q = useQueryParam('q')

  const filters = computed<TaskFilters>(() => {
    const result: TaskFilters = {}
    const s = statesForFilter(state.value)
    const p = oneOf(priority.value, priorities)
    if (s) result.states = s
    const steps = stepStatusesForFilter(state.value)
    if (steps) result.step_statuses = steps
    if (p) result.priority = p
    if (project.value) result.project_id = project.value
    // A release belongs to a project: without one it filters nothing.
    const r = release.value ? parseRelease(release.value) : null
    if (project.value && r) result.release = r
    const words = searchWords(q.value)
    if (words) result.q = words
    return result
  })

  return { state, priority, project, release, filters }
}
