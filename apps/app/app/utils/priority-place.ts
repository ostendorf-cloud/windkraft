// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

/**
 * Where a task stands in the order, as a row and the page of a task show it: "Group 3, High" with
 * priority groups, the priority alone without them. The priority urgent stands before every group,
 * so it stands alone too.
 */
export function priorityPlace(
  task: Pick<Schemas['TaskSummary'], 'priority' | 'priority_group'>,
  priorityLabel: (priority: Schemas['Priority']) => string,
  t: (key: string, values: Record<string, unknown>) => string,
): string {
  const priority = priorityLabel(task.priority)
  if (!task.priority_group || task.priority === 'urgent') return priority
  return t('priorityGroup.place', { number: task.priority_group.number, priority })
}
