// SPDX-License-Identifier: Elastic-2.0

// The invented data of the pictures that scripts/screenshots.ts takes: three projects, three runners
// and four accounts. It is typed with the schemas of the API, so a changed API fails the type check.
// Every time counts back from the fixed `now` of the pictures. tests/shot-data.test.ts holds the data
// to the product: only Claude Code reports a cost, windkraft estimates it for Codex and Antigravity,
// OpenCode reports no usage, and the views of a page add up to the same totals.
import type { components } from '@windkraft/api-client'

type Schemas = components['schemas']

// The clock stands still, so a relative time reads the same on every run.
export const now = new Date('2026-12-19T10:00:00Z')

const hour = 3_600_000
const day = 24 * hour
const at = (hoursFromNow: number) => new Date(now.getTime() + hoursFromNow * hour).toISOString()
const id = (n: number) => `0192f0a0-0000-7000-8000-${String(n).padStart(12, '0')}`
const created = at(-60 * 24)

export const projects: Schemas['Project'][] = ['shop-api', 'shop-web', 'shop-docs'].map((name, index) => ({
  id: id(10 + index),
  name,
  repository_url: `git@github.com:octocat/${name}.git`,
  default_branch: 'main',
  workflow_id: id(20),
  runner_ids: [],
  archived: false,
  private: true,
  default_ask_level: 'owner_decisions',
  push_rule: { require_signoff: false, require_signature: false, blocked_paths: [] },
  priority_group_id: null,
  created_at: created,
  updated_at: created,
}))

const signedIn: Schemas['RunnerSignIn'] = {
  checking: false,
  state: 'signed_in',
  kind: 'subscription',
  ends_at: null,
  reason: null,
  checked_at: at(-1),
}

function capacity(
  agent_type: Schemas['AgentType'],
  slots: number,
  account: string | null,
): Schemas['RunnerCapacityState'] {
  return { agent_type, slots, account, sign_in: signedIn, sign_in_command: null }
}

const gigabyte = 1024 ** 3

function runner(
  n: number,
  name: string,
  host: { cpu: number; memory: [number, number]; disk: [number, number] },
  rest: Pick<Schemas['Runner'], 'platform' | 'capacity' | 'live_runs' | 'boundary'>,
): Schemas['Runner'] {
  return {
    id: id(30 + n),
    name,
    enabled: true,
    hours: null,
    outside_hours_until: null,
    live_checks: 0,
    read_access: true,
    priority: 0,
    connected: true,
    last_seen_at: at(-1 / 120),
    version: '0.11.0',
    agent_types: [...new Set(rest.capacity.map((item) => item.agent_type))],
    problems: [],
    metrics: {
      sampled_at: at(-1 / 120),
      cpu_percent: host.cpu,
      memory_used_bytes: host.memory[0] * gigabyte,
      memory_total_bytes: host.memory[1] * gigabyte,
      disk_used_bytes: host.disk[0] * gigabyte,
      disk_total_bytes: host.disk[1] * gigabyte,
      uptime_seconds: 12 * 24 * 3600,
    },
    created_at: created,
    updated_at: created,
    ...rest,
  }
}

export const runners: Schemas['Runner'][] = [
  runner(
    0,
    'linux-server',
    { cpu: 88, memory: [25, 32], disk: [210, 500] },
    {
      platform: 'linux',
      live_runs: 3,
      boundary: { state: 'active' },
      capacity: [capacity('claude', 2, 'work'), capacity('claude', 1, 'team')],
    },
  ),
  runner(
    1,
    'windows-wsl',
    { cpu: 58, memory: [9, 16], disk: [96, 250] },
    {
      platform: 'wsl',
      live_runs: 2,
      boundary: { state: 'active' },
      capacity: [capacity('codex', 1, 'night'), capacity('antigravity', 1, 'lab')],
    },
  ),
  // The chart of the runner lets its agents run without a box: a pod cannot build one.
  runner(
    2,
    'cluster-pod',
    { cpu: 47, memory: [5, 8], disk: [14, 50] },
    {
      platform: 'kubernetes',
      live_runs: 1,
      boundary: { state: 'off' },
      capacity: [capacity('claude', 1, 'work')],
    },
  ),
]

function session(
  n: number,
  on: number,
  account: string,
  agent_type: Schemas['AgentType'],
  title: string,
): Schemas['Session'] {
  return {
    id: id(500 + n),
    task_id: id(600 + n),
    task_number: 40 + n,
    task_title: title,
    orchestrator_turn_id: null,
    message_id: null,
    opinion_round_id: null,
    usage_review_id: null,
    projects: [{ id: projects[0]!.id, name: projects[0]!.name }],
    step_key: 'implement',
    step_name: 'Implement',
    runner_id: runners[on]!.id,
    runner_name: runners[on]!.name,
    account,
    agent_type,
    model: '',
    thinking: '',
    runs: [
      {
        id: id(700 + n),
        session_id: id(500 + n),
        attempt: 1,
        state: 'running',
        cols: 120,
        rows: 40,
        recording_size: 0,
        brief_bytes: null,
        plugins: null,
        skills: null,
        started_at: at(-0.4),
        created_at: at(-0.4),
      },
    ],
    ended: false,
    created_at: at(-0.4),
    updated_at: at(-0.1),
  }
}

export const sessions: Schemas['Session'][] = [
  session(1, 0, 'work', 'claude', 'Export orders as CSV'),
  session(2, 0, 'work', 'claude', 'Filter the order list by status'),
  session(3, 0, 'team', 'claude', 'Show the delivery date'),
  session(4, 1, 'night', 'codex', 'Cache the product images'),
  session(5, 1, 'lab', 'antigravity', 'Check the sign-in of the shop'),
  session(6, 2, 'work', 'claude', 'Describe the order export'),
]

// One line of usage for each account, step and project: what it uses in an ordinary stretch of six
// hours, in thousands of tokens.
interface Stream {
  account: string
  program: Schemas['AgentType']
  family: Schemas['ProviderFamily']
  model: string
  step: string
  stepName: string
  project: number
  thousands: [input: number, output: number, cacheRead: number, cacheWrite: number]
}

const claude = { program: 'claude', family: 'anthropic' } as const
const codex = { program: 'codex', family: 'openai' } as const
const antigravity = { program: 'antigravity', family: 'google' } as const
const plan = { step: 'plan', stepName: 'Plan' }
const implement = { step: 'implement', stepName: 'Implement' }
const review = { step: 'review', stepName: 'Review' }
const security = { step: 'security', stepName: 'Security' }

const streams: Stream[] = [
  {
    account: 'work',
    ...claude,
    model: 'claude-opus-5-5',
    ...implement,
    project: 0,
    thousands: [42, 31, 940, 78],
  },
  { account: 'work', ...claude, model: 'claude-opus-5-5', ...plan, project: 1, thousands: [18, 12, 310, 36] },
  {
    account: 'team',
    ...claude,
    model: 'claude-sonnet-5-6',
    ...implement,
    project: 1,
    thousands: [30, 22, 620, 51],
  },
  { account: 'night', ...codex, model: 'gpt-6.3-astra', ...review, project: 0, thousands: [96, 14, 380, 0] },
  {
    account: 'lab',
    ...antigravity,
    model: 'gemini-4-neon-high',
    ...security,
    project: 2,
    thousands: [58, 9, 140, 0],
  },
]

/**
 * Dollars for a million tokens of input, output, cache read and cache write, as in
 * internal/provider/prices.go.
 */
const prices: Record<string, [number, number, number, number]> = {
  'claude-opus-5-5': [4, 20, 0.2, 5],
  'claude-sonnet-5-6': [2, 10, 0.1, 2.5],
  'gpt-6.3-astra': [8, 40, 0.4, 10],
  'gemini-4-neon-high': [3, 15, 0.15, 0],
}

function cell(stream: Stream, start: number, index: number): Schemas['UsageSums'] {
  // Less at night, more in the afternoon, and no two buckets alike.
  const daytime = [0.35, 0.9, 1.45, 0.75][new Date(start).getUTCHours() / 6] ?? 1
  const factor = daytime * (0.7 + (((Math.floor(start / (6 * hour)) * 7 + index * 3) % 11) / 10) * 0.6)
  const [input, output, cacheRead, cacheWrite] = stream.thousands.map((n) =>
    Math.round(n * factor * 1000),
  ) as [number, number, number, number]
  const price = prices[stream.model]!
  const paid = [input * price[0], output * price[1], cacheRead * price[2], cacheWrite * price[3]]
  const list = paid.reduce((sum, part) => sum + part, 0)
  const cost = Math.round(list / 10_000) / 100
  // Each kind has its part of the cost, and input takes what the rounding leaves.
  const [, outputCost, readCost, writeCost] = paid.map((part) => (cost * part) / list) as number[]
  const parts = [cost - outputCost! - readCost! - writeCost!, outputCost!, readCost!, writeCost!]
  // What all input would have cost at the input price, less what it did cost.
  const asInput = (input + cacheRead + cacheWrite) * price[0] + output * price[1]
  const requests = Math.max(1, Math.round(factor * 24))
  const counts: Counts = {
    runs: 1 + (index % 2),
    requests,
    costed_requests: requests,
    // Claude Code reports its cost, for the others windkraft estimates it from the list price.
    estimated_requests: stream.program === 'claude' ? 0 : requests,
    input_tokens: input,
    output_tokens: output,
    cache_read_tokens: cacheRead,
    cache_creation_tokens: cacheWrite,
    cost_usd: cost,
    run_seconds: Math.round(factor * 900),
    split_requests: requests,
  }
  return sumsOf(counts, parts, (cost * (asInput - list)) / list)
}

type Counts = Omit<Schemas['UsageSums'], 'cache_share' | 'cost_by_kind' | 'cache_saved_usd'>

const noCounts: Counts = {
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
}

/** The sums with the values the server derives from the counts. The parts are the four kinds of cost. */
function sumsOf(counts: Counts, parts: number[], saved: number): Schemas['UsageSums'] {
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
            not_split: part(0),
          }
        : null,
    cache_saved_usd: counts.split_requests > 0 ? saved : null,
  }
}

const partsOf = ({ cost_by_kind: kinds }: Schemas['UsageSums']) =>
  kinds
    ? [kinds.input, kinds.output, kinds.cache_read, kinds.cache_write].map((part) => part.cost_usd)
    : [0, 0, 0, 0]

const noSums = sumsOf(noCounts, [0, 0, 0, 0], 0)

function add(a: Schemas['UsageSums'], b: Schemas['UsageSums']): Schemas['UsageSums'] {
  const counts = { ...noCounts }
  for (const key of Object.keys(noCounts) as (keyof Counts)[]) counts[key] = a[key] + b[key]
  const other = partsOf(b)
  return sumsOf(
    counts,
    partsOf(a).map((part, index) => part + other[index]!),
    (a.cache_saved_usd ?? 0) + (b.cache_saved_usd ?? 0),
  )
}

const sizes = { '1m': 60_000, '5m': 300_000, '15m': 900_000, '1h': hour, '6h': 6 * hour, '1d': day }

/** The range and the bucket of a request, with the start of every bucket that has begun. */
function asked(url: URL) {
  const from = url.searchParams.get('from')!
  const to = url.searchParams.get('to')!
  const bucket = (url.searchParams.get('bucket') ?? '1h') as keyof typeof sizes
  const starts: number[] = []
  for (
    let start = Date.parse(from);
    start < Math.min(Date.parse(to), now.getTime());
    start += sizes[bucket]
  ) {
    starts.push(start)
  }
  return { from, to, bucket, starts }
}

function keyOf(stream: Stream, group: string) {
  switch (group) {
    case 'model':
      return { key: stream.model, label: stream.model, family: stream.family }
    case 'agent_type':
      return { key: stream.program, label: stream.program, family: stream.family }
    case 'account':
      return { key: stream.account, label: stream.account, family: stream.family }
    case 'step':
      return { key: stream.step, label: stream.stepName, family: null }
    case 'project': {
      const project = projects[stream.project]!
      return { key: project.id, label: project.name, family: null }
    }
    default:
      return { key: null, label: null, family: null }
  }
}

/** The merged pull requests of one bucket, by the project: the views that count merges add them up. */
const mergedIn = (start: number, project: number) =>
  (Math.floor(start / (6 * hour)) + project * 2) % (project === 2 ? 9 : 4) === 0 ? 1 : 0

/** The changed lines and the tokens of merged tasks: every one has line counts and is of the same size. */
const changesOf = (tasks: number): Schemas['UsageMergedChanges'] => ({
  tasks,
  lines_added: tasks * 310,
  lines_removed: tasks * 90,
  tokens: tasks * 3_200_000,
})

/** The answer of `/v1/usage/series`, for the bucket of six hours the page asks for. */
export function usageSeries(url: URL): Schemas['UsageSeries'] {
  const { from, to, bucket, starts } = asked(url)
  const group = (url.searchParams.get('group_by') ?? '') as Schemas['UsageGroupBy'] | ''
  const counts = group === '' || group === 'project'
  const points: Schemas['UsageSeries']['points'] = []
  let merged = 0
  for (const start of starts) {
    const found = new Map<string | null, Schemas['UsageSeries']['points'][number]>()
    streams.forEach((stream, index) => {
      const meta = keyOf(stream, group)
      const before = found.get(meta.key)
      found.set(meta.key, {
        ...meta,
        ...add(before ?? noSums, cell(stream, start, index)),
        start: new Date(start).toISOString(),
        merged_pull_requests: null,
        merged_changes: null,
      })
    })
    for (const point of found.values()) {
      if (counts) {
        point.merged_pull_requests = projects.reduce(
          (sum, project, index) =>
            sum + (group === '' || point.key === project.id ? mergedIn(start, index) : 0),
          0,
        )
        point.merged_changes = changesOf(point.merged_pull_requests)
      }
      points.push(point)
    }
    merged += projects.reduce((sum, _, index) => sum + mergedIn(start, index), 0)
  }
  const totals = points.reduce<Schemas['UsageSums']>((sum, point) => add(sum, point), noSums)

  // The sums of each key over the whole range, as the tables read them.
  const groups = new Map<string, Schemas['UsageGroup']>()
  for (const { start: _start, key, label, merged_pull_requests: found, ...point } of points) {
    if (key === null) continue
    const before = groups.get(key)
    groups.set(key, {
      ...add(before ?? noSums, point),
      key,
      label: label ?? key,
      family: point.family,
      merged_pull_requests: found === null ? null : (before?.merged_pull_requests ?? 0) + found,
      merged_changes: found === null ? null : changesOf((before?.merged_pull_requests ?? 0) + found),
    })
  }

  // The period before, the averages and the failed or repeated runs come only without a split. The period
  // before read less from the cache.
  const whole = group === ''
  const tokens =
    totals.input_tokens + totals.output_tokens + totals.cache_read_tokens + totals.cache_creation_tokens
  const per = (value: number, count: number) => (count > 0 ? value / count : null)
  const length = Date.parse(to) - Date.parse(from)
  return {
    from,
    to,
    bucket,
    group_by: group || null,
    points,
    totals,
    merged_pull_requests: merged,
    merged_changes: changesOf(merged),
    groups: [...groups.values()],
    previous: whole
      ? {
          from: new Date(Date.parse(from) - length).toISOString(),
          to: from,
          totals: { ...totals, cache_share: (totals.cache_share ?? 0) - 0.04 },
        }
      : null,
    averages: whole
      ? {
          tokens_per_run: per(tokens, totals.runs),
          cost_usd_per_run: per(totals.cost_usd, totals.runs),
          tokens_per_merged_pull_request: per(tokens, merged),
          cost_usd_per_merged_pull_request: per(totals.cost_usd, merged),
        }
      : null,
    failed_or_repeated: whole
      ? { runs: Math.round(totals.runs / 9), cost_usd: totals.cost_usd * 0.08, cost_share: 0.08 }
      : null,
  }
}

// The limits of each account: what is left now, what was left at the end of the week before, and the
// hours until the weekly and the five hour window reset.
const limits = [
  { name: 'work', family: 'anthropic', provider: 'claude', week: [62, 22, 72], five: [71, 3] },
  { name: 'team', family: 'anthropic', provider: 'claude', week: [18, 9, 44], five: [46, 2] },
  { name: 'night', family: 'openai', provider: 'codex', week: [81, 38, 110], five: [88, 4] },
  { name: 'lab', family: 'google', provider: 'antigravity', week: [44, 57, 26], five: [64, 1] },
] as const

function reading(window: string, left: number, resetInHours: number): Schemas['ProviderLimit'] {
  return {
    window,
    left_percent: left,
    resets_at: at(resetInHours),
    observed_at: at(-1 / 20),
    unavailable: null,
  }
}

export const accounts: Schemas['ProviderAccount'][] = limits.map((account) => {
  const used = runners.flatMap((on) =>
    on.capacity
      .filter((item) => item.account === account.name)
      .map((item) => ({ ...item, runner_id: on.id, runner_name: on.name })),
  )
  return {
    name: account.name,
    family: account.family,
    provider: account.provider,
    billing: 'subscription',
    reserve_percent: 20,
    public_projects: false,
    limits: [
      reading('week', account.week[0], account.week[2]),
      reading('five_hour', account.five[0], account.five[1]),
    ],
    usage: { today_tokens: 4_000_000, week_tokens: 30_000_000 },
    runners: used.map(({ runner_id, runner_name, agent_type, slots, sign_in, sign_in_command }) => ({
      runner_id,
      runner_name,
      agent_type,
      slots,
      sign_in,
      sign_in_command,
    })),
    blocked_by: account.week[0] < 20 ? 'below_reserve' : null,
  }
})

/** What was left of a window at a time, falling evenly from its start towards a known value. */
function leftAt(time: number, start: number, known: number, left: number) {
  const part = Math.min(1, Math.max(0, (time - start) / (known - start)))
  return Math.round(100 - (100 - left) * part)
}

/** The answer of `/v1/activity/limits`: readings in steps, for one window of every account. */
export function limitActivity(url: URL): Schemas['LimitActivity'] {
  const { from, to } = asked(url)
  const window = url.searchParams.get('window') ?? 'week'
  const week = window === 'week'
  const length = week ? 7 * day : 5 * hour
  const step = week ? 12 * hour : hour
  // The five hour chart holds the last day: a whole week of its windows cannot be read at this size.
  const first = week ? Date.parse(from) : now.getTime() - day
  return {
    from,
    to,
    accounts: limits.map((account) => {
      const reset = now.getTime() + (week ? account.week[2] : account.five[1]) * hour
      const spans: Schemas['LimitSpan'][] = []
      for (let start = first; start < now.getTime(); start += step) {
        const resetsAt = reset - Math.floor((reset - start - 1) / length) * length
        const current = resetsAt === reset
        const end = Math.min(start + step, now.getTime(), resetsAt)
        spans.push({
          from: new Date(start).toISOString(),
          to: new Date(end).toISOString(),
          left_percent: leftAt(
            end,
            resetsAt - length,
            current ? now.getTime() : resetsAt,
            current
              ? week
                ? account.week[0]
                : account.five[0]
              : week
                ? account.week[1]
                : account.five[0] - 30,
          ),
          resets_at: new Date(resetsAt).toISOString(),
        })
      }
      return { account: account.name, windows: [{ window, spans }] }
    }),
  }
}

// The open tasks of the week, oldest first, in stretches of six hours: what they do or wait for. All
// six slots are taken while a task waits for a runner. The last stretch is the one of `now`.
const week = (
  [
    // buckets, running, runner, limit, dependency, person
    [4, 6, 3, 1, 2, 5],
    [4, 3, 0, 0, 1, 3],
    [4, 6, 2, 1, 2, 4],
    [4, 6, 4, 0, 1, 5],
    [4, 4, 0, 1, 2, 4],
    [4, 6, 2, 2, 2, 4],
    [2, 6, 3, 1, 1, 4],
    [4, 6, 2, 1, 1, 4],
  ] as const
).flatMap(([buckets, running, runner, limit, dependency, person]) =>
  Array.from({ length: buckets }, () => ({ running, runner, limit, dependency, person })),
)

const kinds = ['running', 'runner', 'limit', 'dependency', 'person'] as const

/** The buckets of six hours of a range, each with its tasks and the seconds it has lasted. */
function history(url: URL) {
  const sixHours = new URL(url)
  sixHours.searchParams.set('bucket', '6h')
  const { starts } = asked(sixHours)
  return starts.map((start, index) => ({
    start,
    tasks: week[Math.max(0, week.length - starts.length + index)]!,
    seconds: (Math.min(start + sizes['6h'], now.getTime()) - start) / 1000,
  }))
}

const today = week.at(-1)!
const waiting = today.runner + today.limit + today.dependency + today.person

export const activityToday: Schemas['ActivityToday'] = {
  date: '2026-12-19',
  time_zone: 'UTC',
  open: today.running + waiting,
  backlog: 9,
  running: today.running,
  waiting: {
    total: waiting,
    runner: today.runner,
    limit: today.limit,
    dependency: today.dependency,
    person: today.person,
    orchestrator: 0,
    other: 0,
  },
  closed: { done: 6, canceled: 1 },
}

// The waits that ended in the week: how often, how long half of them and the slowest tenth took.
const runnerWaits = { count: 190, median_seconds: 3900, slowest_tenth_seconds: 14_400 }
const personWaits = { count: 96, median_seconds: 10_800, slowest_tenth_seconds: 50_400 }

/** The answer of `/v1/activity/tasks`. The last stretch holds the numbers of today. */
export function taskActivity(url: URL): Schemas['TaskActivity'] {
  const { from, to, bucket } = asked(url)
  return {
    from,
    to,
    bucket: bucket as Schemas['TaskActivity']['bucket'],
    time_zone: url.searchParams.get('time_zone') ?? 'UTC',
    recorded_from: from,
    points: history(url).flatMap(({ start, tasks }) =>
      kinds.map((kind) => ({
        start: new Date(start).toISOString(),
        kind,
        reason: kind === 'runner' ? 'no_slot' : '',
        average: tasks[kind],
      })),
    ),
    waits: {
      runner: { ...runnerWaits, open: today.runner, oldest_open_seconds: 900 },
      person: { ...personWaits, open: today.person, oldest_open_seconds: 19_800 },
      orchestrator: { count: 0, open: 0 },
    },
    start_to_done: { count: 6, median_seconds: 5400, slowest_tenth_seconds: 14_400 },
    days: [{ date: from.slice(0, 10), opened: 5, done: 4, canceled: 0 }],
  }
}

/** The answer of `/v1/activity/reading`: what held the work up, computed from the chart, and the busy host. */
export function activityReading(url: URL): Schemas['ActivityReading'] {
  const { from, to } = asked(url)
  const linux = runners[0]!
  const stretches = history(url)
  const sum = (value: (stretch: (typeof stretches)[number]) => number) =>
    stretches.reduce((total, stretch) => total + value(stretch), 0)
  const slots = runners.flatMap((on) => on.capacity).reduce((total, item) => total + item.slots, 0)
  const person = sum((s) => s.tasks.person * s.seconds)
  const held = sum((s) => (s.tasks.runner + s.tasks.limit + s.tasks.dependency + s.tasks.person) * s.seconds)
  return {
    from,
    to,
    recorded_from: from,
    findings: [
      {
        key: 'person',
        held_seconds: person,
        share: person / held,
        median_seconds: personWaits.median_seconds,
        slowest_tenth_seconds: personWaits.slowest_tenth_seconds,
      },
      {
        key: 'slots_full_host_busy',
        full_share: sum((s) => (s.tasks.running >= slots ? s.seconds : 0)) / sum((s) => s.seconds),
        median_seconds: runnerWaits.median_seconds,
        runner_id: linux.id,
        runner_name: linux.name,
        cpu_percent: 91,
        memory_percent: 82,
      },
    ],
  }
}

/** The answer of `/v1/activity/resources`: the load of the hosts and what is left of the accounts. */
export function resourceActivity(url: URL): Schemas['ResourceActivity'] {
  const { from, to, bucket, starts } = asked(url)
  return {
    from,
    to,
    bucket: bucket as Schemas['ResourceActivity']['bucket'],
    recorded_from: from,
    runners: runners.map((on) => ({
      runner_id: on.id,
      name: on.name,
      points: starts.map((start) => ({
        start: new Date(start).toISOString(),
        cpu_percent: on.metrics?.cpu_percent,
        memory_percent: on.name === 'linux-server' ? 79 : 40,
        slots: on.capacity.reduce((sum, item) => sum + item.slots, 0),
      })),
    })),
    accounts: limits.map((account) => ({
      account: account.name,
      points: starts.map((start) => ({
        start: new Date(start).toISOString(),
        left_percent: account.week[0],
        window: 'week',
      })),
    })),
  }
}

/** The answer of `/v1/runs/activity`, by runner: the running tasks of the week, shared by the slots in use. */
export function runActivity(url: URL): Schemas['RunActivity'] {
  const { from, to, bucket } = asked(url)
  const size = sizes[bucket]
  const stretches = history(url)
  const load = (start: number, average: number) => ({
    start: new Date(start).toISOString(),
    run_seconds: (average * size) / 1000,
    average,
    peak: average,
  })
  return {
    from,
    to,
    bucket: bucket as Schemas['RunActivity']['bucket'],
    group_by: 'runner',
    buckets: stretches.map(({ start, tasks }) => load(start, tasks.running)),
    points: stretches.flatMap(({ start, tasks }) =>
      runners.map((on) => ({
        ...load(start, (on.live_runs * tasks.running) / today.running),
        key: on.id,
        label: on.name,
      })),
    ),
  }
}
