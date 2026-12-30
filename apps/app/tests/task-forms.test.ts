// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import { ApiError } from '@windkraft/api-client'
import { describeFailure, failureText, fieldMessageKey } from '../app/utils/form-errors'
import { humanizeKey, nextSelection, repeatingCheckNames } from '../app/utils/text'
import {
  branchChange,
  buildRespond,
  buildTaskCreate,
  hasRespondErrors,
  pickOutcome,
  questionKind,
  recommendedAnswers,
  respondErrorsFromServer,
  validateRespond,
  validateTaskForm,
  type TaskFormValues,
  validateAnswers,
} from '../app/utils/task-forms'

const values: TaskFormValues = {
  project_id: 'p1',
  workflow_id: '',
  title: '  Export the orders  ',
  description: 'Write **CSV**.',
  priority: 'high',
  ask_level: 'owner_decisions',
  branch: '',
  backlog: false,
  target_release: '',
  blocked_by: [],
}

describe('the workflow of a new task', () => {
  it('is sent only when the person chose one', () => {
    expect(buildTaskCreate(values)).not.toHaveProperty('workflow_id')
    expect(buildTaskCreate({ ...values, workflow_id: 'w1' }).workflow_id).toBe('w1')
  })
})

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

  it('accepts an empty branch and a branch of the form type/slug', () => {
    expect(validateTaskForm({ ...values, branch: '' }, true)).toEqual({})
    expect(validateTaskForm({ ...values, branch: 'fix/docs-favicon-base-path' }, true)).toEqual({})
  })

  it.each([
    'main',
    'windkraft/12',
    'feature/x',
    'feat/Upper',
    'feat/a--b',
    'feat/-a',
    'feat/a-',
    'feat/',
    'feat/a b',
  ])('refuses the branch %s', (branch) => {
    expect(validateTaskForm({ ...values, branch }, true)).toEqual({ branch: 'errors.field.invalid_format' })
  })

  it('keeps the branch short', () => {
    expect(validateTaskForm({ ...values, branch: `feat/${'a'.repeat(60)}` }, true)).toEqual({
      branch: 'errors.field.too_long',
    })
  })

  it('keeps the description short', () => {
    expect(validateTaskForm({ ...values, description: 'x'.repeat(100001) }, true)).toEqual({
      description: 'errors.field.too_long',
    })
  })
})

describe('branchChange', () => {
  const task = { branch: 'windkraft/7', branch_pushed: false, current_run_id: null }

  it('sends a changed name while the branch is not pushed', () => {
    expect(branchChange(task, ' fix/typo ')).toBe('fix/typo')
    expect(branchChange({ ...task, branch: 'chore/save-draft' }, 'fix/save-draft')).toBe('fix/save-draft')
  })

  it('sends nothing for the same name, an empty field or a pushed branch', () => {
    expect(branchChange(task, 'windkraft/7')).toBeUndefined()
    expect(branchChange(task, '  ')).toBeUndefined()
    expect(branchChange({ ...task, branch_pushed: true }, 'fix/typo')).toBeUndefined()
    expect(branchChange({ ...task, current_run_id: 'r1' }, 'fix/typo')).toBeUndefined()
  })
})

describe('buildTaskCreate', () => {
  it('trims the title and starts the task', () => {
    expect(buildTaskCreate(values)).toEqual({
      project_id: 'p1',
      title: 'Export the orders',
      description: 'Write **CSV**.',
      priority: 'high',
      ask_level: 'owner_decisions',
      state: 'new',
    })
  })

  it('sends the branch only when a person typed one', () => {
    expect(buildTaskCreate(values)).not.toHaveProperty('branch')
    expect(buildTaskCreate({ ...values, branch: ' feat/cursor-pagination ' }).branch).toBe(
      'feat/cursor-pagination',
    )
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
const choices: Schemas['HumanRequest'] = {
  id: 'r3',
  kind: 'answers',
  outcomes: ['answered'],
  questions: [
    {
      id: 'c1',
      title: 'Paging',
      body: 'Which?',
      kind: 'single',
      options: [{ label: 'Cursor' }, { label: 'Offset', description: 'Simple.' }],
      recommended_options: ['Cursor'],
      recommended: 'Stable.',
    },
    {
      id: 'c2',
      title: 'Formats',
      body: 'Which?',
      kind: 'multiple',
      options: [{ label: 'CSV' }, { label: 'JSON' }, { label: 'XML' }],
      recommended_options: ['CSV', 'JSON'],
    },
    { id: 'c3', title: 'Size', body: 'How many?', kind: 'text', recommended: '50' },
  ],
}
const text = (value: string) => ({ text: value, selected: [] })
const decide = { text: '', selected: [], decide: true }
const chosen = (...labels: string[]) => ({ text: '', selected: labels })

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
      answers: { q1: text('Cursor.') },
    })
    expect(errors.answers).toEqual({ q2: 'errors.field.required' })
  })

  it('needs a text, not blanks, for a text question', () => {
    const errors = validateRespond({
      request: answers,
      outcome: 'answered',
      comment: '',
      answers: { q1: text('  '), q2: text('50') },
    })
    expect(errors.answers).toEqual({ q1: 'errors.field.required' })
  })

  it('needs a choice for a single and a multiple question, and no text', () => {
    const none = validateRespond({
      request: choices,
      outcome: 'answered',
      comment: '',
      answers: { c1: text('only a note'), c3: text('50') },
    })
    expect(none.answers).toEqual({ c1: 'respond.choose', c2: 'respond.choose' })
    const done = validateRespond({
      request: choices,
      outcome: 'answered',
      comment: '',
      answers: { c1: chosen('Offset'), c2: chosen('XML'), c3: text('50') },
    })
    expect(hasRespondErrors(done)).toBe(false)
  })
})

describe('validateRespond with decide yourself', () => {
  it('lets a question left to the agent pass, for every kind', () => {
    const errors = validateRespond({
      request: choices,
      outcome: 'answered',
      comment: '',
      answers: { c1: decide, c2: decide, c3: decide },
    })
    expect(hasRespondErrors(errors)).toBe(false)
  })

  it('still needs an answer to the other questions', () => {
    const errors = validateRespond({
      request: choices,
      outcome: 'answered',
      comment: '',
      answers: { c1: decide },
    })
    expect(errors.answers).toEqual({ c2: 'respond.choose', c3: 'errors.field.required' })
  })

  it('needs nothing from the questions without an answer when all open ones are left to the agent', () => {
    const errors = validateRespond({
      request: choices,
      outcome: 'answered',
      comment: '',
      answers: { c3: text('50') },
      decideAll: true,
    })
    expect(hasRespondErrors(errors)).toBe(false)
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
      answers: { q2: text(' 50 '), q1: text('Cursor.') },
    })
    expect(body.answers).toEqual([
      { question_id: 'q1', answer: 'Cursor.' },
      { question_id: 'q2', answer: '50' },
    ])
  })

  it('sends the chosen labels in the order of the options, and a note only when there is one', () => {
    const body = buildRespond({
      request: choices,
      outcome: 'answered',
      comment: '',
      answers: {
        c1: { text: ' Cheaper. ', selected: ['Offset'] },
        c2: chosen('XML', 'CSV'),
        c3: text('50'),
      },
    })
    expect(body.answers).toEqual([
      { question_id: 'c1', answer: 'Cheaper.', selected: ['Offset'] },
      { question_id: 'c2', selected: ['CSV', 'XML'] },
      { question_id: 'c3', answer: '50' },
    ])
  })
})

describe('a multiple choice with nothing chosen', () => {
  const request: Schemas['HumanRequest'] = {
    ...choices,
    questions: (choices.questions ?? []).filter((question) => question.id === 'c2'),
  }
  const cases = [
    { name: 'none of these', value: { text: '', selected: [], none: true }, sent: { none_selected: true } },
    {
      name: 'none of these with a note',
      value: { text: ' later ', selected: [], none: true },
      sent: { none_selected: true, answer: 'later' },
    },
    { name: 'a note alone', value: text('None of them'), sent: { selected: [], answer: 'None of them' } },
  ]

  for (const decideAll of [false, true]) {
    for (const { name, value, sent } of cases) {
      it(`takes ${name}${decideAll ? ' with decide all' : ''}`, () => {
        const input = { request, outcome: 'answered', comment: '', answers: { c2: value }, decideAll }
        expect(validateRespond(input).answers).toEqual({})
        expect(buildRespond(input).answers).toEqual([{ question_id: 'c2', ...sent }])
      })
    }
  }

  it('refuses an untouched question, also one with white space only', () => {
    for (const value of [chosen(), text('  ')]) {
      expect(validateAnswers(request.questions ?? [], { c2: value })).toEqual({ c2: 'respond.choose' })
    }
  })

  it('leaves an untouched question out with decide all', () => {
    const body = buildRespond({
      request,
      outcome: 'answered',
      comment: '',
      answers: { c2: text('  ') },
      decideAll: true,
    })
    expect(body.answers).toEqual([])
  })

  it('takes neither a note alone nor none of these for a single choice', () => {
    const single = (choices.questions ?? []).filter((question) => question.id === 'c1')
    for (const value of [text('note'), { text: '', selected: [], none: true }]) {
      expect(validateAnswers(single, { c1: value })).toEqual({ c1: 'respond.choose' })
    }
  })
})

describe('buildRespond with decide yourself', () => {
  it('sends the flag and no answer or choice for a question left to the agent', () => {
    const body = buildRespond({
      request: choices,
      outcome: 'answered',
      comment: '',
      answers: {
        c1: { text: 'old note', selected: ['Offset'], decide: true },
        c2: chosen('CSV'),
        c3: decide,
      },
    })
    expect(body.decide_all_open).toBeUndefined()
    expect(body.answers).toEqual([
      { question_id: 'c1', decide_yourself: true },
      { question_id: 'c2', selected: ['CSV'] },
      { question_id: 'c3', decide_yourself: true },
    ])
  })

  it('sends decide_all_open with the answers given so far, and leaves the others out', () => {
    const body = buildRespond({
      request: choices,
      outcome: 'answered',
      comment: '',
      answers: { c1: chosen('Offset'), c2: chosen(), c3: text('  ') },
      decideAll: true,
    })
    expect(body.decide_all_open).toBe(true)
    expect(body.answers).toEqual([{ question_id: 'c1', selected: ['Offset'] }])
  })

  it('sends decide_all_open alone when nothing is answered', () => {
    const body = buildRespond({
      request: answers,
      outcome: 'answered',
      comment: '',
      answers: {},
      decideAll: true,
    })
    expect(body).toEqual({ request_id: 'r2', outcome: 'answered', decide_all_open: true, answers: [] })
  })
})

describe('recommendations and outcomes', () => {
  it('takes the recommended answers', () => {
    expect(recommendedAnswers(answers.questions ?? [])).toEqual({ q1: text('Cursor.') })
  })

  it('selects the recommended options of a choice question and fills a text question', () => {
    expect(recommendedAnswers(choices.questions ?? [])).toEqual({
      c1: chosen('Cursor'),
      c2: chosen('CSV', 'JSON'),
      c3: text('50'),
    })
  })

  it('takes the reason of a choice question for no answer', () => {
    expect(
      recommendedAnswers([
        {
          id: 'c',
          title: 't',
          body: 'b',
          kind: 'single',
          options: [{ label: 'A' }],
          recommended: 'Because.',
        },
      ]),
    ).toEqual({})
  })

  it('treats a question without a kind as a text question', () => {
    expect(questionKind({ id: 'q', title: 't', body: 'b' })).toBe('text')
  })

  it('offers only an outcome the request lists', () => {
    expect(pickOutcome(approval, 'approve')).toBe('approve')
    expect(pickOutcome(approval, 'done')).toBeNull()
  })
})

describe('failureText', () => {
  const refused = (code: Schemas['ErrorCode'], detail?: string) =>
    new ApiError(code, 409, 'A fixed title', {
      type: 'about:blank',
      title: 'A fixed title',
      status: 409,
      code,
      detail,
    })

  it.each<[Schemas['ErrorCode'], string | undefined, string]>([
    ['conflict', 'The name is taken.', 'errors.code.invalid_state The name is taken.'],
    ['conflict', undefined, 'errors.code.conflict'],
    ['invalid_state', 'Switch it off.', 'errors.code.invalid_state Switch it off.'],
    ['invalid_state', undefined, 'errors.code.invalid_state'],
    ['not_found', 'Not for the person.', 'errors.code.not_found'],
  ])('%s with the detail %s', (code, detail, text) => {
    expect(failureText(refused(code, detail), (key) => key)).toBe(text)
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

  it('maps the selection of a choice question', () => {
    const errors = respondErrorsFromServer(
      { 'answers[0].selected': 'errors.field.required', 'answers[1].selected': 'errors.field.not_unique' },
      choices.questions ?? [],
    )
    expect(errors.answers).toEqual({ c1: 'errors.field.required', c2: 'errors.field.not_unique' })
  })

  it('ignores a field it does not know', () => {
    expect(
      respondErrorsFromServer({ outcome: 'errors.field.invalid_format', 'answers[9]': 'x' }, questions),
    ).toEqual({
      answers: {},
    })
  })
})

describe('repeatingCheckNames', () => {
  it('joins the names and is empty without a repeat', () => {
    expect(repeatingCheckNames({ repeating_checks: ['build', 'e2e'] })).toBe('build, e2e')
    expect(repeatingCheckNames({ repeating_checks: null })).toBe('')
    expect(repeatingCheckNames({})).toBe('')
    expect(repeatingCheckNames(undefined)).toBe('')
  })
})

describe('the reason of a cancel', () => {
  const request = { id: 'r1', kind: 'approval' as const, outcomes: ['approve', 'reject'] }

  it('goes with the answer only when one is chosen', () => {
    const input = { request, outcome: 'reject', comment: 'No.', answers: {}, decideAll: false }
    expect(buildRespond({ ...input, cancelReason: 'duplicate' }).cancel_reason).toBe('duplicate')
    expect(buildRespond({ ...input, cancelReason: '' })).not.toHaveProperty('cancel_reason')
  })
})

const bundled: Schemas['Question'][] = [
  { id: 'q1', title: 'Why', body: 'Why?', recommended: 'Because' },
  {
    id: 'q2',
    title: 'Paging',
    body: 'Which?',
    kind: 'single',
    options: [{ label: 'Cursor' }, { label: 'Offset' }],
  },
  { id: 'q3', title: 'Parts', body: 'Which?', kind: 'multiple', options: [{ label: 'A' }, { label: 'B' }] },
]
describe('validateAnswers', () => {
  it('needs an answer for every question', () => {
    expect(validateAnswers(bundled, {})).toEqual({
      q1: 'errors.field.required',
      q2: 'respond.choose',
      q3: 'respond.choose',
    })
  })

  it('accepts answers and decided questions', () => {
    expect(
      validateAnswers(bundled, {
        q1: { text: ' Because ', selected: [] },
        q2: { text: '', selected: [], decide: true },
        q3: { text: '', selected: ['B'] },
      }),
    ).toEqual({})
  })

  it('asks for nothing when all open questions are decided', () => {
    expect(validateAnswers(bundled, {}, true)).toEqual({})
  })
})
