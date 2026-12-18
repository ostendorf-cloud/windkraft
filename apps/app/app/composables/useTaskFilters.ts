// SPDX-License-Identifier: Elastic-2.0

import { priorities, taskStates } from '@windkraft/api-client'

function oneOf<T extends string>(value: string | null, allowed: readonly T[]): T | undefined {
  return allowed.find((candidate) => candidate === value)
}

/** The filters of the task list. They live in the URL, so a reload shows the same list. */
export function useTaskFilters() {
  const state = useQueryParam('state')
  const priority = useQueryParam('priority')
  const project = useQueryParam('project')

  const filters = computed<TaskFilters>(() => {
    const result: TaskFilters = {}
    const s = oneOf(state.value, taskStates)
    const p = oneOf(priority.value, priorities)
    if (s) result.state = s
    if (p) result.priority = p
    if (project.value) result.project_id = project.value
    return result
  })

  return { state, priority, project, filters }
}
