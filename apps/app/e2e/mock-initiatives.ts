// SPDX-License-Identifier: Elastic-2.0

// The part of the mock API for initiatives. It keeps the initiatives in memory, checks the state
// and the version like the server does, and records the bodies it received, so that a test can
// read what the app sent.
import type { components } from '@windkraft/api-client'
import type { Answer } from './mock-admin.ts'

type Schemas = components['schemas']

const id = (n: number) => `0192f0a0-0000-7000-8000-${String(n).padStart(12, '0')}`

/** The ID of initiative number `n`. */
export const initiativeId = (n: number) => id(300 + n)

const problem = (
  status: number,
  code: Schemas['ErrorCode'],
  errors?: Schemas['FieldError'][],
  detail?: string,
): Answer => ({
  status,
  body: {
    type: 'about:blank',
    title: code,
    status,
    code,
    ...(detail ? { detail } : {}),
    ...(errors ? { errors } : {}),
  } satisfies Schemas['Problem'],
})

const hash = (version: number) => String(version).repeat(64).slice(0, 64)

const concept = (version: number, text: string): Schemas['ConceptVersion'] => ({
  version,
  sha256: hash(version),
  concept: text,
  acceptance_criteria: ['Customers can choose "Pay by invoice"', 'An invoice is sent by e-mail'],
  out_of_scope: ['Refunds'],
  cost_frame: { text: 'About two days of agent work.', max_cost_micros: 5_000_000 },
  project_ids: [id(10)],
  created_at: '2026-12-20T10:00:00Z',
})

const summaryOf = (i: Schemas['Initiative']): Schemas['InitiativeSummary'] => ({
  id: i.id,
  number: i.number,
  title: i.title,
  state: i.state,
  current_version: i.concept?.version ?? null,
  approved_version: i.approval?.version ?? null,
  created_at: i.created_at,
  updated_at: i.updated_at,
  state_changed_at: i.state_changed_at,
})

const page = <T>(items: T[]) => ({ items, next_cursor: null })

function seed(): Schemas['Initiative'][] {
  const base = {
    created_by_user_id: id(1),
    created_at: '2026-12-20T09:00:00Z',
    updated_at: '2026-12-21T09:00:00Z',
    state_changed_at: '2026-12-21T09:00:00Z',
    working_state: '',
    messages: [],
    turns: [],
  }
  const round = (number: number, extra: Partial<Schemas['Round']>): Schemas['Round'] => ({
    number,
    questions: [],
    concept_version: null,
    change_request: null,
    answered_at: null,
    answered_by_user_id: null,
    created_at: '2026-12-20T09:30:00Z',
    ...extra,
  })
  const v1 = concept(1, 'Customers pay by invoice. The shop creates the invoice with the billing service.')
  return [
    {
      ...base,
      id: initiativeId(1),
      number: 1,
      title: 'Pay by invoice',
      idea: 'Let customers pay by invoice.',
      state: 'asking',
      current_version: null,
      approved_version: null,
      concept: null,
      approval: null,
      rounds: [
        round(1, {
          questions: [
            {
              id: 'q1',
              title: 'Which customers',
              body: 'Who may pay by invoice?',
              kind: 'single',
              options: [{ label: 'All customers' }, { label: 'Business customers' }],
              recommended_options: ['Business customers'],
            },
            { id: 'q2', title: 'Due date', body: 'How many days to pay?', recommended: '14 days' },
          ],
        }),
      ],
    },
    {
      ...base,
      id: initiativeId(2),
      number: 2,
      title: 'Export orders',
      idea: 'Export orders as CSV.',
      state: 'concept_ready',
      current_version: 1,
      approved_version: null,
      concept: v1,
      approval: null,
      rounds: [
        round(1, {
          questions: [
            { id: 'q1', title: 'Format', body: 'Which format?', answer: 'CSV with a header' },
            { id: 'q2', title: 'Delivery', body: 'How is it delivered?', decide_yourself: true },
          ],
          answered_at: '2026-12-20T10:00:00Z',
          answered_by_user_id: id(1),
        }),
        round(2, { concept_version: 1 }),
      ],
    },
    {
      ...base,
      id: initiativeId(3),
      number: 3,
      title: 'Dark mode',
      idea: 'Add a dark mode.',
      state: 'building',
      current_version: 1,
      approved_version: 1,
      concept: v1,
      approval: {
        version: 1,
        sha256: hash(1),
        approved_by_user_id: id(1),
        approved_at: '2026-12-21T08:00:00Z',
      },
      rounds: [round(1, { concept_version: 1 })],
    },
  ]
}

/** The initiative that the seed of the tasks points at. */
export const buildingInitiative = initiativeId(3)

export function createInitiatives() {
  let initiatives = seed()
  let requests: { path: string; body: unknown }[] = []
  let next = 4

  const find = (value: string) => initiatives.find((i) => i.id === value)

  function touch(i: Schemas['Initiative'], state: Schemas['InitiativeState']) {
    i.state = state
    i.updated_at = new Date().toISOString()
    i.state_changed_at = i.updated_at
  }

  return {
    reset() {
      initiatives = seed()
      requests = []
      next = 4
    },
    /** What the app sent, in order. */
    requests: () => requests,
    /** The agent saves concept version 2: the open view is out of date. */
    newVersion(value: string) {
      const i = find(value)
      if (!i) return
      const version = (i.concept?.version ?? 0) + 1
      i.concept = concept(version, `Version ${version} of the concept.`)
      i.current_version = version
      i.rounds.push({
        number: i.rounds.length + 1,
        questions: [],
        concept_version: version,
        change_request: null,
        answered_at: null,
        answered_by_user_id: null,
        created_at: new Date().toISOString(),
      })
      touch(i, 'concept_ready')
    },
    route(
      method: string,
      path: string,
      input: Record<string, unknown>,
      query: URLSearchParams,
    ): Answer | null {
      if (path === '/v1/initiatives' && method === 'GET') {
        const wanted = query.getAll('state')
        const items = initiatives
          .filter((i) => wanted.length === 0 || wanted.includes(i.state))
          .map(summaryOf)
        return { status: 200, body: page(items) }
      }
      if (path === '/v1/initiatives' && method === 'POST') {
        requests.push({ path, body: input })
        const errors: Schemas['FieldError'][] = []
        if (!input.title) errors.push({ field: 'title', code: 'required' })
        if (!input.idea) errors.push({ field: 'idea', code: 'required' })
        if (errors.length > 0) return problem(422, 'validation_failed', errors)
        const now = new Date().toISOString()
        const created: Schemas['Initiative'] = {
          id: initiativeId(next),
          number: next,
          title: String(input.title),
          idea: String(input.idea),
          state: 'asking',
          current_version: null,
          approved_version: null,
          created_by_user_id: id(1),
          created_at: now,
          updated_at: now,
          state_changed_at: now,
          concept: null,
          approval: null,
          rounds: [],
          working_state: '',
          messages: [],
          turns: [],
        }
        next += 1
        initiatives.unshift(created)
        return { status: 201, body: created }
      }
      const match = /^\/v1\/initiatives\/([^/]+)(?:\/([a-z-]+))?$/.exec(path)
      if (!match) return null
      const i = find(match[1] ?? '')
      if (!i) return problem(404, 'not_found')
      const action = match[2]
      if (!action && method === 'GET') return { status: 200, body: i }
      if (method !== 'POST') return null
      requests.push({ path: `${action}`, body: input })
      const now = new Date().toISOString()
      switch (action) {
        case 'answers': {
          const open = i.rounds.at(-1)
          if (i.state !== 'asking' || !open || open.number !== input.round || open.answered_at) {
            return problem(409, 'conflict')
          }
          const answers = (input.answers ?? []) as Schemas['Answer'][]
          const missing: Schemas['FieldError'][] = []
          for (const question of open.questions) {
            const given = answers.find((a) => a.question_id === question.id)
            if (given?.decide_yourself || (!given && input.decide_all_open)) continue
            if (!(given?.answer || given?.selected?.length)) {
              missing.push({ field: `answers.${question.id}`, code: 'required' })
            }
          }
          if (missing.length > 0) return problem(422, 'validation_failed', missing)
          for (const question of open.questions) {
            const given = answers.find((a) => a.question_id === question.id)
            if (given?.decide_yourself || !given) question.decide_yourself = true
            else {
              question.answer = given.answer ?? null
              question.selected = given.selected ?? null
            }
          }
          open.answered_at = now
          open.answered_by_user_id = id(1)
          i.updated_at = now
          return { status: 200, body: i }
        }
        case 'approve': {
          if (i.state !== 'concept_ready' || !i.concept) return problem(409, 'invalid_state')
          if (input.version !== i.concept.version || input.sha256 !== i.concept.sha256) {
            return problem(409, 'conflict')
          }
          i.approval = {
            version: i.concept.version,
            sha256: i.concept.sha256,
            approved_by_user_id: id(1),
            approved_at: now,
          }
          i.approved_version = i.concept.version
          touch(i, 'approved')
          return { status: 200, body: i }
        }
        case 'request-changes': {
          if (i.state !== 'concept_ready' || !i.concept) return problem(409, 'invalid_state')
          if (input.version !== i.concept.version) return problem(409, 'conflict')
          if (!input.comment)
            return problem(422, 'validation_failed', [{ field: 'comment', code: 'required' }])
          const last = i.rounds.at(-1)
          if (last) last.change_request = String(input.comment)
          touch(i, 'asking')
          return { status: 200, body: i }
        }
        case 'cancel':
          if (['live', 'failed', 'canceled'].includes(i.state)) return problem(409, 'invalid_state')
          touch(i, 'canceled')
          return { status: 200, body: i }
      }
      return null
    },
  }
}
