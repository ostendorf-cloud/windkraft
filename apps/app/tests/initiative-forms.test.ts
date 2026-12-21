// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import {
  buildInitiativeCreate,
  groupInitiativeTasks,
  isFinalState,
  openQuestionRound,
  showsProgress,
  validateChangeRequest,
  validateInitiativeForm,
} from '../app/utils/initiative-forms'
import { buildAnswerRound, validateAnswers } from '../app/utils/task-forms'

const questions: Schemas['InitiativeQuestion'][] = [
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
const round = { number: 2, questions }

describe('validateAnswers', () => {
  it('needs an answer for every question', () => {
    expect(validateAnswers(questions, {})).toEqual({
      q1: 'errors.field.required',
      q2: 'respond.choose',
      q3: 'respond.choose',
    })
  })

  it('accepts answers and decided questions', () => {
    expect(
      validateAnswers(questions, {
        q1: { text: ' Because ', selected: [] },
        q2: { text: '', selected: [], decide: true },
        q3: { text: '', selected: ['B'] },
      }),
    ).toEqual({})
  })

  it('asks for nothing when all open questions are decided', () => {
    expect(validateAnswers(questions, {}, true)).toEqual({})
  })
})

describe('buildAnswerRound', () => {
  it('names the round and keeps the order of the options', () => {
    expect(
      buildAnswerRound(
        round,
        {
          q1: { text: ' Because ', selected: [] },
          q2: { text: '', selected: [], decide: true },
          q3: { text: 'note', selected: ['B', 'A'] },
        },
        false,
      ),
    ).toEqual({
      round: 2,
      answers: [
        { question_id: 'q1', answer: 'Because' },
        { question_id: 'q2', decide_yourself: true },
        { question_id: 'q3', selected: ['A', 'B'], answer: 'note' },
      ],
    })
  })

  it('sets decide_all_open and skips what is not answered', () => {
    expect(buildAnswerRound(round, { q1: { text: 'Because', selected: [] } }, true)).toEqual({
      round: 2,
      answers: [{ question_id: 'q1', answer: 'Because' }],
      decide_all_open: true,
    })
  })
})

describe('initiative form', () => {
  it('needs a title and an idea', () => {
    expect(validateInitiativeForm({ title: ' ', idea: '' })).toEqual({
      title: 'errors.field.required',
      idea: 'errors.field.required',
    })
    expect(validateInitiativeForm({ title: 'a'.repeat(201), idea: 'x' })).toEqual({
      title: 'errors.field.too_long',
    })
    expect(buildInitiativeCreate({ title: ' T ', idea: ' I ' })).toEqual({ title: 'T', idea: 'I' })
  })

  it('needs a comment to request changes', () => {
    expect(validateChangeRequest('  ')).toBe('errors.field.required')
    expect(validateChangeRequest('Leave out refunds')).toBeNull()
  })
})

describe('states', () => {
  it('knows the final states and the states with progress', () => {
    expect(isFinalState('live')).toBe(true)
    expect(isFinalState('asking')).toBe(false)
    expect(showsProgress('building')).toBe(true)
    expect(showsProgress('concept_ready')).toBe(false)
  })

  it('finds the round that waits for an answer', () => {
    const base = {
      number: 1,
      concept_version: null,
      change_request: null,
      answered_by_user_id: null,
      created_at: 'x',
    }
    const open = { ...base, questions, answered_at: null }
    const answered = { ...base, questions, answered_at: '2026-12-21T10:00:00Z' }
    const concept = { ...base, number: 2, questions: [], concept_version: 1, answered_at: null }
    expect(openQuestionRound({ rounds: [open] })).toBe(open)
    expect(openQuestionRound({ rounds: [answered] })).toBeNull()
    expect(openQuestionRound({ rounds: [answered, concept] })).toBeNull()
    expect(openQuestionRound({ rounds: [] })).toBeNull()
  })
})

describe('groupInitiativeTasks', () => {
  const task = (number: number, state: Schemas['TaskState']) => ({ number, state }) as Schemas['TaskSummary']

  it('groups done, waiting and running and drops canceled tasks', () => {
    const groups = groupInitiativeTasks([
      task(1, 'done'),
      task(2, 'active'),
      task(3, 'new'),
      task(4, 'backlog'),
      task(5, 'needs_attention'),
      task(6, 'canceled'),
      task(7, 'done'),
    ])
    expect(groups.done.map((t) => t.number)).toEqual([1, 7])
    expect(groups.running.map((t) => t.number)).toEqual([2])
    expect(groups.waiting.map((t) => t.number)).toEqual([3, 4, 5])
  })

  it('counts an active task that is queued or waits for a person as waiting', () => {
    const active = (number: number, step_status: Schemas['StepStatus'] | null) =>
      ({ number, state: 'active', step_status }) as Schemas['TaskSummary']
    const groups = groupInitiativeTasks([
      active(1, 'running'),
      active(2, 'checking'),
      active(3, 'waiting'),
      active(4, 'waiting_for_person'),
      active(5, null),
    ])
    expect(groups.running.map((t) => t.number)).toEqual([1, 2, 5])
    expect(groups.waiting.map((t) => t.number)).toEqual([3, 4])
  })

  it('is empty without tasks', () => {
    expect(groupInitiativeTasks([])).toEqual({ done: [], waiting: [], running: [] })
  })
})
