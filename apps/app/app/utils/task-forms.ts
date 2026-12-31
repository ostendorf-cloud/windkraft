// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { TaskPick } from './dependencies'
import { parseRelease } from './releases.ts'

// The rules of the task forms. Components show the result and send the request.

export const titleMaxLength = 200
export const descriptionMaxLength = 100000
export const taskBranchMaxLength = 60

/** The form of the branch of a task: a type of a conventional commit, a slash and a slug. */
export const taskBranchPattern =
  /^(feat|fix|chore|docs|refactor|test|ci|build|perf|style|revert)\/[a-z0-9]+(-[a-z0-9]+)*$/

export const answerMaxLength = 4000
export const commentMaxLength = 20000

export interface TaskFormValues {
  project_id: string
  /** Empty follows the workflow of the project. */
  workflow_id: string
  title: string
  description: string
  priority: Schemas['Priority']
  ask_level: Schemas['AskLevel']
  /** Empty keeps the name the Plan step gives. */
  branch: string
  backlog: boolean
  /** Empty plans no release. */
  target_release: string
  /** The tasks that have to be done first. */
  blocked_by: TaskPick[]
}

/** Field path to message key. Empty when the form is valid. */
export type FormErrors = Record<string, string>

export function validateTaskForm(
  values: Pick<TaskFormValues, 'title' | 'description'> & {
    project_id?: string
    branch?: string
    target_release?: string
  },
  needProject: boolean,
): FormErrors {
  const errors: FormErrors = {}
  if (needProject && !values.project_id) errors.project_id = 'errors.field.required'
  const title = values.title.trim()
  if (title === '') errors.title = 'errors.field.required'
  else if (title.length > titleMaxLength) errors.title = 'errors.field.too_long'
  if (values.description.length > descriptionMaxLength) errors.description = 'errors.field.too_long'
  const branch = values.branch?.trim() ?? ''
  if (branch.length > taskBranchMaxLength) errors.branch = 'errors.field.too_long'
  else if (branch !== '' && !taskBranchPattern.test(branch)) errors.branch = 'errors.field.invalid_format'
  const release = values.target_release?.trim() ?? ''
  if (release !== '' && !parseRelease(release)) errors.target_release = 'errors.field.invalid_format'
  return errors
}

export function buildTaskCreate(values: TaskFormValues): Schemas['TaskCreate'] {
  const body: Schemas['TaskCreate'] = {
    project_id: values.project_id,
    title: values.title.trim(),
    description: values.description,
    priority: values.priority,
    ask_level: values.ask_level,
    state: values.backlog ? 'backlog' : 'new',
  }
  if (values.workflow_id !== '') body.workflow_id = values.workflow_id
  const branch = values.branch.trim()
  if (branch !== '') body.branch = branch
  const release = parseRelease(values.target_release)
  if (release) body.target_release = release
  if (values.blocked_by.length > 0) body.blocked_by = values.blocked_by.map((pick) => pick.id)
  return body
}

/**
 * The branch of an edited task, or `undefined` when it stays: it was pushed, or the person did not
 * change it. An empty field keeps the name, a name cannot be taken back.
 */
export function branchChange(
  task: Pick<Schemas['Task'], 'branch' | 'branch_pushed' | 'current_run_id'>,
  value: string,
): string | undefined {
  const branch = value.trim()
  if (task.branch_pushed || task.current_run_id || branch === '' || branch === task.branch) return undefined
  return branch
}

/** What a person entered for one question: the text, and the labels of the chosen options. */
export interface AnswerValue {
  text: string
  selected: string[]
  /** The person leaves this question to the agent. The text and the options do not count then. */
  decide?: boolean
  /** The person chose none of the options of a multiple choice. */
  none?: boolean
}

export interface RespondInput {
  /** Why the task is not needed, for an outcome that cancels it. */
  cancelReason?: Schemas['CancelReason'] | ''
  request: Schemas['HumanRequest']
  outcome: string
  comment: string
  /** The answer per question id. A missing one is empty. */
  answers: Record<string, AnswerValue | undefined>
  /** Every question without an answer is left to the agent. */
  decideAll?: boolean
}

export interface RespondErrors {
  comment?: string
  /** Message key per question id. */
  answers: Record<string, string>
}

/** A question without a kind is a text question, as every question was before the kinds. */
export function questionKind(question: Schemas['Question']): Schemas['QuestionKind'] {
  return question.kind ?? 'text'
}

/** A multiple choice is also answered by "none of these" and by a note alone. */
function isChoiceAnswered(question: Schemas['Question'], value: AnswerValue | undefined): boolean {
  if ((value?.selected.length ?? 0) > 0) return true
  return questionKind(question) === 'multiple' && (value?.none === true || (value?.text ?? '').trim() !== '')
}

/**
 * Every text question needs a text, a single choice exactly one option and a multiple choice at
 * least one, "none of these" or a note, unless the person leaves it to the agent, for that
 * question or for all that are open. Returns the message key per question id. Nothing else is
 * checked: the server decides the rest.
 */
export function validateAnswers(
  questions: readonly Schemas['Question'][],
  answers: Record<string, AnswerValue | undefined>,
  decideAll = false,
): Record<string, string> {
  const errors: Record<string, string> = {}
  if (decideAll) return errors
  for (const question of questions) {
    const value = answers[question.id]
    if (value?.decide) continue
    if (questionKind(question) === 'text') {
      if ((value?.text ?? '').trim() === '') errors[question.id] = 'errors.field.required'
    } else if (!isChoiceAnswered(question, value)) {
      errors[question.id] = 'respond.choose'
    }
  }
  return errors
}

/**
 * A rejection needs a comment. The answers follow `validateAnswers`.
 */
export function validateRespond(input: RespondInput): RespondErrors {
  const errors: RespondErrors = { answers: {} }
  if (input.outcome === 'reject' && input.comment.trim() === '') errors.comment = 'errors.field.required'
  if (input.request.kind === 'answers') {
    errors.answers = validateAnswers(input.request.questions ?? [], input.answers, input.decideAll)
  }
  return errors
}

export function hasRespondErrors(errors: RespondErrors): boolean {
  return errors.comment !== undefined || Object.keys(errors.answers).length > 0
}

/** The answers of a person to a list of questions, in the order of the questions. */
export function buildAnswers(
  questions: readonly Schemas['Question'][],
  answers: Record<string, AnswerValue | undefined>,
  decideAll = false,
): Schemas['Answer'][] {
  const result: Schemas['Answer'][] = []
  for (const question of questions) {
    const value = answers[question.id]
    const text = (value?.text ?? '').trim()
    const answer: Schemas['Answer'] = { question_id: question.id }
    if (value?.decide) {
      answer.decide_yourself = true
    } else if (questionKind(question) === 'text') {
      // With "decide all", a question without a text is left to the server to fill in.
      if (decideAll && text === '') continue
      answer.answer = text
    } else {
      if (decideAll && !isChoiceAnswered(question, value)) continue
      if (value?.none) {
        answer.none_selected = true
      } else {
        // Keep the order of the options, not the order of the clicks.
        const chosen = value?.selected ?? []
        answer.selected = (question.options ?? [])
          .map((option) => option.label)
          .filter((label) => chosen.includes(label))
      }
      if (text !== '') answer.answer = text
    }
    result.push(answer)
  }
  return result
}

/** The body of `POST /tasks/{id}/respond`. It names the request it answers. */
export function buildRespond(input: RespondInput): Schemas['HumanResponse'] {
  const body: Schemas['HumanResponse'] = { request_id: input.request.id, outcome: input.outcome }
  const comment = input.comment.trim()
  if (comment !== '') body.comment = comment
  if (input.cancelReason) body.cancel_reason = input.cancelReason
  if (input.request.kind === 'answers') {
    if (input.decideAll) body.decide_all_open = true
    body.answers = buildAnswers(input.request.questions ?? [], input.answers, input.decideAll)
  }
  return body
}

/**
 * The answers a person has not written yet, filled from the recommendations: the recommended
 * text of a text question and the recommended options of a choice question.
 */
export function recommendedAnswers(questions: readonly Schemas['Question'][]): Record<string, AnswerValue> {
  const answers: Record<string, AnswerValue> = {}
  for (const question of questions) {
    if (questionKind(question) === 'text') {
      if (question.recommended) answers[question.id] = { text: question.recommended, selected: [] }
    } else if (question.recommended_options && question.recommended_options.length > 0) {
      answers[question.id] = { text: '', selected: [...question.recommended_options] }
    }
  }
  return answers
}

/** The outcome keys of the request that a button may send. */
export function pickOutcome(request: Schemas['HumanRequest'], wanted: string): string | null {
  return request.outcomes.includes(wanted) ? wanted : null
}

/**
 * Turns the field errors of the server into errors of the form. A field `comment` is the comment.
 * A field `answers.<question id>`, `answers[<question id>]`, `answers[<index>].answer` or
 * `answers[<index>].selected` is an answer.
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
