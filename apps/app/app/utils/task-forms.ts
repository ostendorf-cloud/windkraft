// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

// The rules of the task forms. Components show the result and send the request.

export const titleMaxLength = 200
export const descriptionMaxLength = 100000

export const answerMaxLength = 4000
export const commentMaxLength = 20000

export interface TaskFormValues {
  project_id: string
  title: string
  description: string
  priority: Schemas['Priority']
  backlog: boolean
}

/** Field path to message key. Empty when the form is valid. */
export type FormErrors = Record<string, string>

export function validateTaskForm(
  values: Pick<TaskFormValues, 'title' | 'description'> & { project_id?: string },
  needProject: boolean,
): FormErrors {
  const errors: FormErrors = {}
  if (needProject && !values.project_id) errors.project_id = 'errors.field.required'
  const title = values.title.trim()
  if (title === '') errors.title = 'errors.field.required'
  else if (title.length > titleMaxLength) errors.title = 'errors.field.too_long'
  if (values.description.length > descriptionMaxLength) errors.description = 'errors.field.too_long'
  return errors
}

export function buildTaskCreate(values: TaskFormValues): Schemas['TaskCreate'] {
  return {
    project_id: values.project_id,
    title: values.title.trim(),
    description: values.description,
    priority: values.priority,
    state: values.backlog ? 'backlog' : 'new',
  }
}

export interface RespondInput {
  request: Schemas['HumanRequest']
  outcome: string
  comment: string
  /** The answer per question id. */
  answers: Record<string, string>
}

export interface RespondErrors {
  comment?: string
  /** Message key per question id. */
  answers: Record<string, string>
}

/**
 * A rejection needs a comment. Every question of the kind `answers` needs an
 * answer. Nothing else is checked: the server decides the rest.
 */
export function validateRespond(input: RespondInput): RespondErrors {
  const errors: RespondErrors = { answers: {} }
  if (input.outcome === 'reject' && input.comment.trim() === '') errors.comment = 'errors.field.required'
  if (input.request.kind === 'answers') {
    for (const question of input.request.questions ?? []) {
      if ((input.answers[question.id] ?? '').trim() === '')
        errors.answers[question.id] = 'errors.field.required'
    }
  }
  return errors
}

export function hasRespondErrors(errors: RespondErrors): boolean {
  return errors.comment !== undefined || Object.keys(errors.answers).length > 0
}

/** The body of `POST /tasks/{id}/respond`. It names the request it answers. */
export function buildRespond(input: RespondInput): Schemas['HumanResponse'] {
  const body: Schemas['HumanResponse'] = { request_id: input.request.id, outcome: input.outcome }
  const comment = input.comment.trim()
  if (comment !== '') body.comment = comment
  if (input.request.kind === 'answers') {
    body.answers = (input.request.questions ?? []).map((question) => ({
      question_id: question.id,
      answer: (input.answers[question.id] ?? '').trim(),
    }))
  }
  return body
}

/** The answers a person has not written yet, filled from the recommendations. */
export function recommendedAnswers(questions: readonly Schemas['Question'][]): Record<string, string> {
  const answers: Record<string, string> = {}
  for (const question of questions) {
    if (question.recommended) answers[question.id] = question.recommended
  }
  return answers
}

/** The outcome keys of the request that a button may send. */
export function pickOutcome(request: Schemas['HumanRequest'], wanted: string): string | null {
  return request.outcomes.includes(wanted) ? wanted : null
}

/**
 * Turns the field errors of the server into errors of the form. A field `comment` is the comment.
 * A field `answers.<question id>`, `answers[<question id>]` or `answers[<index>].answer` is an answer.
 */
export function respondErrorsFromServer(
  fields: Record<string, string>,
  questions: readonly Schemas['Question'][],
): RespondErrors {
  const errors: RespondErrors = { answers: {} }
  for (const [field, key] of Object.entries(fields)) {
    if (field === 'comment') {
      errors.comment = key
      continue
    }
    const match = /^answers(?:\.|\[)([^\].]+)\]?/.exec(field)
    const name = match?.[1]
    if (name === undefined) continue
    const question = /^\d+$/.test(name) ? questions[Number(name)] : questions.find((item) => item.id === name)
    if (question) errors.answers[question.id] = key
  }
  return errors
}
