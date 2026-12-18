// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import { ApiError } from '@windkraft/api-client'
import { describeFailure, fieldMessageKey } from '../app/utils/form-errors'
import { humanizeKey, nextSelection } from '../app/utils/text'
import {
  buildRespond,
  buildTaskCreate,
  hasRespondErrors,
  pickOutcome,
  recommendedAnswers,
  respondErrorsFromServer,
  validateRespond,
  validateTaskForm,
  type TaskFormValues,
} from '../app/utils/task-forms'

const values: TaskFormValues = {
  project_id: 'p1',
  title: '  Export the orders  ',
  description: 'Write **CSV**.',
  priority: 'high',
  backlog: false,
}

describe('validateTaskForm', () => {
  it('accepts a complete form', () => {
    expect(validateTaskForm(values, true)).toEqual({})
  })

  it('needs a project only when a task is created', () => {
    expect(validateTaskForm({ ...values, project_id: '' }, true)).toEqual({
      project_id: 'errors.field.required',
    })
    expect(validateTaskForm({ ...values, project_id: '' }, false)).toEqual({})
  })

  it('needs a title and keeps it short', () => {
    expect(validateTaskForm({ ...values, title: '   ' }, true)).toEqual({ title: 'errors.field.required' })
    expect(validateTaskForm({ ...values, title: 'x'.repeat(201) }, true)).toEqual({
      title: 'errors.field.too_long',
    })
  })

  it('keeps the description short', () => {
    expect(validateTaskForm({ ...values, description: 'x'.repeat(100001) }, true)).toEqual({
      description: 'errors.field.too_long',
    })
  })
})

describe('buildTaskCreate', () => {
  it('trims the title and starts the task', () => {
    expect(buildTaskCreate(values)).toEqual({
      project_id: 'p1',
      title: 'Export the orders',
      description: 'Write **CSV**.',
      priority: 'high',
      state: 'new',
    })
  })

  it('parks the task in the backlog', () => {
    expect(buildTaskCreate({ ...values, backlog: true }).state).toBe('backlog')
  })
})

const approval: Schemas['HumanRequest'] = { id: 'r1', kind: 'approval', outcomes: ['approve', 'reject'] }
const answers: Schemas['HumanRequest'] = {
  id: 'r2',
  kind: 'answers',
  outcomes: ['answered'],
  questions: [
    { id: 'q1', title: 'Pagination', body: 'Cursor or offset?', recommended: 'Cursor.' },
    { id: 'q2', title: 'Size', body: 'How many?' },
  ],
}

describe('validateRespond', () => {
  it('lets an approval pass without a comment', () => {
    const errors = validateRespond({ request: approval, outcome: 'approve', comment: '', answers: {} })
    expect(hasRespondErrors(errors)).toBe(false)
  })

  it('blocks a rejection without a comment', () => {
    const errors = validateRespond({ request: approval, outcome: 'reject', comment: '  ', answers: {} })
    expect(errors.comment).toBe('errors.field.required')
    expect(hasRespondErrors(errors)).toBe(true)
  })

  it('lets a rejection with a comment pass', () => {
    const errors = validateRespond({
      request: approval,
      outcome: 'reject',
      comment: 'No tests.',
      answers: {},
    })
    expect(hasRespondErrors(errors)).toBe(false)
  })

  it('needs an answer to every question', () => {
    const errors = validateRespond({
      request: answers,
      outcome: 'answered',
      comment: '',
      answers: { q1: 'Cursor.' },
    })
    expect(errors.answers).toEqual({ q2: 'errors.field.required' })
  })
})

describe('buildRespond', () => {
  it('names the request it answers', () => {
    expect(buildRespond({ request: approval, outcome: 'approve', comment: '', answers: {} })).toEqual({
      request_id: 'r1',
      outcome: 'approve',
    })
  })

  it('sends the trimmed comment', () => {
    const body = buildRespond({ request: approval, outcome: 'reject', comment: ' No tests. ', answers: {} })
    expect(body.comment).toBe('No tests.')
  })

  it('sends one answer per question in the order of the questions', () => {
    const body = buildRespond({
      request: answers,
      outcome: 'answered',
      comment: '',
      answers: { q2: ' 50 ', q1: 'Cursor.' },
    })
    expect(body.answers).toEqual([
      { question_id: 'q1', answer: 'Cursor.' },
      { question_id: 'q2', answer: '50' },
    ])
  })
})

describe('recommendations and outcomes', () => {
  it('takes the recommended answers', () => {
    expect(recommendedAnswers(answers.questions ?? [])).toEqual({ q1: 'Cursor.' })
  })

  it('offers only an outcome the request lists', () => {
    expect(pickOutcome(approval, 'approve')).toBe('approve')
    expect(pickOutcome(approval, 'done')).toBeNull()
  })
})

describe('describeFailure', () => {
  it('names the message of the error code and the fields', () => {
    const problem: Schemas['Problem'] = {
      type: 'about:blank',
      title: 'Invalid',
      status: 422,
      code: 'validation_failed',
      errors: [
        { field: 'title', code: 'required' },
        { field: 'title', code: 'too_long' },
        { field: 'priority', code: 'from_the_future' as Schemas['FieldErrorCode'] },
      ],
    }
    const failure = describeFailure(new ApiError('validation_failed', 422, 'Invalid', problem))
    expect(failure.code).toBe('validation_failed')
    expect(failure.messageKey).toBe('errors.code.validation_failed')
    expect(failure.fields).toEqual({ title: 'errors.field.required', priority: 'errors.field.unknown' })
  })

  it('treats another error as a network error', () => {
    expect(describeFailure(new TypeError('Failed to fetch'))).toEqual({
      code: 'network',
      messageKey: 'errors.network',
      fields: {},
    })
  })

  it('maps field codes to messages', () => {
    expect(fieldMessageKey('in_use')).toBe('errors.field.in_use')
    expect(fieldMessageKey('weird')).toBe('errors.field.unknown')
  })
})

describe('text helpers', () => {
  it('turns a key into a phrase', () => {
    expect(humanizeKey('changes_requested')).toBe('Changes requested')
    expect(humanizeKey('ok')).toBe('Ok')
  })

  it('selects the next item after the selected one', () => {
    expect(nextSelection(['a', 'b', 'c'], 'a')).toBe('b')
  })

  it('selects the one before when the last one is selected', () => {
    expect(nextSelection(['a', 'b', 'c'], 'c')).toBe('b')
  })

  it('selects the first when the item is gone, and nothing when the list is empty', () => {
    expect(nextSelection(['a', 'b'], 'z')).toBe('a')
    expect(nextSelection([], 'z')).toBeNull()
    expect(nextSelection(['a'], 'a')).toBeNull()
    expect(nextSelection(['a'], null)).toBeNull()
  })
})

describe('respondErrorsFromServer', () => {
  const questions = answers.questions ?? []

  it('maps the comment and the answers by question ID', () => {
    const errors = respondErrorsFromServer(
      { comment: 'errors.field.required', 'answers.q2': 'errors.field.too_long' },
      questions,
    )
    expect(errors.comment).toBe('errors.field.required')
    expect(errors.answers).toEqual({ q2: 'errors.field.too_long' })
  })

  it('maps an answer by index and by bracket', () => {
    const errors = respondErrorsFromServer(
      { 'answers[0].answer': 'errors.field.required', 'answers[q2]': 'errors.field.too_long' },
      questions,
    )
    expect(errors.answers).toEqual({ q1: 'errors.field.required', q2: 'errors.field.too_long' })
  })

  it('ignores a field it does not know', () => {
    expect(
      respondErrorsFromServer({ outcome: 'errors.field.invalid_format', 'answers[9]': 'x' }, questions),
    ).toEqual({
      answers: {},
    })
  })
})
