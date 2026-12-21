// SPDX-License-Identifier: Elastic-2.0

// A tiny stand-in for the windkraft API, for the browser tests. It answers the calls of the
// web app with fixed data and keeps the tasks in memory. It is not a server. `POST /__mock/reset`
// puts the data back. `POST /__mock/new-request/<task id>` gives the task a new pending request,
// so that a test can provoke a conflict.
import { createServer } from 'node:http'
import type { IncomingMessage, ServerResponse } from 'node:http'
import type { components } from '@windkraft/api-client'
import { createAdmin } from './mock-admin.ts'
import { buildingInitiative, createInitiatives } from './mock-initiatives.ts'
import { createSessions, ids as sessionIds } from './mock-sessions.ts'

type Schemas = components['schemas']

function required(name: string): string {
  const value = process.env[name]
  if (!value) throw new Error(`${name} is not set: the browser suite picks it (see e2e/ports.ts)`)
  return value
}

const port = Number(required('E2E_API_PORT'))
const appOrigin = required('E2E_APP_ORIGIN')
const cookieName = 'mock_session'

const id = (n: number) => `0192f0a0-0000-7000-8000-${String(n).padStart(12, '0')}`

const user = {
  id: id(1),
  github_login: 'octocat',
  name: 'Mona Lisa',
  avatar_url: 'data:image/gif;base64,R0lGODlhAQABAAAAACw=',
} satisfies Schemas['User']

const project = {
  id: id(10),
  name: 'shop-api',
  repository_url: 'git@github.com:example/shop-api.git',
  default_branch: 'main',
  workflow_id: id(20),
  runner_ids: [],
  archived: false,
  // A task of this project starts at the second level: the form has to preset it.
  default_ask_level: 'owner_decisions',
  private: false,
  created_at: '2026-12-01T10:00:00Z',
  updated_at: '2026-12-01T10:00:00Z',
} satisfies Schemas['Project']

const workflow = {
  id: id(20),
  name: 'Default',
  version: 1,
  steps: [
    {
      key: 'plan',
      name: 'Plan',
      type: 'agent',
      skip_for_user_tasks: false,
      agent: {
        agent_profile: 'claude-sonnet',
        skills: ['windkraft-plan'],
        result_schema: 'work',
        instruction: 'Plan it.',
        timeout_seconds: 3600,
        read_other_repositories: false,
      },
      outcomes: [{ key: 'done', to: 'next' }],
    },
    {
      key: 'plan_approval',
      name: 'Plan approval',
      type: 'human',
      skip_for_user_tasks: false,
      human: { kind: 'approval', skip_without_questions: false },
      outcomes: [
        { key: 'approve', to: 'next' },
        { key: 'reject', to: 'plan' },
      ],
    },
    {
      key: 'implement',
      name: 'Implement',
      type: 'agent',
      skip_for_user_tasks: false,
      agent: {
        agent_profile: 'claude-sonnet',
        skills: ['windkraft-implement'],
        result_schema: 'work',
        timeout_seconds: 3600,
        read_other_repositories: false,
      },
      outcomes: [{ key: 'done', to: 'next' }],
    },
  ],
  created_at: '2026-12-01T10:00:00Z',
  updated_at: '2026-12-01T10:00:00Z',
} satisfies Schemas['Workflow']

const runner = {
  id: id(30),
  name: 'workstation',
  account: 'personal',
  enabled: true,
  read_access: true,
  connected: true,
  last_seen_at: '2026-12-17T09:00:00Z',
  capacity: [
    {
      agent_type: 'claude',
      slots: 2,
      account: 'personal',
      sign_in: {
        state: 'signed_in',
        kind: 'subscription',
        ends_at: '2027-03-01T00:00:00Z',
        reason: null,
        checked_at: '2026-12-17T09:00:00Z',
      },
    },
    {
      agent_type: 'codex',
      slots: 1,
      account: 'personal',
      sign_in: {
        state: 'signed_out',
        kind: null,
        ends_at: null,
        reason: 'not_signed_in',
        checked_at: '2026-12-17T09:00:00Z',
      },
    },
    {
      agent_type: 'antigravity',
      slots: 1,
      account: 'personal',
      sign_in: {
        state: 'signed_in',
        kind: 'api_key',
        ends_at: null,
        reason: null,
        checked_at: '2026-12-17T09:00:00Z',
      },
    },
  ],
  problems: [],
  metrics: {
    sampled_at: '2026-12-17T09:00:00Z',
    cpu_percent: 12.4,
    memory_used_bytes: 3.1 * 1024 ** 3,
    memory_total_bytes: 16 * 1024 ** 3,
    disk_used_bytes: 40 * 1024 ** 3,
    disk_total_bytes: 200 * 1024 ** 3,
    uptime_seconds: 3 * 86400 + 600,
  },
  created_at: '2026-12-01T10:00:00Z',
  updated_at: '2026-12-01T10:00:00Z',
} satisfies Schemas['Runner']

interface State {
  notifyOperator: boolean
  tasks: Schemas['Task'][]
  comments: Record<string, Schemas['Comment'][]>
  /** The ids of the finished tasks that a person marked as seen. */
  seen: Set<string>
  nextNumber: number
  nextId: number
}

function task(n: number, title: string, extra: Partial<Schemas['Task']>): Schemas['Task'] {
  return {
    id: id(100 + n),
    number: n,
    project_id: project.id,
    title,
    description: `The text of task ${n}.`,
    priority: 'normal',
    ask_level: 'everything',
    state: 'active',
    step_key: null,
    step_status: null,
    current_run_id: null,
    attention_reason: null,
    runner_id: null,
    created_by: 'user',
    initiative_id: null,
    actions: ['defer', 'cancel'],
    updated_at: '2026-12-17T09:00:00Z',
    created_at: '2026-12-16T09:00:00Z',
    ...extra,
  } satisfies Schemas['Task']
}

function fresh(): State {
  const tasks: Schemas['Task'][] = [
    task(1, 'Add cursor pagination', {
      description: 'The order list needs a cursor.\n\n- one\n- two\n\n<img src=x onerror=alert(1)>',
      step_key: 'implement',
      step_status: 'running',
      current_run_id: sessionIds.liveRun,
      suggestion_target: 'skill',
    }),
    task(2, 'Fix login redirect', {
      state: 'needs_attention',
      step_key: 'plan',
      attention_reason: 'run_failed',
      attention_detail: 'The agent exited with code 2.',
      actions: ['retry', 'move', 'rebind', 'defer', 'cancel', 'escalate'],
    }),
    task(3, 'Plan the export', {
      step_key: 'plan_approval',
      step_status: 'waiting_for_person',
      actions: ['respond', 'defer', 'cancel'],
      pending_request: {
        id: id(900),
        kind: 'approval',
        instruction: 'Read the plan and decide.',
        outcomes: ['approve', 'reject'],
      },
    }),
    task(4, 'Choose the pagination', {
      step_key: 'plan',
      step_status: 'waiting_for_person',
      actions: ['respond', 'defer', 'cancel'],
      pending_request: {
        id: id(901),
        kind: 'answers',
        instruction: 'Answer both questions.',
        outcomes: ['answered'],
        questions: [
          { id: 'q1', title: 'Pagination', body: 'Cursor or offset?', recommended: 'Cursor pagination.' },
          { id: 'q2', title: 'Page size', body: 'How many items per page?' },
          {
            id: 'q3',
            title: 'Export format',
            body: 'Which format does the export use?',
            kind: 'single',
            options: [
              { label: 'CSV', description: 'Opens in every spreadsheet.' },
              { label: 'JSON', description: 'Keeps the types.' },
            ],
            recommended_options: ['JSON'],
            recommended: 'The clients read JSON.',
          },
        ],
      },
    }),
    task(5, 'Unblock the build', {
      state: 'needs_attention',
      step_key: 'implement',
      attention_reason: 'agent_blocked',
      attention_detail:
        'The **tests** need a database that this machine does not have: postgres://user:password@database.internal.example.com:5432/windkraft_test?sslmode=disable&application_name=windkraft-agent',
      actions: ['retry', 'move', 'rebind', 'defer', 'cancel', 'escalate'],
    }),
    task(6, 'Ship the release', { state: 'done', actions: [] }),
    task(8, 'Update the changelog', { state: 'done', actions: [] }),
  ]
  // A system comment may carry a stable code. The app has a text for a known code and shows the body of
  // the server for an unknown one and for none.
  const system = (n: number, body: string, code?: string) => {
    const comment = {
      id: id(4000 + n),
      task_id: id(101),
      kind: 'system',
      body,
      created_at: `2026-12-17T09:${String(n).padStart(2, '0')}:00Z`,
    } satisfies Schemas['Comment']
    return code ? { ...comment, code } : comment
  }
  const comments = {
    [id(101)]: [
      system(1, 'The run stopped at a usage limit. It starts again after the pause.', 'usage_limit'),
      system(2, 'A note of a kind the app does not know.', 'a_future_code'),
      system(3, 'A note without a code.'),
      system(4, 'The agent exited with code 2.', 'run_repeated'),
      system(5, 'The step changed. The task entered it again.', 'step_changed'),
      system(
        6,
        'The result named new tasks or suggestions. A triage step cannot create work, so they were ignored.',
        'work_ignored',
      ),
      system(7, '#7: Split the importer', 'task_created'),
      system(8, 'skill: #8 in shop-api: Add a lint rule', 'suggestion_task'),
      system(9, 'A hint about naming.', 'suggestion_note'),
      system(10, 'The agent profile "claude-opus" does not exist.', 'needs_attention.step_missing'),
    ],
  }
  // Four tasks belong to the initiative that is being built: one runs, two wait (one on a
  // person), one is done.
  for (const n of [1, 2, 4, 6]) {
    const own = tasks.find((t) => t.number === n)
    if (own) own.initiative_id = buildingInitiative
  }
  return { tasks, comments, seen: new Set<string>(), nextNumber: 7, nextId: 5000, notifyOperator: false }
}

let state = fresh()

/** A test can switch to another person without a new sign-in. */
let otherUser = false

const sessions = createSessions({ cookieName })

const initiatives = createInitiatives()

const admin = createAdmin({
  project,
  workflow,
  runner,
  openTasks: () => state.tasks.some((t) => t.state !== 'done' && t.state !== 'canceled'),
})

// The open event streams. A test counts them and pushes an event to them.
const streams = new Set<ServerResponse>()

const summary = (t: Schemas['Task']): Schemas['TaskSummary'] => {
  const { description: _d, actions: _a, pending_request: _p, created_at: _c, ...short } = t
  return short
}
const page = <T>(items: T[], extra: Record<string, unknown> = {}) => ({ items, next_cursor: null, ...extra })
const waiting = () => state.tasks.filter((t) => t.pending_request || t.state === 'needs_attention')

function inbox(audience: string | null): Schemas['InboxList'] {
  const all = waiting().map((t) => ({
    audience: t.attention_audience ?? (t.pending_request ? 'owner' : 'operator'),
    task: summary(t),
    project_name: project.name,
    reason: t.pending_request ? 'human_step' : 'needs_attention',
    human_kind: t.pending_request?.kind ?? null,
    waiting_since: '2026-12-17T08:00:00Z',
  })) satisfies Schemas['InboxItem'][]
  const items = all.filter((item) => !audience || audience === 'all' || item.audience === audience)
  return { items, next_cursor: null, total: items.length }
}

// The finished tasks, the last one first. Task 8 finished after task 6.
function inboxDone(): Schemas['InboxDoneList'] {
  const doneAt = (t: Schemas['Task']) => (t.number === 8 ? '2026-12-19T09:00:00Z' : '2026-12-18T09:00:00Z')
  const items = state.tasks
    .filter((t) => t.state === 'done' && !state.seen.has(t.id))
    .sort((a, b) => doneAt(b).localeCompare(doneAt(a)))
    .map((t) => ({ task: summary(t), project_name: project.name, done_at: doneAt(t) }))
  return { items, next_cursor: null, total: items.length }
}

interface Answer {
  status: number
  body?: unknown
  /** The media type of a body that is not JSON. */
  type?: string
  headers?: Record<string, string>
}
const problem = (status: number, code: Schemas['ErrorCode'], errors?: Schemas['FieldError'][]): Answer => ({
  status,
  body: {
    type: 'about:blank',
    title: code,
    status,
    code,
    ...(errors ? { errors } : {}),
  } satisfies Schemas['Problem'],
})

const byNumber = (n: number) => state.tasks.find((t) => t.number === n) as Schemas['Task']

function findTask(taskId: string): Schemas['Task'] | undefined {
  return state.tasks.find((t) => t.id === taskId)
}

function respond(t: Schemas['Task'], input: Schemas['HumanResponse']): Answer {
  const request = t.pending_request
  if (!request || request.id !== input.request_id) return problem(409, 'conflict')
  const missing: Schemas['FieldError'][] = []
  if (input.outcome === 'reject' && !input.comment) missing.push({ field: 'comment', code: 'required' })
  if (request.kind === 'answers') {
    for (const question of request.questions ?? []) {
      const given = input.answers?.find((a) => a.question_id === question.id)
      if (given?.decide_yourself || (!given && input.decide_all_open)) continue
      const choice = question.kind === 'single' || question.kind === 'multiple'
      if (!(choice ? given?.selected?.length : given?.answer)) {
        missing.push({ field: `answers.${question.id}`, code: 'required' })
      }
    }
  }
  if (missing.length > 0) return problem(422, 'validation_failed', missing)
  t.pending_request = null
  t.step_status = 'running'
  t.actions = ['defer', 'cancel']
  t.updated_at = new Date().toISOString()
  const list = (state.comments[t.id] ??= [])
  list.push({
    id: id(state.nextId++),
    task_id: t.id,
    kind: 'response',
    user,
    step_key: t.step_key ?? null,
    step_name: workflow.steps.find((s) => s.key === t.step_key)?.name ?? null,
    outcome: input.outcome,
    body: input.comment ?? '',
    created_at: new Date().toISOString(),
  } satisfies Schemas['Comment'])
  return { status: 200, body: t }
}

function act(t: Schemas['Task'], action: string, input: Record<string, unknown>): Answer {
  if (!t.actions.includes(action as Schemas['TaskAction'])) return problem(409, 'invalid_state')
  t.updated_at = new Date().toISOString()
  switch (action) {
    case 'escalate':
      t.attention_audience = 'owner'
      t.escalation_reason = String(input.reason)
      t.actions = t.actions.filter((a) => a !== 'escalate')
      break
    case 'cancel':
      t.state = 'canceled'
      t.actions = []
      t.pending_request = null
      break
    case 'defer':
      t.state = 'backlog'
      t.actions = ['activate', 'cancel']
      break
    case 'activate':
      t.state = 'active'
      t.actions = ['defer', 'cancel']
      break
    case 'retry':
      t.state = 'active'
      t.attention_reason = null
      t.attention_detail = null
      t.actions = ['defer', 'cancel']
      break
    case 'move':
      t.state = 'active'
      t.step_key = String(input.step_key)
      t.attention_reason = null
      t.attention_detail = null
      t.actions = ['defer', 'cancel']
      break
    case 'rebind':
      t.state = 'active'
      t.runner_id = (input.runner_id as string | null) ?? runner.id
      t.attention_reason = null
      t.attention_detail = null
      t.actions = ['defer', 'cancel']
      break
  }
  return { status: 200, body: t }
}

function route(
  method: string,
  path: string,
  url: URL,
  input: Record<string, unknown>,
  raw: string,
  signedIn: boolean,
): Answer | null {
  if (path === '/v1/auth/logout' && method === 'POST') return { status: 204 }
  if (!signedIn) return problem(401, 'unauthenticated')
  if (path === '/v1/me')
    return {
      status: 200,
      body: otherUser ? { ...user, id: id(2), github_login: 'hubot', name: 'Hubot' } : user,
    }
  if (path === '/v1/me/notifications') {
    if (method === 'PUT') {
      state.notifyOperator = input.include_operator === true
      return { status: 204 }
    }
    return { status: 200, body: { include_operator: state.notifyOperator } }
  }
  if (path === '/v1/inbox') return { status: 200, body: inbox(url.searchParams.get('audience')) }
  if (path === '/v1/inbox/done' && method === 'GET') return { status: 200, body: inboxDone() }
  if (path === '/v1/inbox/done/acknowledge' && method === 'POST') {
    for (const t of state.tasks) if (t.state === 'done') state.seen.add(t.id)
    return { status: 204 }
  }
  const initiativeAnswer = initiatives.route(method, path, input, url.searchParams)
  if (initiativeAnswer) return initiativeAnswer
  const adminAnswer = admin.route(method, path, url, input, raw)
  if (adminAnswer) return adminAnswer
  const sessionAnswer = sessions.route(method, path, url, input)
  if (sessionAnswer) return sessionAnswer
  const taskUsage = /^\/v1\/tasks\/[^/]+\/usage$/.exec(path)
  if (taskUsage && method === 'GET') {
    const none = {
      runs: 0,
      requests: 0,
      costed_requests: 0,
      input_tokens: 0,
      output_tokens: 0,
      cache_read_tokens: 0,
      cache_creation_tokens: 0,
      cost_usd: 0,
      run_seconds: 0,
    }
    return { status: 200, body: { total: none, steps: [] } satisfies Schemas['TaskUsage'] }
  }
  // Three buckets of one provider that end at the time of the mock. The range of the request is echoed.
  if (path === '/v1/usage/series' && method === 'GET') {
    const bucket = (url.searchParams.get('bucket') ?? '1h') as Schemas['UsageSeries']['bucket']
    const end = Date.parse(url.searchParams.get('to') ?? new Date().toISOString())
    const none = { requests: 0, costed_requests: 0, run_seconds: 0 }
    const points = [3, 2, 1].map((back, i) => ({
      ...none,
      runs: 1,
      requests: 4,
      costed_requests: 4,
      input_tokens: 1000 * (i + 1),
      output_tokens: 500,
      cache_read_tokens: 200,
      cache_creation_tokens: 100,
      cost_usd: 0.5 * (i + 1),
      run_seconds: 120,
      start: new Date(end - back * 3_600_000).toISOString(),
      key: 'personal/claude',
      label: 'personal / claude',
    })) satisfies Schemas['UsageSeriesPoint'][]
    const total = (pick: (p: (typeof points)[number]) => number) =>
      points.reduce((sum, p) => sum + pick(p), 0)
    return {
      status: 200,
      body: {
        from: url.searchParams.get('from') ?? '',
        to: new Date(end).toISOString(),
        bucket,
        group_by: 'provider',
        points,
        totals: {
          runs: total((p) => p.runs),
          requests: total((p) => p.requests),
          costed_requests: total((p) => p.costed_requests),
          input_tokens: total((p) => p.input_tokens),
          output_tokens: total((p) => p.output_tokens),
          cache_read_tokens: total((p) => p.cache_read_tokens),
          cache_creation_tokens: total((p) => p.cache_creation_tokens),
          cost_usd: total((p) => p.cost_usd),
          run_seconds: total((p) => p.run_seconds),
        },
      } satisfies Schemas['UsageSeries'],
    }
  }
  if (path === '/v1/scheduler') {
    return {
      status: 200,
      body: {
        paused: false,
        agent_types: [],
        limit_pauses: [],
        budget_stops: [],
        waiting: 0,
      } satisfies Schemas['Scheduler'],
    }
  }
  if (path === `/v1/projects/${project.id}/board`) {
    const columns = [
      { kind: 'state', key: 'new', name: null, step_type: null, count: 0, tasks: [] },
      {
        kind: 'step',
        key: 'plan',
        name: 'Plan',
        step_type: 'agent',
        count: 1,
        tasks: [summary(byNumber(4))],
      },
      {
        kind: 'state',
        key: 'needs_attention',
        name: null,
        step_type: null,
        count: 1,
        tasks: [summary(byNumber(2))],
      },
    ] satisfies Schemas['BoardColumn'][]
    return {
      status: 200,
      body: { project_id: project.id, workflow_id: workflow.id, columns } satisfies Schemas['Board'],
    }
  }

  if (path === '/v1/tasks' && method === 'GET') {
    const wanted = url.searchParams.get('state')?.split(',')
    const initiative = url.searchParams.get('initiative_id')
    const items = state.tasks
      .filter((t) => !wanted || wanted.includes(t.state))
      .filter((t) => !initiative || t.initiative_id === initiative)
      .map(summary)
    return { status: 200, body: page(items) }
  }
  if (path === '/v1/tasks' && method === 'POST') {
    const errors: Schemas['FieldError'][] = []
    if (!input.title) errors.push({ field: 'title', code: 'required' })
    if (!input.project_id) errors.push({ field: 'project_id', code: 'required' })
    if (errors.length > 0) return problem(422, 'validation_failed', errors)
    const created = task(state.nextNumber, String(input.title), {
      id: id(state.nextId++),
      description: String(input.description ?? ''),
      priority: (input.priority as Schemas['Priority']) ?? 'normal',
      ask_level: (input.ask_level as Schemas['AskLevel'] | undefined) ?? project.default_ask_level,
      state: input.state === 'backlog' ? 'backlog' : 'new',
      actions: input.state === 'backlog' ? ['activate', 'cancel'] : ['defer', 'cancel'],
    })
    state.nextNumber += 1
    state.tasks.unshift(created)
    return { status: 201, body: created }
  }

  const one = /^\/v1\/tasks\/([^/]+)(?:\/([a-z]+))?$/.exec(path)
  if (one) {
    const found = findTask(one[1] ?? '')
    if (!found) return problem(404, 'not_found')
    const action = one[2]
    if (!action && method === 'GET') return { status: 200, body: found }
    if (!action && method === 'PATCH') {
      if (input.title === 'Break the server') return problem(500, 'internal')
      if (input.title === '') return problem(422, 'validation_failed', [{ field: 'title', code: 'required' }])
      Object.assign(found, input)
      return { status: 200, body: found }
    }
    if (action === 'respond') return respond(found, input as unknown as Schemas['HumanResponse'])
    if (action === 'comments') {
      const list = (state.comments[found.id] ??= [])
      if (method === 'GET') return { status: 200, body: page(list) }
      const comment = {
        id: id(state.nextId++),
        task_id: found.id,
        kind: 'comment',
        user,
        body: String(input.body ?? ''),
        created_at: new Date().toISOString(),
      } satisfies Schemas['Comment']
      list.push(comment)
      return { status: 201, body: comment }
    }
    if (action === 'acknowledge' && method === 'POST') {
      if (found.state !== 'done') return problem(409, 'invalid_state')
      state.seen.add(found.id)
      return { status: 204 }
    }
    if (action) return act(found, action, input)
  }
  return problem(404, 'not_found')
}

function readBody(request: IncomingMessage): Promise<{ input: Record<string, unknown>; raw: string }> {
  return new Promise((resolve) => {
    const chunks: Buffer[] = []
    request.on('data', (chunk: Buffer) => chunks.push(chunk))
    request.on('end', () => {
      const raw = Buffer.concat(chunks).toString('utf8')
      try {
        resolve({ input: JSON.parse(raw || '{}') as Record<string, unknown>, raw })
      } catch {
        // A body that is not JSON, such as the YAML of an import.
        resolve({ input: {}, raw })
      }
    })
  })
}

async function handle(request: IncomingMessage, response: ServerResponse) {
  const url = new URL(request.url ?? '/', `http://127.0.0.1:${port}`)
  const method = request.method ?? 'GET'
  const signedIn = (request.headers.cookie ?? '').split(/;\s*/).includes(`${cookieName}=1`)
  response.setHeader('Access-Control-Allow-Origin', appOrigin)
  response.setHeader('Access-Control-Allow-Credentials', 'true')
  response.setHeader('Access-Control-Allow-Headers', 'content-type')
  response.setHeader('Access-Control-Allow-Methods', 'GET, POST, PUT, PATCH, DELETE')
  response.setHeader('Access-Control-Expose-Headers', 'X-Recording-Size')
  response.setHeader('Vary', 'Origin')

  if (method === 'OPTIONS') {
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/health') {
    response.writeHead(200, { 'Content-Type': 'text/plain' }).end('ok')
    return
  }
  if (url.pathname === '/__mock/reset' && method === 'POST') {
    state = fresh()
    admin.reset()
    initiatives.reset()
    otherUser = false
    sessions.reset()
    response.writeHead(204).end()
    return
  }
  if (url.pathname.startsWith('/__mock/live/') || url.pathname.startsWith('/__mock/push/')) {
    const answer = sessions.control(method, url.pathname, url.searchParams.get('text') ?? '')
    if (answer) {
      response.writeHead(answer.status, { 'Content-Type': 'application/json' })
      response.end(answer.body === undefined ? undefined : JSON.stringify(answer.body))
      return
    }
  }
  if (url.pathname === '/__mock/other-user') {
    otherUser = true
    response.writeHead(204)
    response.end()
    return
  }
  if (url.pathname === '/__mock/streams') {
    response
      .writeHead(200, { 'Content-Type': 'application/json' })
      .end(JSON.stringify({ open: streams.size }))
    return
  }
  const emit = /^\/__mock\/emit\/([a-z]+)$/.exec(url.pathname)
  if (emit && method === 'POST') {
    for (const stream of streams) stream.write(`event: ${emit[1]}\ndata: {"id":"${id(1)}"}\n\n`)
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/__mock/last-workflow') {
    response.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(admin.lastWorkflow()))
    return
  }
  if (url.pathname === '/__mock/empty' && method === 'POST') {
    admin.empty()
    response.writeHead(204).end()
    return
  }
  const bump = /^\/__mock\/bump-workflow\/([^/]+)$/.exec(url.pathname)
  if (bump && method === 'POST') {
    admin.bump(bump[1] ?? '')
    response.writeHead(204).end()
    return
  }
  const newVersion = /^\/__mock\/initiative-version\/([^/]+)$/.exec(url.pathname)
  if (newVersion && method === 'POST') {
    initiatives.newVersion(newVersion[1] ?? '')
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/__mock/initiative-requests') {
    response
      .writeHead(200, { 'Content-Type': 'application/json' })
      .end(JSON.stringify(initiatives.requests()))
    return
  }
  const rotate = /^\/__mock\/new-request\/([^/]+)$/.exec(url.pathname)
  if (rotate && method === 'POST') {
    const found = findTask(rotate[1] ?? '')
    if (found?.pending_request) found.pending_request = { ...found.pending_request, id: id(state.nextId++) }
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/v1/auth/github/login') {
    // The real server goes to GitHub and back. The stand-in signs in at once.
    const back = url.searchParams.get('return_to') ?? '/'
    response.writeHead(302, {
      Location: `${appOrigin}${back}`,
      'Set-Cookie': `${cookieName}=1; Path=/; SameSite=Lax`,
    })
    response.end()
    return
  }
  if (url.pathname === '/v1/events') {
    if (!signedIn) {
      response
        .writeHead(401, { 'Content-Type': 'application/problem+json' })
        .end(JSON.stringify(problem(401, 'unauthenticated').body))
      return
    }
    response.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' })
    response.write(': connected\n\n')
    streams.add(response)
    request.on('close', () => streams.delete(response))
    return
  }
  const { input, raw } = method === 'GET' ? { input: {}, raw: '' } : await readBody(request)
  const answer = route(method, url.pathname, url, input, raw, signedIn)
  if (!answer) {
    response.writeHead(404).end()
    return
  }
  if (url.pathname === '/v1/auth/logout') {
    response.setHeader('Set-Cookie', `${cookieName}=; Path=/; Max-Age=0`)
  }
  const isProblem = answer.status >= 400
  response.writeHead(answer.status, {
    'Content-Type': isProblem ? 'application/problem+json' : (answer.type ?? 'application/json'),
    ...(answer.headers ?? {}),
  })
  if (Buffer.isBuffer(answer.body)) response.end(answer.body)
  else
    response.end(
      answer.body === undefined ? undefined : answer.type ? String(answer.body) : JSON.stringify(answer.body),
    )
}

const server = createServer((request, response) => void handle(request, response))
server.on('upgrade', (request, socket) => sessions.upgrade(request, socket))
server.listen(port, '127.0.0.1', () => {
  console.log(`Mock API on http://127.0.0.1:${port}`)
})
