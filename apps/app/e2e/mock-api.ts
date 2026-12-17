// A tiny stand-in for the windkraft API, for the browser tests. It answers the
// calls of the web app with fixed data. It is not a server: it keeps no state
// except the cookie of the sign-in.
import { createServer } from 'node:http'
import type { IncomingMessage, ServerResponse } from 'node:http'

const port = Number(process.env.E2E_API_PORT ?? 8787)
const appOrigin = process.env.E2E_APP_ORIGIN ?? 'http://127.0.0.1:4173'
const cookieName = 'mock_session'

const user = {
  id: '0192f0a0-0000-7000-8000-000000000001',
  github_login: 'octocat',
  name: 'Mona Lisa',
  avatar_url: 'data:image/gif;base64,R0lGODlhAQABAAAAACw=',
}
const project = {
  id: '0192f0a0-0000-7000-8000-000000000010',
  name: 'shop-api',
  repository_url: 'git@github.com:example/shop-api.git',
  default_branch: 'main',
  workflow_id: '0192f0a0-0000-7000-8000-000000000020',
  runner_ids: [],
  archived: false,
  created_at: '2026-12-01T10:00:00Z',
  updated_at: '2026-12-01T10:00:00Z',
}
const workflow = {
  id: project.workflow_id,
  name: 'Default',
  version: 1,
  steps: [
    {
      key: 'plan',
      name: 'Plan',
      type: 'agent',
      agent: { agent_profile: 'claude-sonnet', prompt: 'Plan it.' },
      outcomes: [{ key: 'done', to: 'next' }],
    },
    {
      key: 'approval',
      name: 'Plan approval',
      type: 'human',
      human: { kind: 'approval' },
      outcomes: [{ key: 'approve', to: 'next' }],
    },
  ],
  created_at: '2026-12-01T10:00:00Z',
  updated_at: '2026-12-01T10:00:00Z',
}
function task(n: number, title: string, state: string, extra: Record<string, unknown> = {}) {
  return {
    id: `0192f0a0-0000-7000-8000-0000000001${String(n).padStart(2, '0')}`,
    number: n,
    project_id: project.id,
    title,
    priority: 'normal',
    state,
    step_key: null,
    step_status: null,
    current_run_id: null,
    attention_reason: null,
    runner_id: null,
    created_by: 'user',
    updated_at: '2026-12-17T09:00:00Z',
    ...extra,
  }
}
const tasks = [
  task(1, 'Add cursor pagination', 'active', {
    step_key: 'plan',
    step_status: 'running',
    suggestion_target: 'skill',
  }),
  task(2, 'Fix login redirect', 'needs_attention', { attention_reason: 'run_failed' }),
]
const fullTask = (summary: ReturnType<typeof task>) => ({
  ...summary,
  description: 'The order list needs a cursor.',
  actions: ['cancel'],
  created_at: '2026-12-16T09:00:00Z',
})
const page = (items: unknown[], extra: Record<string, unknown> = {}) => ({
  items,
  next_cursor: null,
  ...extra,
})

function problem(status: number, code: string, title: string) {
  return { status, body: { type: 'about:blank', title, status, code }, problem: true }
}

type Answer = { status: number; body?: unknown; problem?: boolean }

function route(method: string, path: string, url: URL, signedIn: boolean): Answer | null {
  if (path === '/api/v1/auth/logout' && method === 'POST') return { status: 204 }
  if (!signedIn) return problem(401, 'unauthenticated', 'Sign in first')
  const task = /^\/api\/v1\/tasks\/([^/]+)$/.exec(path)
  const comments = /^\/api\/v1\/tasks\/([^/]+)\/comments$/.exec(path)
  const state = url.searchParams.get('state')
  switch (path) {
    case '/api/v1/me':
      return { status: 200, body: user }
    case '/api/v1/inbox':
      return {
        status: 200,
        body: page(
          [
            {
              task: tasks[1],
              project_name: project.name,
              reason: 'needs_attention',
              waiting_since: '2026-12-17T08:00:00Z',
            },
          ],
          { total: 1 },
        ),
      }
    case '/api/v1/tasks':
      return { status: 200, body: page(state ? tasks.filter((t) => t.state === state) : tasks) }
    case '/api/v1/projects':
      return { status: 200, body: page([project]) }
    case '/api/v1/workflows':
      return { status: 200, body: page([workflow]) }
    case '/api/v1/runners':
      return {
        status: 200,
        body: page([
          {
            id: '0192f0a0-0000-7000-8000-000000000030',
            name: 'workstation',
            account: 'personal',
            enabled: true,
            connected: true,
            last_seen_at: '2026-12-17T09:00:00Z',
            capacity: [],
            problems: [],
            created_at: '2026-12-01T10:00:00Z',
            updated_at: '2026-12-01T10:00:00Z',
          },
        ]),
      }
    case '/api/v1/sessions':
      return { status: 200, body: page([]) }
    case '/api/v1/scheduler':
      return { status: 200, body: { paused: false, agent_types: [], limit_pauses: [], waiting: 0 } }
    case `/api/v1/projects/${project.id}/board`:
      return {
        status: 200,
        body: {
          project_id: project.id,
          workflow_id: workflow.id,
          columns: [
            { kind: 'state', key: 'new', name: null, step_type: null, count: 0, tasks: [] },
            { kind: 'step', key: 'plan', name: 'Plan', step_type: 'agent', count: 1, tasks: [tasks[0]] },
            {
              kind: 'state',
              key: 'needs_attention',
              name: null,
              step_type: null,
              count: 1,
              tasks: [tasks[1]],
            },
          ],
        },
      }
  }
  if (comments) return { status: 200, body: page([]) }
  if (task) {
    const found = tasks.find((t) => t.id === task[1])
    return found ? { status: 200, body: fullTask(found) } : problem(404, 'not_found', 'No such task')
  }
  return problem(404, 'not_found', 'No such route')
}

function handle(request: IncomingMessage, response: ServerResponse) {
  const url = new URL(request.url ?? '/', `http://127.0.0.1:${port}`)
  const method = request.method ?? 'GET'
  const signedIn = (request.headers.cookie ?? '').split(/;\s*/).includes(`${cookieName}=1`)
  response.setHeader('Access-Control-Allow-Origin', appOrigin)
  response.setHeader('Access-Control-Allow-Credentials', 'true')
  response.setHeader('Access-Control-Allow-Headers', 'content-type')
  response.setHeader('Access-Control-Allow-Methods', 'GET, POST, PUT, PATCH, DELETE')
  response.setHeader('Vary', 'Origin')

  if (method === 'OPTIONS') {
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/health') {
    response.writeHead(200, { 'Content-Type': 'text/plain' }).end('ok')
    return
  }
  if (url.pathname === '/api/v1/auth/github/login') {
    // The real server goes to GitHub and back. The stand-in signs in at once.
    const back = url.searchParams.get('return_to') ?? '/'
    response.writeHead(302, {
      Location: `${appOrigin}${back}`,
      'Set-Cookie': `${cookieName}=1; Path=/; SameSite=Lax`,
    })
    response.end()
    return
  }
  if (url.pathname === '/api/v1/events') {
    if (!signedIn) {
      const answer = problem(401, 'unauthenticated', 'Sign in first')
      response.writeHead(401, { 'Content-Type': 'application/problem+json' }).end(JSON.stringify(answer.body))
      return
    }
    response.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' })
    response.write(': connected\n\n')
    return
  }
  const answer = route(method, url.pathname, url, signedIn)
  if (!answer) {
    response.writeHead(404).end()
    return
  }
  if (url.pathname === '/api/v1/auth/logout') {
    response.setHeader('Set-Cookie', `${cookieName}=; Path=/; Max-Age=0`)
  }
  response.writeHead(answer.status, {
    'Content-Type': answer.problem ? 'application/problem+json' : 'application/json',
  })
  response.end(answer.body === undefined ? undefined : JSON.stringify(answer.body))
}

createServer(handle).listen(port, '127.0.0.1', () => {
  console.log(`Mock API on http://127.0.0.1:${port}`)
})
