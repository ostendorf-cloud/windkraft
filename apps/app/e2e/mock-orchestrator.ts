// SPDX-License-Identifier: Elastic-2.0

// The orchestrator of the mock API. It starts in the mode `external` with an empty log.
// `/__mock/orchestrator` adds a proposal and two performed actions on a task with a long, unbroken title,
// `/__mock/propose` one more proposal, and `/__mock/orchestrator-off` turns it off.
import type { components } from '@windkraft/api-client'

type Schemas = components['schemas']
type Entry = Schemas['OrchestratorLogEntry']

export const longTitle = 'Unbroken'.repeat(24)
export const longModel = 'unbrokenmodel'.repeat(12)

const at = '2026-12-20T09:00:00Z'
const eid = (n: number) => `0192f0a0-0000-7000-8000-${String(900 + n).padStart(12, '0')}`

function authority(stored: Map<string, Schemas['OrchestratorAuthorityMode']>) {
  const rows: [Schemas['OrchestratorKey'], Schemas['OrchestratorAuthorityMode'], string[]][] = [
    ['tasks', 'alone', ['alone', 'ask', 'never']],
    ['start_others', 'ask', ['alone', 'ask', 'never']],
    ['plan', 'alone', ['alone', 'ask', 'never']],
    ['hold', 'alone', ['alone', 'ask', 'never']],
    ['opinions', 'ask', ['alone', 'ask', 'never']],
    ['projects', 'ask', ['alone', 'ask', 'never']],
    ['runners', 'ask', ['alone', 'ask', 'never']],
    ['limits', 'ask', ['ask', 'never']],
    ['confirm_action', 'ask', ['ask']],
  ]
  return rows.map(([key, def, allowed]) => ({
    key,
    mode: stored.get(key) ?? def,
    default: def,
    allowed: allowed as Schemas['OrchestratorAuthorityMode'][],
    fixed: allowed.length === 1,
  }))
}

function entry(n: number, extra: Partial<Entry>): Entry {
  return {
    id: eid(n),
    source: 'external',
    key: 'tasks',
    operation: 'updateTask',
    task: { id: eid(50), number: 7, project_id: eid(60), title: longTitle },
    workflow_id: null,
    project_id: null,
    runner_id: null,
    run_id: null,
    request: {},
    before: null,
    names: {},
    result: null,
    reason: 'The review asked for it. <b>Not markup</b>',
    state: 'done',
    detail: null,
    decided_by: null,
    decided_at: null,
    comment: null,
    created_at: at,
    take_back: { possible: true, reason: null, comment_required: false, confirm_required: false },
    ...extra,
  }
}

const noWayBack = (reason: NonNullable<Schemas['OrchestratorTakeBack']['reason']>) => ({
  possible: false,
  reason,
  comment_required: false,
  confirm_required: false,
})

function quiet() {
  return {
    sort_run: null,
    decide_run: null,
    daily_limit_usd: null,
    daily_limit_reached_until: null,
    turn_running: false,
    last_failure: null,
    failed_events: [],
  }
}

export function createOrchestrator(user: Schemas['User']) {
  let mode: Schemas['OrchestratorMode'] = 'external'
  let token: Schemas['OrchestratorToken'] | null = null
  let entries: Entry[] = []
  const stored = new Map<string, Schemas['OrchestratorAuthorityMode']>()
  let notReacting: Schemas['Orchestrator']['not_reacting'] = null
  let minutes = 60
  let session: NonNullable<Schemas['Orchestrator']['session']>['state'] = 'waiting'
  let turns: Pick<
    Schemas['Orchestrator'],
    | 'sort_run'
    | 'decide_run'
    | 'daily_limit_usd'
    | 'daily_limit_reached_until'
    | 'turn_running'
    | 'last_failure'
    | 'failed_events'
  > = quiet()

  const view = (): Schemas['Orchestrator'] => ({
    mode,
    authority: authority(stored),
    token,
    open_proposals: entries.filter((e) => e.state === 'proposed').length,
    not_reacting: notReacting,
    no_reaction_minutes: minutes,
    // A session outside: waiting asked just now, the others at a fixed time.
    session:
      mode === 'external'
        ? { state: session, since: session === 'waiting' ? new Date().toISOString() : at }
        : null,
    ...turns,
  })

  const silent = (cause: string) => {
    notReacting = { cause: cause as 'no_call', since: at }
  }

  const proposals = () => entries.filter((e) => e.state === 'proposed')
  const isOff = () => mode === 'off'
  const off = () => {
    mode = 'off'
  }

  /** A proposal to raise a limit, or with `requestId` one to approve that request. */
  function propose(task: Entry['task'], reason: string, requestId?: string) {
    const action = requestId
      ? {
          key: 'plan' as const,
          operation: 'respondToTask',
          request: { request_id: requestId, outcome: 'approve' },
          before: { step_key: 'plan_approval', step_name: 'Approve plan', kind: 'approval', target: 'plan' },
        }
      : { key: 'limits' as const, request: { limits: { runs: 20 } }, before: { limits: { runs: 10 } } }
    entries.push(
      entry(10 + entries.length, {
        ...action,
        state: 'proposed',
        task,
        reason,
        take_back: noWayBack('not_done'),
      }),
    )
  }

  function reset() {
    mode = 'external'
    token = null
    entries = []
    stored.clear()
    notReacting = null
    minutes = 60
    session = 'waiting'
    turns = quiet()
  }

  /** `built-in` or another mode, in the state `waiting`, `working`, `limit` or `failed`. */
  function built(next: Schemas['OrchestratorMode'], state: string) {
    mode = next
    turns = {
      ...turns,
      turn_running: state === 'working',
      daily_limit_reached_until: state === 'limit' ? '2026-12-21T00:00:00Z' : null,
      last_failure: state === 'failed' ? { turn_id: eid(70), detail: 'The result was invalid.', at } : null,
      failed_events: state === 'failed' ? [{ kind: 'message', detail: 'A message was not read.', at }] : [],
    }
  }

  /** What the session outside does in the mode external. */
  function outside(state: typeof session) {
    session = state
  }

  /** A performed action that a person can take back. */
  function performed(task: Entry['task']): Entry {
    const added = entry(30, { operation: 'createTask', source: 'built_in', task })
    entries.push(added)
    return added
  }

  function fill() {
    mode = 'external'
    entries = [
      entry(1, {
        key: 'limits',
        state: 'proposed',
        request: { limits: { runs: 20, cost_usd: null, run_seconds: null } },
        before: { limits: { runs: 10, cost_usd: null, run_seconds: null } },
        take_back: noWayBack('not_done'),
      }),
      entry(2, {
        key: 'plan',
        operation: 'respondToTask',
        request: { outcome: 'approve' },
        before: { step_key: 'plan_approval', step_name: 'Approve plan', kind: 'approval', target: 'plan' },
        take_back: { possible: true, reason: null, comment_required: true, confirm_required: false },
      }),
      entry(3, {
        operation: 'createComment',
        request: { body: 'Noted.' },
        take_back: noWayBack('no_way_back'),
      }),
    ]
  }

  /** A proposed round with a long model name, and a performed one whose round ended. */
  function opinions() {
    mode = 'external'
    const request = {
      models: [
        { provider: 'claude', account: 'personal', model: longModel },
        { provider: 'codex', thinking: 'high' },
      ],
    }
    const round = { key: 'opinions' as const, operation: 'requestTaskOpinions', request }
    entries = [
      entry(1, { ...round, state: 'proposed', take_back: noWayBack('not_done') }),
      entry(2, { ...round, take_back: noWayBack('round_finished') }),
    ]
  }

  /** A proposed switch of a workflow and a proposed change of a runner, both without a task. */
  function steering() {
    mode = 'external'
    const proposal = { task: null, state: 'proposed' as const, take_back: noWayBack('not_done') }
    entries = [
      entry(1, {
        ...proposal,
        key: 'projects',
        operation: 'updateProject',
        project_id: eid(60),
        request: { workflow_id: eid(61) },
        before: { workflow_id: eid(62), removed_person_steps: ['Approve plan'] },
        names: { [eid(60)]: longTitle, [eid(61)]: 'Short', [eid(62)]: 'Default' },
      }),
      entry(2, {
        ...proposal,
        key: 'runners',
        operation: 'replaceRunner',
        runner_id: eid(70),
        request: { enabled: false, capacity: [{ agent_type: 'claude', account: 'personal', slots: 7 }] },
        before: { enabled: true, capacity: [{ agent_type: 'claude', account: 'personal', slots: 2 }] },
        names: { [eid(70)]: longModel },
      }),
    ]
  }

  /** A performed park and a performed start. */
  function backlog() {
    mode = 'external'
    entries = [
      entry(1, { operation: 'deferTask', created_at: '2026-12-20T09:01:00Z' }),
      entry(2, { operation: 'activateTask' }),
    ]
  }

  function decide(id: string, what: string, comment: string | null) {
    const found = entries.find((e) => e.id === id)
    if (!found) return null
    found.state = what === 'accept' ? 'done' : what === 'decline' ? 'declined' : 'taken_back'
    found.decided_by = user
    found.decided_at = at
    found.comment = comment
    // An accepted round runs, so it can be taken back.
    found.take_back =
      what === 'accept' && found.operation === 'requestTaskOpinions'
        ? { possible: true, reason: null, comment_required: false, confirm_required: false }
        : noWayBack(what === 'accept' ? 'no_way_back' : 'not_done')
    return { status: 200, body: found }
  }

  function route(method: string, path: string, query: URLSearchParams, input: Record<string, unknown>) {
    if (path === '/v1/orchestrator') {
      if (method === 'PATCH') {
        const update = input as Schemas['OrchestratorUpdate']
        if (update.mode) mode = update.mode
        if (update.no_reaction_minutes) minutes = update.no_reaction_minutes
        if (update.sort_run !== undefined) turns.sort_run = update.sort_run
        if (update.decide_run !== undefined) turns.decide_run = update.decide_run
        if (update.daily_limit_usd !== undefined) turns.daily_limit_usd = update.daily_limit_usd
        for (const a of update.authority ?? []) stored.set(a.key, a.mode)
      }
      return { status: 200, body: view() }
    }
    if (path === '/v1/orchestrator/token') {
      if (method === 'DELETE') {
        token = null
        return { status: 204 }
      }
      token = { created_at: at, created_by: user.github_login, last_used_at: null }
      return { status: 201, body: { token: `wko_${'m'.repeat(43)}`, orchestrator_token: token } }
    }
    if (path === '/v1/orchestrator/log' && method === 'GET') {
      const state = query.get('state')
      const key = query.get('key')
      const task = query.get('task_id')
      const items = entries.filter(
        (e) => (!state || e.state === state) && (!key || e.key === key) && (!task || e.task?.id === task),
      )
      return { status: 200, body: { items, next_cursor: null } }
    }
    const decision = /^\/v1\/orchestrator\/log\/([^/]+)\/(accept|decline|take-back)$/.exec(path)
    if (decision && method === 'POST')
      return decide(decision[1] ?? '', decision[2] ?? '', (input.comment as string | undefined) ?? null)
    return null
  }

  return {
    reset,
    fill,
    opinions,
    backlog,
    steering,
    route,
    proposals,
    isOff,
    off,
    propose,
    silent,
    built,
    outside,
    performed,
  }
}
