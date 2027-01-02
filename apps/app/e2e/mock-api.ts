// SPDX-License-Identifier: Elastic-2.0

// A tiny stand-in for the windkraft API, for the browser tests. It answers the calls of the
// web app with fixed data and keeps the tasks in memory. It is not a server. `POST /__mock/reset`
// puts the data back. `POST /__mock/new-request/<task id>` gives the task a new pending request,
// so that a test can provoke a conflict.
// `POST /__mock/instance?label=&color=` gives the server a label, `?status=401` an older server.
import { mockSummary } from './mock-summary.ts'
import { createServer } from 'node:http'
import type { IncomingMessage, ServerResponse } from 'node:http'
import type { components } from '@windkraft/api-client'
import { createAdmin, type HostScenario } from './mock-admin.ts'
import { createChat } from './mock-chat.ts'
import { createDecisions } from './mock-decisions.ts'
import { createOrchestrator, longTitle } from './mock-orchestrator.ts'
import { problem } from './mock-problem.ts'
import {
  allReleaseList,
  inRelease,
  noTagCheck,
  publish,
  releaseDetail,
  releaseList,
  tagCheck,
} from './mock-releases.ts'
import { createMockReviews } from './mock-reviews.ts'
import { createSessions, longSkill, ids as sessionIds } from './mock-sessions.ts'
import { runHeader } from './own-server.ts'

type Schemas = components['schemas']

function required(name: string): string {
  const value = process.env[name]
  if (!value) throw new Error(`${name} is not set: the browser suite picks it (see e2e/ports.ts)`)
  return value
}

const port = Number(required('E2E_API_PORT'))
const appOrigin = required('E2E_APP_ORIGIN')
const run = required('E2E_RUN_ID')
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
  priority_group_id: null,
  push_rule: { require_signoff: false, require_signature: false, blocked_paths: [] },
  created_at: '2026-12-01T10:00:00Z',
  updated_at: '2026-12-01T10:00:00Z',
} satisfies Schemas['Project']

const workflow = {
  id: id(20),
  name: 'Default',
  version: 1,
  revision: 1,
  origin: null,
  rules: 'Never push to the default branch.',
  built_in: true,
  release: '0.9.0',
  steps: [
    {
      key: 'plan',
      name: 'Plan',
      type: 'agent',
      skip_for_user_tasks: false,
      agent: {
        run: { provider: 'claude', model: 'sonnet' },
        result_schema: 'work',
        instruction: 'Plan it.',
        timeout_seconds: 3600,
        read_other_repositories: false,
        push: true,
      },
      outcomes: [{ key: 'done', to: 'next' }],
    },
    {
      key: 'plan_approval',
      name: 'Plan approval',
      type: 'human',
      skip_for_user_tasks: false,
      human: { kind: 'approval', skip_without_questions: false, person_only: false },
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
        run: { provider: 'claude', model: 'sonnet' },
        result_schema: 'work',
        instruction: 'Implement it.',
        timeout_seconds: 3600,
        read_other_repositories: false,
        push: true,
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
  platform: 'linux',
  enabled: true,
  read_access: true,
  priority: 0,
  connected: true,
  live_runs: 0,
  live_checks: 0,
  hours: null,
  outside_hours_until: null,
  last_seen_at: '2026-12-17T09:00:00Z',
  boundary: { state: 'active' },
  capacity: [
    {
      agent_type: 'claude',
      slots: 2,
      account: 'personal',
      sign_in_command: 'claude auth login',
      sign_in: {
        state: 'signed_in',
        kind: 'subscription',
        ends_at: '2027-03-01T00:00:00Z',
        reason: null,
        checked_at: '2026-12-17T09:00:00Z',
        checking: false,
      },
    },
    {
      agent_type: 'codex',
      slots: 1,
      account: 'team',
      sign_in_command: 'codex login --device-auth',
      sign_in: {
        state: 'signed_out',
        kind: null,
        ends_at: null,
        reason: 'not_signed_in',
        checked_at: '2026-12-17T09:00:00Z',
        checking: false,
      },
    },
    {
      agent_type: 'antigravity',
      slots: 1,
      account: null,
      sign_in_command: 'agy login --no-browser',
      sign_in: {
        state: 'signed_in',
        kind: 'api_key',
        ends_at: null,
        reason: null,
        checked_at: '2026-12-17T09:00:00Z',
        checking: false,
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
  notifyOrchestrator: boolean
  /** The caught secrets of the inbox. A closed one stays in the list and is marked. */
  secrets: { item: Schemas['InboxItem']; closed: boolean }[]
  quietHours: unknown
  awayUntil: unknown
  tasks: Schemas['Task'][]
  comments: Record<string, Schemas['Comment'][]>
  opinions: Record<string, Schemas['OpinionRound'][]>
  /** The ids of the finished tasks that a person marked as seen. */
  seen: Set<string>
  nextNumber: number
  nextId: number
  /** The published releases: version and time. */
  published: Map<string, string>
  /** What the comparison with the tags shows on the published releases. */
  tagCheck: Schemas['ReleaseTagCheck']
}

interface UsageFact {
  account: string
  agent: string
  family: Schemas['ProviderFamily']
  model: string
  step: string
  stepName: string
  tokens: { input: number; output: number; cacheRead: number; cacheWrite: number }
  cost: number
  /** The requests with no price. */
  uncosted: number
  /** True when windkraft estimated the cost, because the agent reports none. */
  estimated?: boolean
  merged: number
  /** What the cache saved, negative when it cost more. */
  saved: number
  /** The number of its task, 0 for a run without one. */
  task: number
  taskTitle: string
}

/** The counts of runs as the mock adds them up: the parts are input, output, cache read and cache write. */
type UsageCounts = Omit<Schemas['UsageSums'], 'cache_share' | 'cost_by_kind' | 'cache_saved_usd'> & {
  parts: number[]
  saved: number
}

const noCounts: UsageCounts = {
  runs: 0,
  requests: 0,
  costed_requests: 0,
  estimated_requests: 0,
  input_tokens: 0,
  output_tokens: 0,
  cache_read_tokens: 0,
  cache_creation_tokens: 0,
  cost_usd: 0,
  run_seconds: 0,
  split_requests: 0,
  parts: [0, 0, 0, 0],
  saved: 0,
}

const addCounts = (a: UsageCounts, b: UsageCounts): UsageCounts => ({
  runs: a.runs + b.runs,
  requests: a.requests + b.requests,
  costed_requests: a.costed_requests + b.costed_requests,
  estimated_requests: a.estimated_requests + b.estimated_requests,
  input_tokens: a.input_tokens + b.input_tokens,
  output_tokens: a.output_tokens + b.output_tokens,
  cache_read_tokens: a.cache_read_tokens + b.cache_read_tokens,
  cache_creation_tokens: a.cache_creation_tokens + b.cache_creation_tokens,
  cost_usd: a.cost_usd + b.cost_usd,
  run_seconds: a.run_seconds + b.run_seconds,
  split_requests: a.split_requests + b.split_requests,
  parts: a.parts.map((part, i) => part + b.parts[i]!),
  saved: a.saved + b.saved,
})

/** The sums of an answer of the API: the shares come from the counts, as the server computes them. */
function publicSums({ parts, saved, ...counts }: UsageCounts): Schemas['UsageSums'] {
  const input = counts.input_tokens + counts.cache_read_tokens + counts.cache_creation_tokens
  const part = (cost: number) => ({
    cost_usd: cost,
    share: counts.cost_usd > 0 ? cost / counts.cost_usd : null,
  })
  const [fresh, output, read, write] = parts as [number, number, number, number]
  return {
    ...counts,
    cache_share: input > 0 ? counts.cache_read_tokens / input : null,
    cost_by_kind:
      counts.split_requests > 0
        ? {
            input: part(fresh),
            output: part(output),
            cache_read: part(read),
            cache_write: part(write),
            not_split: part(Math.max(0, counts.cost_usd - fresh - output - read - write)),
          }
        : null,
    cache_saved_usd: counts.split_requests > 0 ? saved : null,
  }
}

/** The answer to `/v1/instance`: no label until `/__mock/instance` sets one or a failure. */
const noInstance = { status: 200, label: null as string | null, color: null as string | null }
let instance = { ...noInstance }

/** True after `/__mock/empty`: no run ended yet. */
let noUsage = false

/** True after `/__mock/external`: a computer reported sessions outside windkraft. */
let externalUsage = false

/** What the laptop reported: one model, with a price. */
const externalFact: UsageFact = {
  account: 'personal',
  agent: 'claude',
  family: 'anthropic',
  model: 'claude-sonnet-5-6',
  step: '@external',
  stepName: '@external',
  tokens: { input: 1000, output: 400, cacheRead: 5000, cacheWrite: 200 },
  cost: 0.4,
  uncosted: 0,
  merged: 0,
  saved: 0.2,
  task: -1,
  taskTitle: '@external',
}

/** The body of `/v1/usage/external`. */
function externalBody(url: URL): Schemas['ExternalUsageReport'] {
  const account = url.searchParams.get('account')
  const none = !externalUsage || noUsage || (!!account && account !== externalFact.account)
  const sums = {
    sessions: none ? 0 : 2,
    requests: none ? 0 : 8,
    costed_requests: none ? 0 : 8,
    estimated_requests: none ? 0 : 8,
    input_tokens: none ? 0 : 1000,
    output_tokens: none ? 0 : 400,
    cache_read_tokens: none ? 0 : 5000,
    cache_creation_tokens: none ? 0 : 200,
    cost_usd: none ? 0 : 0.4,
    cache_share: none ? null : 5000 / 6200,
    runs: 0,
    run_seconds: 0,
    split_requests: 0,
    cost_by_kind: null,
    cache_saved_usd: null,
  }
  return {
    from: url.searchParams.get('from') ?? '',
    to: url.searchParams.get('to') ?? '',
    approximate: true,
    rows: none
      ? []
      : [
          {
            ...sums,
            name: 'laptop',
            account: externalFact.account,
            model: externalFact.model,
            last_request_at: '2026-12-20T10:00:00Z',
          },
        ],
    totals: sums,
  }
}

const usageFacts: UsageFact[] = [
  {
    account: 'personal',
    agent: 'claude',
    family: 'anthropic',
    model: 'claude-opus-5-5',
    step: 'build',
    stepName: 'Build',
    tokens: { input: 4000, output: 1500, cacheRead: 900, cacheWrite: 300 },
    cost: 3.2,
    uncosted: 0,
    merged: 1,
    saved: 1.5,
    task: 1,
    taskTitle: 'Add cursor pagination',
  },
  {
    account: 'team',
    agent: 'codex',
    family: 'openai',
    model: 'gpt-6.3-astra',
    step: 'review',
    stepName: 'Review',
    tokens: { input: 2500, output: 800, cacheRead: 100, cacheWrite: 0 },
    cost: 1.1,
    uncosted: 0,
    estimated: true,
    merged: 0,
    saved: -0.1,
    task: 2,
    taskTitle: 'Fix login redirect',
  },
  {
    account: 'personal',
    agent: 'claude',
    family: 'anthropic',
    model: '',
    step: 'build',
    stepName: 'Build',
    tokens: { input: 600, output: 200, cacheRead: 0, cacheWrite: 0 },
    cost: 0.2,
    uncosted: 2,
    merged: 0,
    saved: 0,
    task: 0,
    taskTitle: '',
  },
]

/** The body of `/v1/activity/limits`: a week with one reset, and five hour windows of two accounts. */
function limitBody(url: URL): Schemas['LimitActivity'] {
  const from = url.searchParams.get('from')!
  const to = url.searchParams.get('to')!
  const now = Date.now()
  const hour = 3_600_000
  const ago = (hours: number) => now - hours * hour
  // [from, to, left, reset], each time in hours before now.
  const history: Record<string, Record<string, [number, number, number, number][]>> = {
    personal: {
      week: [
        [160, 140, 40, 118],
        [140, 119, 12, 118],
        [116, 48, 100, -50],
        [48, 0, 90, -50],
      ],
      five_hour: [
        [10, 7, 20, 6],
        [5, 0, 62, -2.2],
      ],
    },
    team: { five_hour: [[2, 0, 35, -3]] },
  }
  const window = url.searchParams.get('window')
  const only = url.searchParams.get('account')
  const accounts = Object.entries(history)
    .filter(([account]) => !only || account === only)
    .map(([account, windows]) => ({
      account,
      windows: Object.entries(windows)
        .filter(([name]) => !window || name === window)
        .map(([name, spans]) => ({
          window: name,
          spans: spans.flatMap(([start, end, left, reset]) => {
            const first = Math.max(ago(start), Date.parse(from))
            const last = Math.min(ago(end), Date.parse(to))
            if (first >= last) return []
            return [
              {
                from: new Date(first).toISOString(),
                to: new Date(last).toISOString(),
                left_percent: left,
                resets_at: new Date(ago(reset)).toISOString(),
              },
            ]
          }),
        }))
        .filter((w) => w.spans.length > 0),
    }))
    .filter((a) => a.windows.length > 0)
  return { from, to, accounts }
}

/** What the orchestrator did: turns with and without usage, decisions on two rows and answers. */
function orchestratorActivityBody(from: string, to: string): Schemas['OrchestratorActivity'] {
  const none = {
    input_tokens: null,
    output_tokens: null,
    cache_read_tokens: null,
    cache_creation_tokens: null,
    cost_usd: null,
  }
  const keys = [
    'tasks',
    'start_others',
    'triage',
    'plan',
    'answers',
    'pass_on',
    'hold',
    'cancel',
    'runs',
    'opinions',
    'step_settings',
    'projects',
    'runners',
    'limits',
    'confirm_action',
    'rules',
  ] as const
  const counts: Partial<Record<(typeof keys)[number], Partial<Schemas['OrchestratorActivityDecisions']>>> = {
    tasks: { alone: 10, taken_back: 2 },
    plan: { accepted: 3, declined: 1 },
    pass_on: { passed_on: 4 },
  }
  const times = (count: number, median: number, slowest: number) => ({
    count,
    median_seconds: median,
    slowest_tenth_seconds: slowest,
  })
  return {
    from,
    to,
    turns: [
      {
        source: 'built_in',
        stage: 'sort',
        turns: 12,
        runs: 13,
        runs_with_usage: 11,
        input_tokens: 52000,
        output_tokens: 6100,
        cache_read_tokens: 310000,
        cache_creation_tokens: 22000,
        cost_usd: 0.84,
      },
      {
        source: 'built_in',
        stage: 'decide',
        turns: 7,
        runs: 7,
        runs_with_usage: 7,
        input_tokens: 41000,
        output_tokens: 9800,
        cache_read_tokens: 520000,
        cache_creation_tokens: 31000,
        cost_usd: 2.1,
      },
      { source: 'external', stage: 'decide', turns: 2, runs: 0, runs_with_usage: 0, ...none },
    ],
    decisions: keys.map((key) => ({
      key,
      mode: key === 'opinions' || key === 'limits' || key === 'rules' ? 'ask' : 'alone',
      alone: 0,
      accepted: 0,
      passed_on: 0,
      declined: 0,
      taken_back: 0,
      ...counts[key],
    })),
    answers: {
      total: times(6, 540, 7200),
      proposals: times(4, 480, 3600),
      questions: { count: 0, median_seconds: null, slowest_tenth_seconds: null },
      passed_on: times(2, 3600, 7200),
    },
  }
}

/**
 * The bodies of the `/v1/activity` operations but limits: history over the whole range, two runners, two
 * accounts and two findings.
 */
function activityBody(
  url: URL,
):
  | Schemas['ActivityToday']
  | Schemas['TaskActivity']
  | Schemas['ResourceActivity']
  | Schemas['ActivityReading']
  | Schemas['OrchestratorActivity'] {
  if (url.pathname === '/v1/activity/today') {
    return {
      date: '2026-12-21',
      time_zone: url.searchParams.get('time_zone') ?? 'UTC',
      open: 7,
      backlog: 3,
      running: 2,
      waiting: { total: 5, runner: 2, limit: 0, dependency: 1, person: 1, orchestrator: 0, other: 1 },
      closed: { done: 4, canceled: 1 },
    }
  }
  const from = url.searchParams.get('from')!
  const to = url.searchParams.get('to')!
  if (url.pathname === '/v1/activity/orchestrator') return orchestratorActivityBody(from, to)
  if (url.pathname === '/v1/activity/reading') {
    return {
      from,
      to,
      recorded_from: from,
      findings: [
        { key: 'more_slots', full_share: 0.8, median_seconds: 720, waits: 9, held_seconds: 7200 },
        { key: 'person', held_seconds: 3600, share: 0.5, median_seconds: 600, slowest_tenth_seconds: 1200 },
      ],
    }
  }
  const bucket = (url.searchParams.get('bucket') ?? '1h') as Schemas['TaskActivity']['bucket']
  const size = { '5m': 300_000, '15m': 900_000, '1h': 3_600_000, '6h': 21_600_000, '1d': 86_400_000 }[bucket]
  const starts: string[] = []
  for (let at = Date.parse(from); at < Math.min(Date.parse(to), Date.now()); at += size) {
    starts.push(new Date(at).toISOString())
  }
  if (url.pathname === '/v1/activity/resources') {
    const points = (cpu: number) =>
      starts.map((start) => ({ start, cpu_percent: cpu, memory_percent: cpu + 10, slots: 2 }))
    return {
      from,
      to,
      bucket,
      recorded_from: from,
      runners: [
        { runner_id: runner.id, name: runner.name, points: points(40) },
        { runner_id: '01a00000-0000-7000-8000-00000000fffe', name: 'laptop', points: points(20) },
      ],
      accounts: [
        {
          account: 'personal',
          points: starts.map((start) => ({ start, left_percent: 30, window: 'week' })),
        },
      ],
    }
  }
  const waits = {
    count: 3,
    median_seconds: 300,
    slowest_tenth_seconds: 900,
    open: 1,
    oldest_open_seconds: 5400,
  }
  return {
    from,
    to,
    bucket,
    time_zone: url.searchParams.get('time_zone') ?? 'UTC',
    recorded_from: from,
    points: starts.flatMap((start) => [
      { start, kind: 'runner' as const, reason: 'no_slot', average: 2 },
      { start, kind: 'other' as const, reason: 'scheduler_paused', average: 1 },
    ]),
    waits: { runner: waits, person: waits, orchestrator: { count: 0, open: 0 } },
    start_to_done: { count: 2, median_seconds: 3600, slowest_tenth_seconds: 7200 },
    days: [{ date: from.slice(0, 10), opened: 3, done: 2, canceled: 1 }],
  }
}

/**
 * The bodies of `/v1/runs/activity` and `/v1/runs/endings`: runs in the three buckets before the last one
 * of the range, and one run that hit its time limit.
 */
function runReportBody(url: URL): Schemas['RunActivity'] | Schemas['RunEndings'] {
  const from = url.searchParams.get('from')!
  const to = url.searchParams.get('to')!
  const bucket = (url.searchParams.get('bucket') ?? '1h') as Schemas['RunActivity']['bucket']
  const size = { '5m': 300_000, '15m': 900_000, '1h': 3_600_000, '6h': 21_600_000, '1d': 86_400_000 }[bucket]
  const starts = [4, 3, 2].map((back) => new Date(Date.parse(to) - back * size).toISOString())
  const none = noUsage || url.searchParams.get('account') === 'team'
  if (url.pathname === '/v1/runs/endings') {
    const counts = { done: 3, sent_back: 1, failed: 0, timeout: 0, other: 0 }
    const slow = { ...counts, done: 1, sent_back: 0, failed: 1, timeout: 1, other: 1 }
    const points = none
      ? []
      : [
          { start: starts[0]!, ...counts },
          { start: starts[2]!, ...slow },
        ]
    return {
      from,
      to,
      bucket,
      points,
      totals: none
        ? { done: 0, sent_back: 0, failed: 0, timeout: 0, other: 0 }
        : { done: 4, sent_back: 1, failed: 1, timeout: 1, other: 1 },
      timeouts: none
        ? []
        : [
            {
              run_id: sessionIds.failedRun,
              session_id: sessionIds.liveSession,
              task_number: 1,
              task_title: 'Add cursor pagination',
              step_key: 'build',
              step_name: 'Build',
              runner_id: runner.id,
              runner_name: runner.name,
              ended_at: starts[2]!,
              run_seconds: 3600,
            },
          ],
    }
  }
  const group = (url.searchParams.get('group_by') ?? 'runner') as Schemas['RunGroupBy']
  const keys: [string, string][] = {
    runner: [
      [runner.id, runner.name],
      ['0192f0a0-0000-7000-8000-0000000009ff', 'laptop'],
    ] as [string, string][],
    account: [
      ['personal', 'personal'],
      ['', ''],
    ] as [string, string][],
    step: [
      ['build', 'Build'],
      ['@chat', 'Conversation'],
    ] as [string, string][],
  }[group]
  const load = (start: string, average: number, peak: number) => ({
    start,
    run_seconds: (average * size) / 1000,
    average,
    peak,
  })
  return {
    from,
    to,
    bucket,
    group_by: group,
    buckets: none ? [] : starts.map((start) => load(start, 2, 3)),
    points: none
      ? []
      : starts.flatMap((start) => [
          { ...load(start, 1.5, 2), key: keys[0]![0], label: keys[0]![1] },
          { ...load(start, 0.5, 1), key: keys[1]![0], label: keys[1]![1] },
        ]),
  }
}

/** The changes of the merged tasks: each has 400 changed lines and took 20,000 tokens. */
const changesOf = (merged: number): Schemas['UsageMergedChanges'] => ({
  tasks: merged,
  lines_added: 300 * merged,
  lines_removed: 100 * merged,
  tokens: 20_000 * merged,
})

/** The body of `/v1/usage/series` or `/v1/usage`. */
function usageBody(url: URL, series: boolean): Schemas['UsageSeries'] | Schemas['UsageReport'] {
  const group = url.searchParams.get('group_by') ?? ''
  const account = url.searchParams.get('account')
  const projectId = url.searchParams.get('project')
  const sessions = url.searchParams.get('sessions') ?? 'all'
  const facts = (noUsage ? [] : [...usageFacts, ...(externalUsage ? [externalFact] : [])])
    .filter((f) => !account || f.account === account)
    .filter((f) => sessions === 'all' || (f === externalFact) === (sessions === 'external'))
  const inProject = !projectId || projectId === project.id
  const sumsOf = (f: UsageFact, scale: number): UsageCounts => {
    // A request without a price has no cost by kind.
    const split = f.uncosted === 0
    const cost = f.cost * scale
    return {
      runs: f === externalFact ? 0 : scale,
      requests: 4 * scale,
      costed_requests: 4 * scale - f.uncosted,
      estimated_requests: f.estimated ? 4 * scale - f.uncosted : 0,
      input_tokens: f.tokens.input * scale,
      output_tokens: f.tokens.output * scale,
      cache_read_tokens: f.tokens.cacheRead * scale,
      cache_creation_tokens: f.tokens.cacheWrite * scale,
      cost_usd: cost,
      run_seconds: f === externalFact ? 0 : 120 * scale,
      split_requests: split ? 4 * scale : 0,
      parts: split ? [cost * 0.3, cost * 0.5, cost * 0.1, cost * 0.1] : [0, 0, 0, 0],
      saved: split ? f.saved * scale : 0,
    }
  }
  const keyOf = (f: UsageFact): { key: string; label: string; family: Schemas['ProviderFamily'] | null } => {
    // External sessions have no project, task or step.
    if (f === externalFact && ['project', 'task', 'step'].includes(group))
      return { key: '@external', label: '@external', family: null }
    switch (group) {
      case 'model':
        return { key: f.model, label: f.model, family: f.model === '' ? null : f.family }
      case 'agent_type':
        return { key: f.agent, label: f.agent, family: f.family }
      case 'account':
        return { key: f.account, label: f.account, family: f.family }
      case 'step':
        return { key: f.step, label: f.stepName, family: null }
      case 'project':
        return { key: project.id, label: project.name, family: null }
      case 'task':
        return { key: f.task === 0 ? '' : id(100 + f.task), label: f.taskTitle, family: null }
      default:
        return { key: '', label: '', family: null }
    }
  }
  const end = Date.parse(url.searchParams.get('to') ?? new Date().toISOString())
  const slots = [3, 2, 1].map((back) => (series ? end - back * 3_600_000 : end - (back - 1) * 86_400_000))
  const merges = group === '' || group === 'project'
  const emit = (at: number, scale: number) => {
    const groups = new Map<string, { sums: UsageCounts; meta: ReturnType<typeof keyOf>; merged: number }>()
    for (const f of inProject ? facts : []) {
      const meta = keyOf(f)
      const found = groups.get(meta.key)
      groups.set(meta.key, {
        meta,
        sums: found ? addCounts(found.sums, sumsOf(f, scale)) : sumsOf(f, scale),
        merged: (found?.merged ?? 0) + f.merged,
      })
    }
    return [...groups.values()].map((g) => ({
      at,
      ...publicSums(g.sums),
      key: group === '' ? null : g.meta.key,
      label: group === '' ? null : g.meta.label,
      family: g.meta.family,
      merged_pull_requests: merges ? g.merged : null,
      merged_changes: merges ? changesOf(g.merged) : null,
    }))
  }
  const entries = slots.flatMap((at, i) => emit(at, i + 1))
  const all = slots.flatMap((_, i) => (inProject ? facts : []).map((f) => ({ f, sums: sumsOf(f, i + 1) })))
  const counts = all.reduce((sum, a) => addCounts(sum, a.sums), noCounts)
  const totals = publicSums(counts)
  const merged = inProject ? facts.reduce((sum, f) => sum + f.merged, 0) : 0
  const grouped = group === '' ? null : (group as NonNullable<Schemas['UsageReport']['group_by']>)

  const keys = new Map<string, { meta: ReturnType<typeof keyOf>; sums: UsageCounts; merged: number }>()
  for (const { f, sums } of group === '' ? [] : all) {
    const meta = keyOf(f)
    const found = keys.get(meta.key)
    keys.set(meta.key, {
      meta,
      sums: found ? addCounts(found.sums, sums) : sums,
      merged: 0,
    })
  }
  for (const f of group === '' || !inProject ? [] : facts) keys.get(keyOf(f).key)!.merged += f.merged
  const groups = [...keys.values()].map((g) => ({
    ...publicSums(g.sums),
    ...g.meta,
    merged_pull_requests: merges ? g.merged : null,
    merged_changes: merges ? changesOf(g.merged) : null,
  }))

  // The period before read less from the cache, so the share of the range is higher. It is only there
  // without a split, as are the averages and the failed or repeated runs.
  const before = publicSums({ ...counts, cache_read_tokens: Math.round(counts.cache_read_tokens / 2) })
  const per = (value: number, count: number) => (count > 0 ? value / count : null)
  const tokens =
    counts.input_tokens + counts.output_tokens + counts.cache_read_tokens + counts.cache_creation_tokens
  const averages =
    group === ''
      ? {
          tokens_per_run: per(tokens, counts.runs),
          cost_usd_per_run: per(counts.cost_usd, counts.runs),
          tokens_per_merged_pull_request: per(tokens, merged),
          cost_usd_per_merged_pull_request: per(counts.cost_usd, merged),
        }
      : null
  const failed =
    group === ''
      ? {
          runs: counts.runs > 0 ? 2 : 0,
          cost_usd: counts.cost_usd / 10,
          cost_share: counts.cost_usd > 0 ? 0.1 : null,
        }
      : null
  const previous = (from: string, to: string) => (group === '' ? { from, to, totals: before } : null)
  if (series) {
    return {
      from: url.searchParams.get('from') ?? '',
      to: new Date(end).toISOString(),
      bucket: (url.searchParams.get('bucket') ?? '1h') as Schemas['UsageSeries']['bucket'],
      group_by: grouped,
      points: entries.map(({ at, ...rest }) => ({ ...rest, start: new Date(at).toISOString() })),
      totals,
      merged_pull_requests: merged,
      merged_changes: changesOf(merged),
      groups,
      previous: previous(new Date(end - 30 * 86_400_000).toISOString(), url.searchParams.get('from') ?? ''),
      averages,
      failed_or_repeated: failed,
    }
  }
  return {
    from: url.searchParams.get('from') ?? '',
    to: url.searchParams.get('to') ?? '',
    group_by: grouped,
    approximate: true,
    rows: entries.map(({ at, ...rest }) => ({ ...rest, day: new Date(at).toISOString().slice(0, 10) })),
    totals,
    merged_pull_requests: merged,
    merged_changes: changesOf(merged),
    groups,
    previous: previous('2026-06-01', '2026-08-29'),
    averages,
    failed_or_repeated: failed,
  }
}

function task(n: number, title: string, extra: Partial<Schemas['Task']>): Schemas['Task'] {
  return {
    id: id(100 + n),
    number: n,
    project_id: project.id,
    workflow_id: workflow.id,
    workflow_revision: 1,
    description_locked: false,
    title,
    description: `The text of task ${n}.`,
    priority: 'normal',
    priority_group: null,
    ask_level: 'everything',
    branch: `windkraft/${n}`,
    branch_pushed: false,
    state: 'active',
    step_key: null,
    step_status: null,
    current_run_id: null,
    attention_reason: null,
    attention_level: null,
    runner_id: null,
    created_by: 'user',
    target_release: null,
    released_in: null,
    runners_not_ready: [],
    waits_for_paused_runner: false,
    waits_with_unpushed_work: false,
    blocked_by: [],
    blocking: [],
    blocked_by_indirect: [],
    report_count: 1,
    reports: [],
    hold: null,
    no_reaction_since: null,
    actions: ['defer', 'cancel'],
    updated_at: '2026-12-17T09:00:00Z',
    created_at: '2026-12-16T09:00:00Z',
    handover: emptyHandover(),
    ...extra,
  } satisfies Schemas['Task']
}

// The handover of a task no run has worked on. `view` adds the runner and the pull request.
function emptyHandover(): Schemas['TaskHandover'] {
  return {
    runner_id: null,
    lease: 0,
    last_step: null,
    pushed_commit: null,
    usage: null,
    pull_request_url: null,
    release_url: null,
    deployment_url: null,
    rules: null,
  }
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
      branch: 'fix/login-redirect',
      branch_pushed: true,
      state: 'needs_attention',
      step_key: 'plan',
      // An agent filed it: a cancel may say why.
      created_by: 'agent',
      attention_reason: 'run_failed',
      attention_detail: 'The agent exited with code 2.',
      // The full record. Task 1 and the others have the empty one.
      runner_id: id(2),
      runner_name: 'build-host',
      pull_request_url: 'https://github.com/example/shop/pull/12',
      handover: {
        ...emptyHandover(),
        lease: 3,
        last_step: { key: 'implement', name: 'Implement', finished_at: '2026-12-17T08:30:00Z' },
        pushed_commit: '3f2a9c1d8e7b6a5f4c3d2e1f0a9b8c7d6e5f4a3b',
        usage: {
          cache_share: 50000 / 70000,
          split_requests: 0,
          cost_by_kind: null,
          cache_saved_usd: null,
          runs: 2,
          requests: 40,
          costed_requests: 40,
          estimated_requests: 40,
          input_tokens: 12000,
          output_tokens: 3400,
          cache_read_tokens: 50000,
          cache_creation_tokens: 8000,
          cost_usd: 1.25,
          run_seconds: 720,
        },
        rules: {
          workflow_id: workflow.id,
          workflow_revision: 3,
          release: '0.9.0',
          rules_hash: 'a'.repeat(64),
        },
      },
      actions: ['retry', 'move', 'rebind', 'defer', 'cancel', 'pass_on'],
    }),
    task(3, 'Plan the export', {
      step_key: 'plan_approval',
      step_status: 'waiting_for_person',
      actions: ['respond', 'defer', 'cancel', 'hold'],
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
      actions: ['retry', 'move', 'rebind', 'defer', 'cancel', 'pass_on'],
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
      by_orchestrator: false,
      body,
      created_at: `2026-12-17T09:${String(n).padStart(2, '0')}:00Z`,
    } satisfies Schemas['Comment']
    return code ? { ...comment, code } : comment
  }
  const comments = {
    [id(106)]: [
      {
        ...system(20, 'The requested setting already exists.'),
        task_id: id(106),
        kind: 'result' as const,
        step_key: 'open_pr',
        step_name: 'Open PR',
        outcome: 'verified_empty',
      },
    ],
    [id(101)]: [
      system(1, 'The run stopped at a usage limit. It starts again after the pause.', 'usage_limit'),
      system(2, 'A note of a kind the app does not know.', 'a_future_code'),
      system(3, 'A note without a code.'),
      system(4, 'The agent exited with code 2.', 'run_repeated'),
      system(
        11,
        'The runner of the task is gone. The task continues on another runner from the pushed branch.',
        'runner_released',
      ),
      system(5, 'The step changed. The task entered it again.', 'step_changed'),
      system(
        6,
        'The result named new tasks or suggestions. A triage step cannot create work, so they were ignored.',
        'work_ignored',
      ),
      system(7, '#7: Split the importer', 'task_created'),
      system(8, 'skill: #8 in shop-api: Add a lint rule', 'suggestion_task'),
      system(9, 'A hint about naming.', 'suggestion_note'),
      system(14, '#3: Plan the export', 'likely_duplicate'),
      system(10, 'The provider account "claude-opus" does not exist.', 'needs_attention.step_missing'),
      system(
        12,
        'Review keeps its approval: the hand-written change of the branch is unchanged.',
        'approval_kept',
      ),
      system(
        13,
        'The hand-written change of the branch, or a line next to it, changed after it was approved. A changed line from the default branch is enough. It is reviewed again, starting at Review.',
        'approval_outdated',
      ),
      system(
        14,
        'The value of the variable A_VARIABLE_WITH_A_VERY_LONG_NAME_THAT_HAS_NO_PLACE_TO_BREAK_AT_ALL_ANYWHERE of the runner build-01 was in the terminal output. Replace it.',
        'secret_caught',
      ),
      system(15, '#9: Cache the order list', 'report_added'),
      system(16, '#99: There is no such task.', 'report_ignored'),
      system(17, '#3: Plan the export', 'closed_as_duplicate'),
      system(18, 'Other tasks wait for this one.', 'duplicate_not_closed'),
      system(19, 'octocat', 'reopened'),
      system(20, 'octocat', 'retried'),
      system(21, 'octocat', 'moved'),
      system(22, '2/10', 'conflict_return'),
      system(
        23,
        'build-runner-with-a-very-long-name-that-has-no-place-to-break-at-all-anywhere-01',
        'work_kept_on_runner',
      ),
    ],
  }
  const published = new Map<string, string>()
  return {
    tagCheck: noTagCheck(),
    tasks,
    comments,
    opinions: {} as Record<string, Schemas['OpinionRound'][]>,
    published,
    seen: new Set<string>(),
    nextNumber: 7,
    nextId: 5000,
    notifyOrchestrator: false,
    secrets: [],
    quietHours: null,
    awayUntil: null,
  }
}

let state = fresh()

/** A test can switch to another person without a new sign-in. */
let otherUser = false

const decisions = createDecisions()
const sessions = createSessions({ cookieName })
const reviews = createMockReviews()

const orchestrator = createOrchestrator(user)
const chat = createChat(user)

const admin = createAdmin({
  project,
  workflow,
  runner,
  openTasks: () => state.tasks.some((t) => t.state !== 'done' && t.state !== 'canceled'),
})

// The open event streams. A test counts them and pushes an event to them.
const streams = new Set<ServerResponse>()

const summary = (t: Schemas['Task']): Schemas['TaskSummary'] => {
  const { description: _d, actions: _a, pending_request: _p, created_at: _c, ...rest } = view(t)
  const { blocking: _b, blocked_by_indirect: _i, reports: _r, duplicate_of: _o, ...short } = rest
  return short
}

// A task as another one links to it.
const reference = (t: Schemas['Task']): Schemas['TaskReference'] => ({
  id: t.id,
  number: t.number,
  project_id: t.project_id,
  title: t.title,
  state: t.state,
})

// Closes `t` as a duplicate of `original`, as the triage does.
function closeAsDuplicate(t: Schemas['Task'], original: Schemas['Task']) {
  Object.assign(t, {
    state: 'canceled',
    step_key: 'triage',
    step_status: null,
    current_run_id: null,
    pending_request: null,
    actions: ['reopen'],
    duplicate_of: reference(original),
  })
  original.reports = [
    { task: reference(t), duplicate: true, created_at: new Date().toISOString() },
    ...original.reports,
  ]
  original.report_count = original.reports.length + 1
  ;(state.comments[original.id] ??= []).push({
    id: id(state.nextId++),
    task_id: original.id,
    kind: 'system',
    by_orchestrator: false,
    code: 'reported_again',
    body: `#${t.number}: ${t.title}\n\nThe list repeats the last row.`,
    created_at: new Date().toISOString(),
  } satisfies Schemas['Comment'])
}

// A link as the API shows it, with the other task as it is now.
const link = (
  t: Schemas['Task'],
  by: Schemas['TaskCreator'],
  waived: boolean,
): Schemas['TaskDependency'] => ({
  id: t.id,
  number: t.number,
  project_id: t.project_id,
  title: t.title,
  state: t.state,
  pull_request_url: t.pull_request_url ?? null,
  created_by: by,
  waived,
})

// The task with the links in both directions and the open tasks behind the direct ones.
function view(t: Schemas['Task']): Schemas['Task'] {
  const current = (l: Schemas['TaskDependency']) => {
    const other = findTask(l.id)
    return other ? link(other, l.created_by, l.waived) : l
  }
  const open = (task: Schemas['Task']) =>
    task.blocked_by.map(current).filter((l) => !l.waived && l.state !== 'done')
  const seen = new Set(open(t).map((l) => l.id))
  const behind: Schemas['TaskDependency'][] = []
  const queue = [...seen]
  for (let next = queue.shift(); next; next = queue.shift()) {
    const other = findTask(next)
    for (const l of other ? open(other) : []) {
      if (seen.has(l.id)) continue
      seen.add(l.id)
      behind.push(l)
      queue.push(l.id)
    }
  }
  const now = (r: Schemas['TaskReference']) => {
    const other = findTask(r.id)
    return other ? reference(other) : r
  }
  return {
    ...t,
    handover: { ...t.handover, runner_id: t.runner_id ?? null, pull_request_url: t.pull_request_url ?? null },
    duplicate_of: t.duplicate_of ? now(t.duplicate_of) : t.duplicate_of,
    reports: t.reports.map((r) => ({ ...r, task: now(r.task) })),
    blocked_by: t.blocked_by.map(current),
    blocked_by_indirect: behind,
    blocking: state.tasks.flatMap((other) =>
      other.blocked_by.filter((l) => l.id === t.id).map((l) => link(other, l.created_by, l.waived)),
    ),
  }
}

// Replaces the links of a task, or refuses them: a canceled or unknown task, or a cycle.
function setLinks(t: Schemas['Task'], ids: string[]): Answer | null {
  const refuse = (code: Schemas['FieldErrorCode'], detail: string) =>
    problem(400, 'validation_failed', { errors: [{ field: 'blocked_by', code, detail }] })
  const links: Schemas['TaskDependency'][] = []
  for (const other of ids) {
    const found = findTask(other)
    if (!found) return refuse('unknown_task', other)
    if (found.state === 'canceled') return refuse('task_canceled', `#${found.number}`)
    const paths = [[found]]
    for (let path = paths.shift(); path; path = paths.shift()) {
      const last = path.at(-1)!
      if (last.id === t.id) {
        return refuse('dependency_cycle', [t, ...path].map((item) => `#${item.number}`).join(' → '))
      }
      for (const l of last.blocked_by) {
        const next = findTask(l.id)
        if (next && !path.includes(next)) paths.push([...path, next])
      }
    }
    links.push(t.blocked_by.find((l) => l.id === other) ?? link(found, 'user', false))
  }
  t.blocked_by = links
  if (links.length === 0) t.actions = t.actions.filter((a) => a !== 'start_anyway')
  return null
}

// The search of the server: every word in the title or the description, without regard to case.
// The task with the number comes first, then the tasks with all words in the title, then the rest.
function searchTasks(tasks: Schemas['Task'][], q: string): Schemas['Task'][] {
  const words = q.toLowerCase().split(/\s+/).filter(Boolean)
  if (words.length === 0) return tasks
  const digits = words.length === 1 ? /^#?(\d+)$/.exec(words[0]!)?.[1] : undefined
  if (digits) words[0] = digits
  const rank = (t: Schemas['Task']) => {
    if (digits && t.number === Number(digits)) return 0
    if (words.every((w) => t.title.toLowerCase().includes(w))) return 1
    const text = `${t.title}\n${t.description}`.toLowerCase()
    return words.every((w) => text.includes(w)) ? 2 : null
  }
  return tasks
    .map((t) => ({ t, rank: rank(t) }))
    .filter((m): m is { t: Schemas['Task']; rank: number } => m.rank !== null)
    .sort((a, b) => a.rank - b.rank)
    .map((m) => m.t)
}

const page = <T>(items: T[], extra: Record<string, unknown> = {}) => ({ items, next_cursor: null, ...extra })
const waiting = () => state.tasks.filter((t) => t.pending_request || t.state === 'needs_attention')

/** A caught secret of a run, of task `number` or of a chat without one. */
function catchSecret(source: Schemas['SecretSource'], name: string, number: number): Schemas['InboxItem'] {
  const t = number > 0 ? byNumber(number) : null
  const item: Schemas['InboxItem'] = {
    id: id(900 + state.secrets.length),
    kind: 'secret',
    audience: 'person',
    level: 'urgent',
    task: t ? summary(t) : null,
    project_name: t ? project.name : null,
    secret: { source, name, runner: runner.name, caught_at: '2026-12-17T07:00:00Z' },
    reason: 'secret_caught',
    human_kind: null,
    proposal: null,
    open_proposals: 0,
    waiting_since: '2026-12-17T07:00:00Z',
  }
  state.secrets.push({ item, closed: false })
  return item
}

function closeSecret(secretId: string, resolution: unknown): Answer {
  const found = state.secrets.find((s) => s.item.id === secretId)
  if (!found) return problem(404, 'not_found')
  if (found.closed) return problem(409, 'invalid_state', null)
  if (resolution === 'not_a_login' && found.item.secret?.source !== 'pattern')
    return problem(400, 'validation_failed', { errors: [{ field: 'resolution', code: 'out_of_range' }] })
  found.closed = true
  return { status: 204 }
}

/** As the server: with the orchestrator off everything waits for a person. */
function inbox(audience: string | null): Schemas['InboxList'] {
  const open = orchestrator.proposals()
  const rows: Schemas['InboxItem'][] = waiting().map((t) => {
    const next = orchestrator.isOff()
      ? 'person'
      : (t.attention_audience ?? (t.pending_request ? 'person' : 'orchestrator'))
    return {
      id: t.id,
      kind: 'task',
      secret: null,
      audience: next,
      level: t.attention_level ?? 'important',
      task: summary(t),
      project_name: project.name,
      proposal: null,
      open_proposals: open.filter((p) => p.task?.id === t.id).length,
      reason: t.pending_request ? 'human_step' : 'needs_attention',
      human_kind: t.pending_request?.kind ?? null,
      waiting_since: '2026-12-17T08:00:00Z',
    }
  })
  // A proposal on a task that waits for a person adds no item of its own.
  const counted = new Set(rows.filter((row) => row.audience === 'person').map((row) => row.id))
  const proposed: Schemas['InboxItem'][] = open
    .filter((p) => !p.task || !counted.has(p.task.id))
    .map((p) => {
      const t = p.task ? findTask(p.task.id) : undefined
      return {
        id: p.id,
        kind: 'proposal',
        secret: null,
        audience: 'person',
        level: 'important',
        task: t ? summary(t) : null,
        project_name: t ? project.name : null,
        proposal: p,
        open_proposals: 1,
        reason: 'proposal',
        human_kind: null,
        waiting_since: p.created_at,
      }
    })
  // Caught secrets wait for a person, rank as urgent and stand first here.
  const secrets = state.secrets.filter((s) => !s.closed).map((s) => s.item)
  const all = [...secrets, ...rows, ...proposed]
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

const byNumber = (n: number) => state.tasks.find((t) => t.number === n) as Schemas['Task']

function findTask(taskId: string): Schemas['Task'] | undefined {
  return state.tasks.find((t) => t.id === taskId)
}

function renewRequest(t: Schemas['Task']) {
  if (t.pending_request) t.pending_request = { ...t.pending_request, id: id(state.nextId++) }
}

function respond(t: Schemas['Task'], input: Schemas['HumanResponse']): Answer {
  const request = t.pending_request
  if (!request || request.id !== input.request_id)
    return problem(409, 'conflict', 'The request is not the pending request of the task')
  const missing: Schemas['FieldError'][] = []
  if (input.outcome === 'reject' && !input.comment) missing.push({ field: 'comment', code: 'required' })
  if (request.kind === 'answers') {
    for (const question of request.questions ?? []) {
      const given = input.answers?.find((a) => a.question_id === question.id)
      if (given?.decide_yourself || (!given && input.decide_all_open)) continue
      const choice = question.kind === 'single' || question.kind === 'multiple'
      const none = question.kind === 'multiple' && (given?.none_selected || given?.answer?.trim())
      if (!(choice ? given?.selected?.length || none : given?.answer)) {
        missing.push({ field: `answers.${question.id}`, code: 'required' })
      }
    }
  }
  if (missing.length > 0) return problem(422, 'validation_failed', { errors: missing })
  t.pending_request = null
  t.step_status = 'running'
  t.actions = ['defer', 'cancel']
  t.updated_at = new Date().toISOString()
  const list = (state.comments[t.id] ??= [])
  list.push({
    id: id(state.nextId++),
    task_id: t.id,
    kind: 'response',
    by_orchestrator: false,
    user,
    step_key: t.step_key ?? null,
    step_name: workflow.steps.find((s) => s.key === t.step_key)?.name ?? null,
    outcome: input.outcome,
    body: input.comment ?? '',
    created_at: new Date().toISOString(),
  } satisfies Schemas['Comment'])
  return { status: 200, body: t }
}

/**
 * The body of `/v1/runs/statistics`: a step with enough cases for percentages, and one with too few. A
 * filter on an account or a runner leaves the findings out.
 */
function statisticsBody(url: URL): Schemas['RunStatistics'] {
  const by = (url.searchParams.get('group_by') ?? 'step') as Schemas['StatisticsGroupBy']
  const none = noUsage
  const zero = (n: number) => (none ? 0 : n)
  const cost = (
    runs: number,
    seconds: number,
    usd: number,
    share: number | null,
    reported = runs,
  ): Schemas['RepeatCost'] => ({
    runs: zero(runs),
    run_seconds: zero(seconds),
    run_seconds_share: share,
    runs_with_usage: zero(reported),
    cost_usd: zero(usd),
    cost_share: share,
  })
  const numbers = (cases: number, passed: number): Schemas['StatisticsNumbers'] => {
    const share = !none && cases >= 10 ? passed / cases : null
    return {
      returns: {
        total: zero(3),
        finding: zero(1),
        red_check: 0,
        conflict: zero(2),
        other: 0,
        not_recorded: 0,
      },
      first_pass: { cases: zero(cases), passed: zero(passed), share },
      rounds: null,
      runs: zero(cases),
      runs_with_usage: zero(cases),
      failed_runs: zero(1),
      failed_share: share === null ? null : 1 / cases,
      repeated: {
        total: cost(3, 5400, 4.5, share === null ? null : 0.25, 2),
        another_round: cost(2, 3600, 3, null),
        after_failure: cost(1, 1800, 0, null, 0),
      },
    }
  }
  const rounds: Schemas['TaskRoundSummary'] = {
    tasks: zero(4),
    first_pass: zero(2),
    first_pass_share: null,
    median: null,
    slowest_tenth: null,
  }
  const keys: Record<Schemas['StatisticsGroupBy'], [string, string][]> = {
    step: [
      ['implement', 'Implement'],
      ['review', 'Review'],
    ],
    project: [
      [project.id, project.name],
      ['0192f0a0-0000-7000-8000-0000000009fe', 'docs'],
    ],
    agent_type: [
      ['claude', 'claude'],
      ['codex', 'codex'],
    ],
    model: [
      ['opus', 'opus'],
      ['@none', ''],
    ],
  }
  const groups = keys[by].map(([key, label], i) => ({
    key,
    label,
    ...(i === 0 ? numbers(12, 9) : numbers(3, 2)),
    rounds: by === 'step' ? null : rounds,
  }))
  const filtered = url.searchParams.has('account') || url.searchParams.has('runner')
  return {
    from: url.searchParams.get('from')!,
    to: url.searchParams.get('to')!,
    group_by: by,
    totals: { ...numbers(15, 11), rounds, automatic_returns: zero(2) },
    groups: none ? [] : groups,
    failures: {
      by_reason: none ? [] : [{ reason: 'timeout', runs: 1 }],
      by_runner: none ? [] : [{ runner_id: runner.id, name: runner.name, runs: 1 }],
    },
    checks: none ? [] : [{ name: 'build', failed: 2, passed_on_repeat: 1 }],
    findings: filtered
      ? null
      : {
          filed: zero(5),
          open: zero(2),
          done: zero(1),
          rejected: { total: zero(2), duplicate: zero(1), not_wanted: zero(1), not_recorded: 0 },
          rejected_share: null,
        },
  }
}

function act(t: Schemas['Task'], action: string, input: Record<string, unknown>): Answer {
  if (!t.actions.includes(action.replace('-', '_') as Schemas['TaskAction'])) {
    return problem(409, 'invalid_state', `The action is not valid in the state ${t.state}`)
  }
  t.updated_at = new Date().toISOString()
  switch (action) {
    case 'hold': {
      const until = input.until_task_id ? findTask(String(input.until_task_id)) : undefined
      t.hold = {
        reason: String(input.reason),
        until_task: until
          ? {
              id: until.id,
              number: until.number,
              project_id: until.project_id,
              title: until.title,
              state: until.state,
            }
          : null,
        held_by: { by_orchestrator: false, user },
        created_at: t.updated_at,
      }
      t.actions = t.actions.map((a) => (a === 'hold' ? 'end_hold' : a))
      break
    }
    case 'end-hold':
      t.hold = null
      t.actions = t.actions.map((a) => (a === 'end_hold' ? 'hold' : a))
      break
    case 'start-anyway':
      t.blocked_by = t.blocked_by.map((l) => ({ ...l, waived: true }))
      t.actions = ['defer', 'cancel']
      break
    case 'pass-on':
      t.attention_audience = 'person'
      t.person_reason = 'passed_on'
      t.passed_on_reason = String(input.reason)
      t.actions = t.actions.filter((a) => a !== 'pass_on')
      break
    case 'reopen': {
      const original = t.duplicate_of ? findTask(t.duplicate_of.id) : undefined
      if (original) {
        original.reports = original.reports.filter((r) => r.task.id !== t.id)
        original.report_count = original.reports.length + 1
      }
      t.duplicate_of = null
      t.state = 'backlog'
      t.actions = ['activate', 'cancel', 'hold']
      break
    }
    case 'cancel':
      t.cancel_reason = (input.reason as Schemas['CancelReason'] | undefined) ?? null
      t.state = 'canceled'
      t.actions = ['reopen']
      t.pending_request = null
      break
    case 'defer':
      t.state = 'backlog'
      t.actions = ['activate', 'cancel', 'hold']
      break
    case 'activate':
      t.hold = null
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
  return { status: 200, body: view(t) }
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
  if (path === '/v1/instance') {
    // An older server knows no such path and answers 401 to a person without a session.
    if (instance.status !== 200) return problem(instance.status, 'unauthenticated')
    return { status: 200, body: { label: instance.label, color: instance.color } }
  }
  if (!signedIn) return problem(401, 'unauthenticated')
  if (path === '/v1/me')
    return {
      status: 200,
      body: {
        ...(otherUser ? { ...user, id: id(2), github_login: 'hubot', name: 'Hubot' } : user),
        server_version: '1.2.3',
      },
    }
  if (path === '/v1/me/notifications') {
    if (method === 'PUT') {
      state.notifyOrchestrator = input.include_orchestrator === true
      state.quietHours = input.quiet_hours ?? null
      state.awayUntil = input.away_until ?? null
      return { status: 204 }
    }
    return {
      status: 200,
      body: {
        include_orchestrator: state.notifyOrchestrator,
        quiet_hours: state.quietHours,
        away_until: state.awayUntil,
      },
    }
  }
  if (path === '/v1/inbox') return { status: 200, body: inbox(url.searchParams.get('audience')) }
  const secretClose = /^\/v1\/inbox\/secrets\/([^/]+)\/close$/.exec(path)
  if (secretClose && method === 'POST') return closeSecret(secretClose[1] ?? '', input.resolution)
  if (path === '/v1/inbox/done' && method === 'GET') return { status: 200, body: inboxDone() }
  if (path === '/v1/inbox/done/acknowledge' && method === 'POST') {
    for (const t of state.tasks) if (t.state === 'done') state.seen.add(t.id)
    return { status: 204 }
  }
  const chatAnswer = chat.route(method, path, url.searchParams, input, orchestrator.isOff())
  if (chatAnswer) return chatAnswer
  const orchestratorAnswer = orchestrator.route(method, path, url.searchParams, input)
  if (orchestratorAnswer) return orchestratorAnswer
  const decisionAnswer = method === 'GET' ? decisions.route(path, url.searchParams, project.id) : null
  if (decisionAnswer) return decisionAnswer
  const adminAnswer = admin.route(method, path, url, input, raw)
  // The counts of tasks come from the tasks of this mock, everything else of the scheduler from the admin part.
  if (adminAnswer && path === '/v1/scheduler' && adminAnswer.status === 200) {
    const count = (...statuses: Schemas['StepStatus'][]) =>
      state.tasks.filter((t) => t.step_status && statuses.includes(t.step_status)).length
    const scheduler = adminAnswer.body as Schemas['Scheduler']
    // As the server: a task held by a dependency waits for no slot.
    const held = state.tasks.filter((t) => t.actions.includes('start_anyway')).length
    return {
      status: 200,
      body: {
        ...scheduler,
        waiting: count('waiting') - held,
        running_tasks: count('running', 'checking'),
      },
    }
  }
  if (adminAnswer) return adminAnswer
  const reviewAnswer = reviews.route(method, path, input)
  if (reviewAnswer) return reviewAnswer
  const sessionAnswer = sessions.route(method, path, url, input)
  if (sessionAnswer) return sessionAnswer
  const taskUsage = /^\/v1\/tasks\/[^/]+\/usage$/.exec(path)
  if (taskUsage && method === 'GET') {
    const none = publicSums(noCounts)
    // Task 2 has runs, so its block shows the briefs, the plugins and the skills.
    if (path.includes(id(102))) {
      const implement = {
        ...noCounts,
        runs: 6,
        requests: 12,
        costed_requests: 10,
        run_seconds: 180,
        input_tokens: 1200,
        output_tokens: 240,
        cache_creation_tokens: 300,
        cache_read_tokens: 1500,
        cost_usd: 2.5,
      }
      const review = {
        ...noCounts,
        runs: 2,
        requests: 4,
        costed_requests: 4,
        estimated_requests: 4,
        run_seconds: 60,
        input_tokens: 600,
        output_tokens: 120,
        cache_creation_tokens: 400,
        cache_read_tokens: 3000,
        cost_usd: 1.25,
      }
      const total = publicSums(addCounts(implement, review))
      return {
        status: 200,
        body: {
          total,
          limits_effective: {
            tokens: 5000,
            used_tokens: 4700,
            runs: 8,
            used_runs: total.runs,
            cost_usd: 4,
            used_cost_usd: total.cost_usd,
            run_seconds: 180,
            used_run_seconds: total.run_seconds,
          },
          steps: [
            {
              step_key: 'implement',
              step_name: 'Implement',
              live_runs: 0,
              sums: publicSums(implement),
              brief: { runs: 4, average_bytes: 40960, largest_bytes: 49152 },
            },
            { step_key: 'review', step_name: 'Review', live_runs: 0, sums: publicSums(review) },
          ],
          plugins: { runs: 4, names: ['conventions@example', longSkill] },
          skills: { runs: 8, names: [] },
        } satisfies Schemas['TaskUsage'],
      }
    }
    return { status: 200, body: { total: none, steps: [] } satisfies Schemas['TaskUsage'] }
  }
  if (path === '/v1/usage/summary' && method === 'GET') return { status: 200, body: mockSummary() }
  // The usage: three buckets that end at the time of the mock, or three days. `group_by`, `project` and
  // `account` work on the facts below, so the usage page shows models, agent programs and accounts.
  if ((path === '/v1/usage/series' || path === '/v1/usage') && method === 'GET') {
    return { status: 200, body: usageBody(url, path === '/v1/usage/series') }
  }
  if (path === '/v1/usage/external' && method === 'GET') return { status: 200, body: externalBody(url) }
  if (
    /^\/v1\/activity\/(today|tasks|resources|reading|limits|orchestrator)$/.test(path) &&
    method === 'GET'
  ) {
    return {
      status: 200,
      body: url.pathname === '/v1/activity/limits' ? limitBody(url) : activityBody(url),
    }
  }
  if (path === '/v1/runs/statistics' && method === 'GET') return { status: 200, body: statisticsBody(url) }
  if (path === '/v1/runs/statistics/tasks' && method === 'GET') {
    const items = state.tasks.slice(0, 2).map((t, i) => ({
      id: t.id,
      number: t.number,
      title: t.title,
      state: t.state,
      project_id: t.project_id,
      project_name: project.name,
      count: 2 - i,
      last_at: '2026-12-17T09:00:00Z',
    }))
    return { status: 200, body: { total: 3, tasks: 2, items } satisfies Schemas['StatisticsTaskList'] }
  }
  // Only the running task was sent back.
  const rounds = /^\/v1\/tasks\/([^/]+)\/rounds$/.exec(path)
  if (rounds && method === 'GET') {
    const found = findTask(rounds[1] ?? '')
    if (!found) return problem(404, 'not_found')
    const result = (state.comments[found.id] ?? []).find((c) => c.kind === 'result')
    const returns: Schemas['TaskReturn'][] =
      found.number === 1
        ? [
            {
              at: '2026-12-17T08:00:00Z',
              step_key: 'review',
              step_name: 'Review',
              target_step_key: 'implement',
              target_step_name: 'Implement',
              reason: 'red_check',
              red_checks: ['build'],
              comment_id: result?.id ?? id(4999),
            },
          ]
        : []
    return { status: 200, body: { rounds: 1 + returns.length, returns } satisfies Schemas['TaskRounds'] }
  }
  if ((path === '/v1/runs/activity' || path === '/v1/runs/endings') && method === 'GET') {
    return { status: 200, body: runReportBody(url) }
  }
  if (path === '/v1/releases' && method === 'GET') {
    const own = admin.projects().find((p) => p.id === project.id && !p.archived)
    return {
      status: 200,
      body: own
        ? allReleaseList(state.tasks, state.published, own, summary)
        : { items: [], next_cursor: null },
    }
  }
  // A further project has no release.
  const further = /^\/v1\/projects\/([^/]+)\/releases$/.exec(path)
  if (further && further[1] !== project.id && admin.projects().some((p) => p.id === further[1])) {
    return { status: 200, body: { items: [], next_cursor: null } }
  }
  const releases = new RegExp(`^/v1/projects/${project.id}/releases(?:/([^/]+))?(/publish|/check)?$`).exec(
    path,
  )
  if (releases) {
    const [, release, publishing] = releases
    if (publishing === '/check' && method === 'POST') {
      state.tagCheck = { ...noTagCheck(), state: 'pending' }
    }
    if (publishing === '/publish' && method === 'POST') {
      const at = typeof input.published_at === 'string' ? input.published_at : new Date().toISOString()
      if (Date.parse(at) > Date.now()) {
        return problem(400, 'validation_failed', {
          errors: [{ field: 'published_at', code: 'out_of_range' }],
        })
      }
      publish(state.tasks, state.published, release ?? '', at)
    }
    return {
      status: 200,
      body: release
        ? releaseDetail(state.tasks, state.published, release, summary, state.tagCheck)
        : releaseList(state.tasks, state.published, summary),
    }
  }
  if (path === '/v1/tasks/target-release' && method === 'POST') {
    const { task_ids, target_release } = input as unknown as Schemas['SetTargetRelease']
    const found = task_ids.map((taskId) => findTask(taskId))
    if (found.some((t) => !t)) return problem(404, 'not_found')
    for (const t of found) t!.target_release = target_release
    return { status: 200, body: { items: found.map((t) => summary(t!)) } }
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
    const board: Schemas['Board'] = { project_id: project.id, workflow_id: workflow.id, columns }
    const q = url.searchParams.get('q')
    if (q) {
      const matches = searchTasks(state.tasks, q)
      let shown = 0
      board.columns = columns.map((column) => {
        const tasks = column.tasks.filter((t) => matches.some((m) => m.id === t.id))
        shown += tasks.length
        return { ...column, tasks, count: tasks.length }
      })
      board.hidden_matches = matches.length - shown
    }
    return { status: 200, body: board }
  }

  if (path === '/v1/tasks' && method === 'GET') {
    const wanted = url.searchParams.get('state')?.split(',')
    const release = url.searchParams.get('release')
    const steps = url.searchParams.get('step_status')?.split(',')
    const q = url.searchParams.get('q') ?? ''
    const matches = searchTasks(state.tasks, q)
    const items = matches
      .filter((t) => !steps || steps.includes(t.step_status ?? ''))
      .filter((t) => !release || inRelease(t, state.published, release))
      .filter((t) => !wanted || wanted.includes(t.state))
      .map(summary)
    return { status: 200, body: page(items, q ? { hidden_matches: matches.length - items.length } : {}) }
  }
  if (path === '/v1/tasks' && method === 'POST') {
    const errors: Schemas['FieldError'][] = []
    if (!input.title) errors.push({ field: 'title', code: 'required' })
    if (!input.project_id) errors.push({ field: 'project_id', code: 'required' })
    if (errors.length > 0) return problem(422, 'validation_failed', { errors: errors })
    const created = task(state.nextNumber, String(input.title), {
      id: id(state.nextId++),
      description: String(input.description ?? ''),
      priority: (input.priority as Schemas['Priority']) ?? 'normal',
      ask_level: (input.ask_level as Schemas['AskLevel'] | undefined) ?? project.default_ask_level,
      ...(typeof input.workflow_id === 'string' ? { workflow_id: input.workflow_id } : {}),
      ...(typeof input.branch === 'string' ? { branch: input.branch } : {}),
      ...(typeof input.target_release === 'string' ? { target_release: input.target_release } : {}),
      state: input.state === 'backlog' ? 'backlog' : 'new',
      actions: input.state === 'backlog' ? ['activate', 'cancel', 'hold'] : ['defer', 'cancel'],
    })
    const refused = setLinks(created, (input.blocked_by as string[] | undefined) ?? [])
    if (refused) return refused
    // The server compares titles by trigrams. The mock names an open task with the same title.
    const open = ['new', 'backlog', 'active', 'needs_attention']
    const same = state.tasks.find((t) => t.title === created.title && open.includes(t.state))
    state.nextNumber += 1
    state.tasks.unshift(created)
    if (!same) return { status: 201, body: view(created) }
    const { id: sameId, number, project_id, title, state: sameState } = same
    const likely_duplicate = { id: sameId, number, project_id, title, state: sameState }
    return { status: 201, body: { ...view(created), likely_duplicate } }
  }

  const one = /^\/v1\/tasks\/([^/]+)(?:\/([a-z-]+))?$/.exec(path)
  if (one) {
    const found = findTask(one[1] ?? '')
    if (!found) return problem(404, 'not_found')
    const action = one[2]
    if (!action && method === 'GET') return { status: 200, body: view(found) }
    if (!action && method === 'PATCH') {
      if (input.title === 'Break the server') return problem(500, 'internal')
      if (input.title === '')
        return problem(422, 'validation_failed', { errors: [{ field: 'title', code: 'required' }] })
      const { blocked_by, ...changes } = input
      if (
        found.description_locked &&
        changes.description !== undefined &&
        changes.description !== found.description
      )
        return problem(
          409,
          'invalid_state',
          'Reject the concept first: its description cannot change while it waits for approval',
        )
      if (blocked_by) {
        const refused = setLinks(found, blocked_by as string[])
        if (refused) return refused
      }
      // Like the server: an approval counts for the text that was seen.
      const newText =
        (changes.title !== undefined && changes.title !== found.title) ||
        (changes.description !== undefined && changes.description !== found.description)
      Object.assign(found, changes)
      if (newText && found.pending_request?.kind === 'approval') renewRequest(found)
      return { status: 200, body: view(found) }
    }
    if (action === 'hold' && method === 'DELETE') return act(found, 'end-hold', input)
    if (action === 'respond') return respond(found, input as unknown as Schemas['HumanResponse'])
    if (action === 'comments') {
      const list = (state.comments[found.id] ??= [])
      if (method === 'GET') return { status: 200, body: page(list) }
      const comment = {
        id: id(state.nextId++),
        task_id: found.id,
        kind: 'comment',
        by_orchestrator: false,
        user,
        body: String(input.body ?? ''),
        created_at: new Date().toISOString(),
      } satisfies Schemas['Comment']
      list.push(comment)
      return { status: 201, body: comment }
    }
    if (action === 'opinions') {
      const rounds = (state.opinions[found.id] ??= [])
      if (method === 'GET') return { status: 200, body: page(rounds) }
      const models = (input.models ?? []) as Schemas['RunChoice'][]
      const round = {
        id: id(state.nextId++),
        task_id: found.id,
        state: 'running',
        stage: 'opinions',
        for_approval: false,
        requested_by: user,
        by_orchestrator: false,
        opinions: models.map((run, i) => ({
          number: i + 1,
          run,
          state: 'pending',
          left_out: null,
          text: null,
          detail: null,
          session_id: null,
          reaction_run: null,
          cost_usd: null,
        })),
        agreed: [],
        disputed: [],
        recommendation: null,
        decision: null,
        summary_runs: [],
        cost_usd: null,
        failure_detail: null,
        created_at: new Date().toISOString(),
        finished_at: null,
      } satisfies Schemas['OpinionRound']
      rounds.unshift(round)
      return { status: 201, body: round }
    }
    if (action === 'acknowledge' && method === 'POST') {
      if (found.state !== 'done') return problem(409, 'invalid_state', 'The task is not done')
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
  response.setHeader(runHeader, run)

  if (method === 'OPTIONS') {
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/health') {
    response.writeHead(200, { 'Content-Type': 'text/plain' }).end('ok')
    return
  }
  if (url.pathname === '/__mock/reset' && method === 'POST') {
    noUsage = false
    externalUsage = false
    state = fresh()
    admin.reset()
    orchestrator.reset()
    chat.reset()
    otherUser = false
    sessions.reset()
    reviews.reset()
    decisions.reset()
    instance = { ...noInstance }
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
  if (url.pathname === '/__mock/secret' && method === 'POST') {
    const query = url.searchParams
    const item = catchSecret(
      (query.get('source') ?? 'github_login') as Schemas['SecretSource'],
      query.get('name') ?? '',
      Number(query.get('task') ?? 0),
    )
    response.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(item))
    return
  }
  // Somebody else closes the secret: the page does not learn of it.
  const closed = /^\/__mock\/close-secret\/([^/]+)$/.exec(url.pathname)
  if (closed && method === 'POST') {
    response.writeHead(closeSecret(closed[1] ?? '', 'replaced').status).end()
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
  if (url.pathname === '/__mock/tag-check' && method === 'POST') {
    state.tagCheck = tagCheck(url.searchParams.get('kind') ?? '', state.tasks)
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/__mock/instance' && method === 'POST') {
    instance = {
      status: Number(url.searchParams.get('status') ?? 200),
      label: url.searchParams.get('label'),
      color: url.searchParams.get('color'),
    }
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/__mock/orchestrator' && method === 'POST') {
    orchestrator.fill()
    response.writeHead(204).end()
    return
  }
  // The conversation with `?mode=` and `?state=`. `&older` adds older messages, `&long` a cut one.
  if (url.pathname === '/__mock/chat' && method === 'POST') {
    const query = url.searchParams
    orchestrator.built(
      (query.get('mode') ?? 'built-in') as Schemas['OrchestratorMode'],
      query.get('state') ?? '',
    )
    orchestrator.outside(
      (query.get('session') ?? 'waiting') as NonNullable<Schemas['Orchestrator']['session']>['state'],
    )
    const discussed = query.get('discuss')
    if (discussed) chat.discuss(discussed)
    else if (!query.has('empty')) {
      chat.fill(orchestrator.performed({ id: id(101), number: 1, project_id: project.id, title: longTitle }))
      if (query.has('older')) chat.older()
      if (query.has('long')) chat.long()
      if (query.has('interrupted')) chat.interrupted()
    }
    response.writeHead(204).end()
    return
  }
  // The next answer to a question, or the next rule that is turned on, is refused.
  if (url.pathname === '/__mock/chat-refuse' && method === 'POST') {
    chat.refuse(url.searchParams.get('detail'))
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/__mock/rules' && method === 'POST') {
    chat.addRules()
    response.writeHead(204).end()
    return
  }
  // The orchestrator stops reacting, for `?cause=`.
  if (url.pathname === '/__mock/silent' && method === 'POST') {
    orchestrator.silent(url.searchParams.get('cause') ?? 'no_call')
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/__mock/opinion-proposals' && method === 'POST') {
    orchestrator.opinions()
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/__mock/backlog-entries' && method === 'POST') {
    orchestrator.backlog()
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/__mock/steering-proposals' && method === 'POST') {
    orchestrator.steering()
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/__mock/orchestrator-off' && method === 'POST') {
    orchestrator.off()
    response.writeHead(204).end()
    return
  }
  // Every waiting task waits for a person, with the levels urgent, important and normal in turn.
  // The urgent one gets a long, unbroken title.
  if (url.pathname === '/__mock/levels' && method === 'POST') {
    const levels = ['urgent', 'important', 'normal'] as const
    waiting().forEach((t, index) => {
      t.attention_audience = 'person'
      t.attention_level = levels[index] ?? 'normal'
      if (index === 0) t.title = longTitle
    })
    response.writeHead(204).end()
    return
  }
  // A proposal on the task `?task=<number>`, or one about no task.
  if (url.pathname === '/__mock/propose' && method === 'POST') {
    const found = state.tasks.find((t) => t.number === Number(url.searchParams.get('task')))
    orchestrator.propose(
      found ? { id: found.id, number: found.number, project_id: found.project_id, title: found.title } : null,
      url.searchParams.get('reason') ?? 'The limit is too low.',
      url.searchParams.has('approve') ? found?.pending_request?.id : undefined,
    )
    response.writeHead(204).end()
    return
  }
  // The repository of the project was read: with records, or with `?empty` without any.
  if (url.pathname === '/__mock/decisions' && method === 'POST') {
    if (url.searchParams.has('empty')) decisions.readEmpty()
    else decisions.fill()
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/__mock/external' && method === 'POST') {
    externalUsage = true
    response.writeHead(200, { 'Content-Type': 'text/plain' }).end('ok')
    return
  }
  if (url.pathname === '/__mock/empty' && method === 'POST') {
    admin.empty()
    // A task would point to a project and a workflow that are gone.
    state.tasks = []
    noUsage = true
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/__mock/host-setup' && method === 'POST') {
    const { input } = await readBody(request)
    admin.setUpHost(input as unknown as HostScenario)
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/__mock/finish-install' && method === 'POST') {
    admin.finishInstall(url.searchParams.get('state') === 'succeeded')
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/__mock/runner-answers' && method === 'POST') {
    admin.runnerAnswers(url.searchParams.get('state') === 'signed_out' ? 'signed_out' : 'signed_in')
    response.writeHead(204).end()
    return
  }
  if (url.pathname === '/__mock/finish-sign-in' && method === 'POST') {
    admin.finishSignIn()
    response.writeHead(204).end()
    return
  }
  const bump = /^\/__mock\/bump-workflow\/([^/]+)$/.exec(url.pathname)
  if (bump && method === 'POST') {
    admin.bump(bump[1] ?? '')
    response.writeHead(204).end()
    return
  }
  // Releases for a test: a published 0.9.0 with one unfinished task, a planned 0.10.0 with a
  // long title without a break, and tasks on Next.
  if (url.pathname === '/__mock/releases' && method === 'POST') {
    state.published.set('0.9.0', '2026-12-20T12:00:00Z')
    Object.assign(byNumber(6), { target_release: '0.9.0', released_in: '0.9.0' })
    Object.assign(byNumber(8), { target_release: '0.10.0', released_in: '0.9.0' })
    byNumber(2).target_release = '0.9.0'
    byNumber(1).target_release = '0.10.0'
    Object.assign(byNumber(3), { target_release: '0.10.0', title: 'x'.repeat(180) })
    byNumber(4).target_release = 'next'
    response.writeHead(204).end()
    return
  }
  // A project without a release before shop-api, or shop-api archived.
  if (url.pathname === '/__mock/project-first' && method === 'POST') {
    const added = admin.addProjectFirst(url.searchParams.get('name') ?? 'api-docs')
    response.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify(added))
    return
  }
  if (url.pathname === '/__mock/archive-project' && method === 'POST') {
    admin.archiveProject(project.id)
    response.writeHead(204).end()
    return
  }
  const rotate = /^\/__mock\/new-request\/([^/]+)$/.exec(url.pathname)
  if (rotate && method === 'POST') {
    const found = findTask(rotate[1] ?? '')
    if (found) renewRequest(found)
    response.writeHead(204).end()
    return
  }
  // Somebody else changes the text of a waiting approval, or asks other questions under the same
  // question IDs. No event: the test sends one when it wants one.
  const replaced = /^\/__mock\/replace-(text|questions)\/([^/]+)$/.exec(url.pathname)
  if (replaced && method === 'POST') {
    const found = findTask(replaced[2] ?? '')
    if (found && replaced[1] === 'text') found.description = 'Another plan.'
    if (found?.pending_request && replaced[1] === 'questions') {
      const questions = found.pending_request.questions?.map((q) => ({ ...q, title: `Other ${q.title}` }))
      found.pending_request = { ...found.pending_request, questions }
    }
    if (found) renewRequest(found)
    response.writeHead(204).end()
    return
  }
  // Sets the step status of a task without an event: the test sends the event when it wants one.
  const stepStatus = /^\/__mock\/step-status\/([^/]+)\/([a-z_]+)$/.exec(url.pathname)
  if (stepStatus && method === 'POST') {
    const found = findTask(stepStatus[1] ?? '')
    if (found) found.step_status = stepStatus[2] as Schemas['StepStatus']
    response.writeHead(204).end()
    return
  }
  // A dependency holds task `held` on a queue step: it waits for the tasks `by`, one of them
  // proposed by an agent.
  const hold = /^\/__mock\/hold\/([^/]+)$/.exec(url.pathname)
  if (hold && method === 'POST') {
    const found = findTask(hold[1] ?? '')
    const by = (url.searchParams.get('by') ?? '').split(',').flatMap((other) => findTask(other) ?? [])
    if (found) {
      Object.assign(found, {
        step_key: 'ready',
        step_status: 'waiting',
        current_run_id: null,
        actions: ['start_anyway', 'defer', 'cancel'],
        blocked_by: by.map((other, index) => link(other, index === 0 ? 'agent' : 'user', false)),
      })
    }
    response.writeHead(204).end()
    return
  }
  // The task stands on a step only a person approves, so its description is locked.
  const lock = /^\/__mock\/lock-description\/([^/]+)$/.exec(url.pathname)
  if (lock && method === 'POST') {
    const found = findTask(lock[1] ?? '')
    if (found) found.description_locked = true
    response.writeHead(204).end()
    return
  }
  // The triage closed task `again` as a duplicate of the task `of`.
  const duplicate = /^\/__mock\/duplicate\/([^/]+)$/.exec(url.pathname)
  if (duplicate && method === 'POST') {
    const again = findTask(duplicate[1] ?? '')
    const original = findTask(url.searchParams.get('of') ?? '')
    if (again && original) closeAsDuplicate(again, original)
    response.writeHead(204).end()
    return
  }
  const repeat = /^\/__mock\/repeat-checks\/([^/]+)$/.exec(url.pathname)
  if (repeat && method === 'POST') {
    const found = findTask(repeat[1] ?? '')
    if (found) {
      Object.assign(found, {
        step_key: 'ci',
        step_status: 'checking',
        current_run_id: null,
        repeating_checks: ['build', `end-to-end-${'unbroken'.repeat(20)}`],
      })
    }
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
