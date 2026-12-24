// SPDX-License-Identifier: Elastic-2.0

/**
 * The families of values the contract lists. Each has one message per value,
 * under `<family>.<value>`. `check:web-i18n` compares every family with the
 * generated types, so a new value without a text fails the check.
 */
export type LabelFamily =
  | 'task.state'
  | 'initiatives.state'
  | 'task.stepStatus'
  | 'task.attention'
  | 'task.priority'
  | 'task.askLevel'
  | 'task.level'
  | 'task.suggestionTarget'
  | 'task.comment.kind'
  | 'inbox.reason'
  | 'inbox.personReason'
  | 'run.state'
  | 'run.failure'
  | 'human.kind'
  | 'workflows.checkAction'
  | 'workflows.stepType'
  | 'project.branch.state'
  | 'provider.family'
  | 'provider.billing'
  | 'provider.blocked'
  | 'task.cancelReason'
  | 'activity.results.returnReason'
  | 'activity.results.failureReason'
  | 'orchestrator.mode'
  | 'orchestrator.key'
  | 'orchestrator.authority'
  | 'orchestrator.state'
  | 'orchestrator.actionState'
  | 'orchestrator.noWayBack'

/** The text of a value of a family. A value the app does not know yet shows as it is. */
export function useEnumLabel() {
  const { t, te } = useI18n()
  return (family: LabelFamily, value: string): string => {
    const key = `${family}.${value}`
    return te(key) ? t(key) : value
  }
}
