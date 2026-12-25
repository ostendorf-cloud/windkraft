// SPDX-License-Identifier: Elastic-2.0

// The decision records of the mock API. After a reset no repository was read. `fill` reads the
// repository of the project with some records, `readEmpty` reads it and finds nothing.
import type { components } from '@windkraft/api-client'

type Schemas = components['schemas']

/** A title without a break, for the layout at phone width. */
export const longDecisionTitle = 'Unbroken'.repeat(30)

export const decisionId = (n: number) => `0192f0a0-0000-7000-8000-${String(900 + n).padStart(12, '0')}`

/** The records of one page, small so that the tests reach a second one. */
const pageSize = 3

const commit = '0123456789012345678901234567890123456789'

function record(
  n: number,
  title: string,
  extra: Partial<Schemas['DecisionDetail']> = {},
): Schemas['DecisionDetail'] {
  const repository = extra.scope === 'global' ? 'example/team-rules' : 'example/shop-api'
  const path = `decisions/${String(n).padStart(4, '0')}-record.md`
  return {
    id: decisionId(n),
    number: n,
    title,
    status: 'accepted',
    scope: 'project',
    date: '2026-03-02',
    superseded_by: null,
    retired_to: null,
    summary: `Why record ${n} exists.`,
    repository_url: `git@github.com:${repository}.git`,
    path,
    url: `https://github.com/${repository}/blob/${commit}/${path}`,
    body: `# ${title}\n\n## Context\n\nWhy record ${n} exists.\n`,
    ...extra,
  }
}

export function createDecisions() {
  let records: Schemas['DecisionDetail'][] = []
  let concept: Schemas['ProjectConcept']

  function reset() {
    records = []
    concept = { concept: null, commit: null, indexed_at: null, skipped: null }
  }
  reset()

  function readEmpty() {
    concept = { concept: null, commit, indexed_at: '2026-12-17T09:00:00Z', skipped: [] }
  }

  function fill() {
    records = [
      record(1, 'Sign every commit', { scope: 'global' }),
      record(2, 'Store sessions in PostgreSQL', {
        body: '# Store sessions\n\n<img src="x" onerror="alert(1)">\n\n[click](javascript:alert(1))\n',
      }),
      record(3, longDecisionTitle, { status: 'proposed', date: null, summary: longDecisionTitle }),
      record(4, 'Keep sessions in memory', { status: 'superseded', superseded_by: '0002' }),
      record(5, 'Build the images here', { status: 'retired', retired_to: 'example/team-rules 0009' }),
    ]
    concept = {
      concept: '# Shop\n\nSells mugs.\n',
      commit,
      indexed_at: '2026-12-17T09:00:00Z',
      skipped: [
        { path: 'decisions/0006-no-front-matter.md', reason: 'no_front_matter' },
        { path: 'decisions/0007-status.md', reason: 'unknown_status' },
        { path: 'decisions/0008-large.md', reason: 'too_large' },
        { path: 'decisions/0009-many.md', reason: 'over_limit' },
      ],
    }
  }

  function route(path: string, query: URLSearchParams, projectId: string) {
    const notFound = { status: 404, body: { code: 'not_found', title: 'not_found', status: 404 } }
    if (path === '/v1/decisions') {
      const scope = query.get('scope')
      const status = query.get('status')?.split(',') ?? []
      const q = query.get('q')?.toLowerCase()
      const matches = records
        .filter((r) => !scope || r.scope === scope)
        .filter((r) => status.length === 0 || status.includes(r.status))
        .filter((r) => !q || `${r.title} ${r.body}`.toLowerCase().includes(q))
        // Another project has the global records only.
        .filter(
          (r) => !query.get('project_id') || query.get('project_id') === projectId || r.scope === 'global',
        )
      const from = Number(query.get('cursor') ?? 0)
      const to = q ? matches.length : from + pageSize
      const items = matches.slice(from, to).map(({ body: _body, ...rest }) => rest)
      return { status: 200, body: { items, next_cursor: to < matches.length ? String(to) : null } }
    }
    const one = /^\/v1\/decisions\/([^/]+)$/.exec(path)
    if (one) {
      const found = records.find((r) => r.id === one[1])
      return found ? { status: 200, body: found } : notFound
    }
    const own = /^\/v1\/projects\/([^/]+)\/concept$/.exec(path)
    if (own) {
      const none: Schemas['ProjectConcept'] = {
        concept: null,
        commit: null,
        indexed_at: null,
        skipped: null,
      }
      return { status: 200, body: own[1] === projectId ? concept : none }
    }
    return null
  }

  return { reset, fill, readEmpty, route }
}
