// SPDX-License-Identifier: Elastic-2.0

// The usage reviews of the mock API: one finished review with two wastes, one of which has a task, and the
// reviews a test asks for, which stay waiting.
import type { components } from '@windkraft/api-client'

import { problem } from './mock-problem.ts'

type Schemas = components['schemas']

const id = (n: number) => `0192f0a0-0000-7000-8000-${String(n).padStart(12, '0')}`
export const reviewId = id(9001)
export const longName = `Accounts_${'unbroken'.repeat(16)}`

const row = (rowId: string, extra: Partial<Schemas['UsageReviewRow']> = {}): Schemas['UsageReviewRow'] => ({
  id: rowId,
  runs: 4,
  total_tokens: 120000,
  cost_usd: 1.5,
  ...extra,
})

function seed(): Schemas['UsageReview'] {
  const signal = row('failed:timeout', {
    share: 0.25,
    top_tasks: [{ task_id: id(101), task_number: 1, name: longName, tokens: 90000 }],
  })
  const step = row('step:build', { name: 'Build', tasks: 2, tokens_per_task: 60000 })
  const totals = row('totals', { runs: 16, total_tokens: 480000, cost_usd: 6, runs_without_usage: 2 })
  const usage = {
    runs: 1,
    runs_without_usage: 0,
    requests: 3,
    costed_requests: 3,
    input_tokens: 2000,
    output_tokens: 500,
    cache_read_tokens: 0,
    cache_creation_tokens: 0,
    cost_usd: 0.02,
  }
  return {
    id: reviewId,
    state: 'done',
    from: '2026-12-07T06:00:00Z',
    to: '2026-12-14T06:00:00Z',
    scheduled_for: '2026-12-14T06:00:00Z',
    requested_by: null,
    comment: 'Two wastes stand out.',
    session_id: id(9100),
    failure_detail: null,
    created_at: '2026-12-14T06:00:00Z',
    finished_at: '2026-12-14T06:05:00Z',
    usage,
    numbers: {
      from: '2026-12-07T06:00:00Z',
      to: '2026-12-14T06:00:00Z',
      totals,
      accounts: [row('account:personal', { name: 'personal' })],
      steps: [step],
      projects: [],
      tasks: [],
      signals: [signal],
      counts: [],
      missing_signals: 3,
      person_wait: {
        seconds: 5430,
        done_tasks: 4,
        unknown_tasks: 1,
        tasks: [
          { task_id: id(101), task_number: 1, name: longName.slice(0, 80), seconds: 5400 },
          { task_id: id(102), task_number: 2, name: 'Use a smaller model', seconds: 30 },
        ],
      },
    },
    findings: [
      {
        number: 1,
        refs: [signal],
        title: `Runs end at the time limit ${longName}`,
        cause: 'The step runs the whole test suite.',
        proposal: { kind: 'skill_rule', title: 'Run only the changed tests', text: 'Say it in the skill.' },
        task: null,
      },
      {
        number: 2,
        refs: [step],
        title: 'The build step is large',
        cause: 'It reads the whole repository.',
        proposal: { kind: 'model', title: 'Use a smaller model', text: 'Try it for one week.' },
        task: { id: id(102), number: 2, title: 'Use a smaller model', state: 'backlog' },
      },
    ],
  }
}

interface Answer {
  status: number
  body?: unknown
}

export function createMockReviews() {
  let reviews: Schemas['UsageReview'][] = [seed()]

  function reset() {
    reviews = [seed()]
  }

  function route(method: string, path: string, input: Record<string, unknown>): Answer | null {
    if (path === '/v1/usage/reviews' && method === 'GET') {
      // The list leaves the numbers out, as the server does.
      return {
        status: 200,
        body: { items: reviews.map(({ numbers: _numbers, ...rest }) => rest), next_cursor: null },
      }
    }
    if (path === '/v1/usage/reviews' && method === 'POST') {
      if (reviews.some((r) => r.state === 'waiting' || r.state === 'running'))
        return problem(409, 'conflict', 'A usage review waits or runs')
      const { numbers: _numbers, ...rest } = seed()
      const review: Schemas['UsageReview'] = {
        ...rest,
        id: id(9002),
        state: 'waiting',
        from: String(input.from),
        to: String(input.to),
        scheduled_for: null,
        requested_by: 'octocat',
        comment: null,
        session_id: null,
        finished_at: null,
        usage: { ...rest.usage, runs: 0, requests: 0, costed_requests: 0, cost_usd: 0 },
        findings: [],
      }
      reviews = [review, ...reviews]
      return { status: 201, body: review }
    }
    const one = /^\/v1\/usage\/reviews\/([^/]+)$/.exec(path)
    if (one && method === 'GET') {
      const review = reviews.find((r) => r.id === one[1])
      return review ? { status: 200, body: review } : problem(404, 'not_found')
    }
    const make = /^\/v1\/usage\/reviews\/([^/]+)\/findings\/(\d+)\/task$/.exec(path)
    if (make && method === 'POST') {
      const finding = reviews
        .find((r) => r.id === make[1])
        ?.findings.find((f) => f.number === Number(make[2]))
      if (!finding) return problem(404, 'not_found')
      if (finding.task) return problem(409, 'conflict', 'A task was made of this finding already')
      finding.task = { id: id(103), number: 3, title: String(input.title), state: 'new' }
      return { status: 201, body: finding.task }
    }
    return null
  }

  return { route, reset }
}
