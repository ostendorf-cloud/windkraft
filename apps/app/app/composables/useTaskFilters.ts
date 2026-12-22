// SPDX-License-Identifier: Elastic-2.0

import { priorities, taskStates, type Schemas } from '@windkraft/api-client'
import { parseRelease } from '../utils/releases'

type TaskState = Schemas['TaskState']

/** The value of the State filter for every task that is not done and not canceled. */
export const openTaskFilter = 'open'

function oneOf<T extends string>(value: string | null, allowed: readonly T[]): T | undefined {
  return allowed.find((candidate) => candidate === value)
}

/** The states a value of the State filter stands for. An unknown value stands for none. */
export function statesForFilter(value: string | null): TaskState[] | undefined {
  if (value === openTaskFilter) return taskStates.filter((s) => s !== 'done' && s !== 'canceled')
  const single = oneOf(value, taskStates)
  return single ? [single] : undefined
}

/** The filters of the task list. They live in the URL, so a reload shows the same list. */
export function useTaskFilters() {
  const state = useQueryParam('state')
  const priority = useQueryParam('priority')
  const project = useQueryParam('project')
  const release = useQueryParam('release')

  const filters = computed<TaskFilters>(() => {
    const result: TaskFilters = {}
    const s = statesForFilter(state.value)
    const p = oneOf(priority.value, priorities)
    if (s) result.states = s
    if (p) result.priority = p
    if (project.value) result.project_id = project.value
    // A release belongs to a project: without one it filters nothing.
    const r = release.value ? parseRelease(release.value) : null
    if (project.value && r) result.release = r
    return result
  })

  return { state, priority, project, release, filters }
}
