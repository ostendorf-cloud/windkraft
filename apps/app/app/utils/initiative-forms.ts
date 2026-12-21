// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

// The rules of the initiative view. Components show the result and send the request. The answers
// to a round are checked and built in `task-forms.ts`, the same way as for a human step.

export const initiativeTitleMaxLength = 200
export const ideaMaxLength = 20000

export interface InitiativeFormValues {
  title: string
  idea: string
}

/** Field path to message key. Empty when the form is valid. */
export function validateInitiativeForm(values: InitiativeFormValues): Record<string, string> {
  const errors: Record<string, string> = {}
  const title = values.title.trim()
  if (title === '') errors.title = 'errors.field.required'
  else if (title.length > initiativeTitleMaxLength) errors.title = 'errors.field.too_long'
  const idea = values.idea.trim()
  if (idea === '') errors.idea = 'errors.field.required'
  else if (idea.length > ideaMaxLength) errors.idea = 'errors.field.too_long'
  return errors
}

export function buildInitiativeCreate(values: InitiativeFormValues): Schemas['CreateInitiative'] {
  return { title: values.title.trim(), idea: values.idea.trim() }
}

/** A comment is required to request changes. */
export function validateChangeRequest(comment: string): string | null {
  return comment.trim() === '' ? 'errors.field.required' : null
}

const finalStates: readonly Schemas['InitiativeState'][] = ['live', 'failed', 'canceled']

/** Nothing changes any more in a final state, so there is nothing to cancel. */
export function isFinalState(state: Schemas['InitiativeState']): boolean {
  return finalStates.includes(state)
}

/** The states in which the person sees the tasks of the initiative. */
export function showsProgress(state: Schemas['InitiativeState']): boolean {
  return ['approved', 'building', 'waiting_for_owner', 'live', 'failed'].includes(state)
}

/** The round of questions that waits for an answer: the last round, when it has questions and no answer. */
export function openQuestionRound(
  initiative: Pick<Schemas['Initiative'], 'rounds'>,
): Schemas['Round'] | null {
  const last = initiative.rounds.at(-1)
  if (!last || last.questions.length === 0 || last.answered_at !== null) return null
  return last
}

export interface TaskGroups {
  done: Schemas['TaskSummary'][]
  waiting: Schemas['TaskSummary'][]
  running: Schemas['TaskSummary'][]
}

/**
 * The tasks of an initiative in three groups: done, waiting (queued, in the backlog or waiting
 * for a person) and running (an active task whose step runs or is checked). A canceled task belongs to none. The order inside a group is the
 * order of the list.
 */
export function groupInitiativeTasks(tasks: readonly Schemas['TaskSummary'][]): TaskGroups {
  const groups: TaskGroups = { done: [], waiting: [], running: [] }
  for (const task of tasks) {
    switch (task.state) {
      case 'done':
        groups.done.push(task)
        break
      case 'active':
        // An active task that is queued or waits for a person is not running.
        if (task.step_status === 'waiting' || task.step_status === 'waiting_for_person') {
          groups.waiting.push(task)
        } else {
          groups.running.push(task)
        }
        break
      case 'backlog':
      case 'new':
      case 'needs_attention':
        groups.waiting.push(task)
        break
    }
  }
  return groups
}
