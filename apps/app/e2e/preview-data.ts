// SPDX-License-Identifier: Elastic-2.0

// The invented data of `task web:preview` (e2e/preview.ts): five projects with work that runs, waits for a
// person, for a slot or for another task, accounts near their limit, releases of today and a runner that is not
// reachable. It is typed with the schemas of the API, so a changed API fails the type check. It answers only
// what the mock API of the browser tests has no such data for; everything else comes from there. An answer to
// a request and a new priority are kept until the preview stops.
import type { components } from '@windkraft/api-client'

type Schemas = components['schemas']

const minute = 60_000
const hour = 60 * minute
const day = 24 * hour
const gigabyte = 1024 ** 3

const start = Date.now()
const ago = (time: number) => new Date(start - time).toISOString()
const ahead = (time: number) => ago(-time)
// Away from the numbers of the mock API, so its data and this data never share an ID.
const id = (n: number) => `0192f0a0-0000-7000-8000-${String(900_000 + n).padStart(12, '0')}`
const created = ago(40 * day)

const projectNames = ['shop-api', 'infrastructure', 'app', 'blog', 'docs']
const workflowId = id(50)

const projects: Schemas['Project'][] = projectNames.map((name, index) => ({
  id: id(10 + index),
  name,
  repository_url: `git@github.com:example/${name}.git`,
  default_branch: 'main',
  workflow_id: workflowId,
  runner_ids: [],
  archived: false,
  private: true,
  default_ask_level: 'owner_decisions',
  push_rule: { require_signoff: false, require_signature: false, blocked_paths: [] },
  priority_group_id: null,
  created_at: created,
  updated_at: created,
}))

const agentStep = (key: string, name: string): Schemas['Step'] => ({
  key,
  name,
  type: 'agent',
  skip_for_user_tasks: false,
  agent: {
    run: { provider: 'codex', model: '' },
    result_schema: 'work',
    instruction: name,
    timeout_seconds: 3600,
    read_other_repositories: false,
    push: true,
  },
  outcomes: [{ key: 'done', to: 'next' }],
})
const humanStep = (key: string, name: string, kind: Schemas['HumanKind']): Schemas['Step'] => ({
  key,
  name,
  type: 'human',
  skip_for_user_tasks: false,
  human: { kind, skip_without_questions: false, person_only: false },
  outcomes: [{ key: kind === 'approval' ? 'approve' : 'answered', to: 'next' }],
})
const steps: Schemas['Step'][] = [
  agentStep('research', 'Research'),
  humanStep('answers', 'Answers', 'answers'),
  agentStep('plan', 'Plan'),
  humanStep('plan_approval', 'Plan approval', 'approval'),
  agentStep('implement', 'Implement'),
  agentStep('review', 'Review'),
  agentStep('merge', 'Merge'),
]

const emptyHandover: Schemas['TaskHandover'] = {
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

type Texts = [english: string, german: string]
interface Seed {
  n: number
  title: Texts
  project: number
  description?: Texts
  extra: Partial<Schemas['Task']>
}

const planText: Texts = [
  'A button in the order list downloads the filtered orders as CSV.\n\n' +
    '- One row for each order, with number, date, status and total\n' +
    '- At most 10,000 rows, with a note above that\n' +
    '- No Excel file, no schedule\n\n' +
    '## Steps\n\n1. Add `GET /orders/export` with the filters of the list.\n' +
    '2. Stream the rows, so a large export needs no memory.\n3. Add the button with its loading state.\n\n' +
    '## Tests\n\n- The export has the same orders as the list\n- A title with a comma stays in one column\n\n' +
    '## Overlap with other tasks\n\nNone.',
  'Ein Button in der Bestellliste lädt die gefilterten Bestellungen als CSV herunter.\n\n' +
    '- Eine Zeile je Bestellung mit Nummer, Datum, Status und Summe\n' +
    '- Höchstens 10.000 Zeilen, darüber ein Hinweis\n' +
    '- Kein Excel, kein Zeitplan\n\n' +
    '## Schritte\n\n1. `GET /orders/export` mit den Filtern der Liste anlegen.\n' +
    '2. Die Zeilen streamen, damit ein großer Export keinen Arbeitsspeicher braucht.\n' +
    '3. Den Button mit seinem Ladezustand einbauen.\n\n' +
    '## Tests\n\n- Der Export enthält dieselben Bestellungen wie die Liste\n' +
    '- Ein Titel mit Komma bleibt in einer Spalte\n\n' +
    '## Overlap with other tasks\n\nNone.',
]

const run = (n: number) => id(700 + n)
const waits = { step_key: 'implement', step_status: 'waiting' } as const

const seeds: Seed[] = [
  {
    n: 3,
    title: ['Export orders as CSV', 'Bestellungen als CSV exportieren'],
    project: 0,
    description: planText,
    extra: {
      priority: 'high',
      branch: 'feat/csv-export',
      branch_pushed: true,
      step_key: 'plan_approval',
      step_status: 'waiting_for_person',
      actions: ['respond', 'defer', 'cancel', 'hold'],
    },
  },
  {
    n: 8,
    title: ['Backups in a second place', 'Backups an einem zweiten Ort'],
    project: 1,
    description: [
      'The backups lie next to the data. A fire would take both.',
      'Die Backups liegen neben den Daten. Ein Brand würde beides treffen.',
    ],
    extra: {
      branch: 'feat/second-backup',
      step_key: 'answers',
      step_status: 'waiting_for_person',
      actions: ['respond', 'defer', 'cancel'],
    },
  },
  {
    n: 11,
    title: ['New page for notifications', 'Neue Seite für Benachrichtigungen'],
    project: 2,
    extra: { step_key: 'implement', step_status: 'running', current_run_id: run(1), branch_pushed: true },
  },
  {
    n: 12,
    title: ['Search does not find umlauts', 'Suche findet Umlaute nicht'],
    project: 0,
    extra: { step_key: 'review', step_status: 'running', current_run_id: run(2), branch_pushed: true },
  },
  {
    n: 13,
    title: ['Load pictures faster', 'Bilder schneller laden'],
    project: 3,
    extra: { step_key: 'implement', step_status: 'running', current_run_id: run(3) },
  },
  ...(
    [
      ['Sort the order list', 'Bestellliste sortieren'],
      ['Show the delivery date', 'Lieferdatum anzeigen'],
      ['Shorten the sign-in page', 'Anmeldeseite kürzen'],
      ['Describe the export', 'Export beschreiben'],
      ['Update the base image', 'Basis-Image aktualisieren'],
      ['Add a dark mode', 'Dunkle Darstellung ergänzen'],
      ['Check the links of the blog', 'Links im Blog prüfen'],
      ['Warn before a full disk', 'Vor voller Festplatte warnen'],
      ['Translate the emails', 'E-Mails übersetzen'],
    ] satisfies Texts[]
  ).map((title, index) => ({ n: 21 + index, title, project: index % 5, extra: { ...waits } })),
  ...(
    [
      ['Send the export by email', 'Export per E-Mail senden'],
      ['Restore a backup', 'Ein Backup wiederherstellen'],
    ] satisfies Texts[]
  ).map((title, index) => ({ n: 31 + index, title, project: index, extra: { ...waits } })),
  {
    n: 41,
    title: ['Fix the order of the prices', 'Reihenfolge der Preise korrigieren'],
    project: 0,
    extra: { state: 'done', step_key: 'merge', actions: ['reopen'], released_in: '0.19.0' },
  },
  {
    n: 42,
    title: ['Name the runner in the log', 'Runner im Protokoll nennen'],
    project: 1,
    extra: { state: 'done', step_key: 'merge', actions: ['reopen'] },
  },
]
const heldBy: Record<number, number> = { 31: 3, 32: 8 }

const signedIn: Schemas['RunnerSignIn'] = {
  checking: false,
  state: 'signed_in',
  kind: 'subscription',
  ends_at: null,
  reason: null,
  checked_at: ago(hour),
}
const capacity = (
  agent_type: Schemas['AgentType'],
  slots: number,
  account: string,
): Schemas['RunnerCapacityState'] => ({
  agent_type,
  slots,
  account,
  sign_in: signedIn,
  sign_in_command: null,
})

function runner(
  n: number,
  name: string,
  host: { cpu: number; memory: [number, number]; disk: [number, number] } | null,
  rest: Pick<Schemas['Runner'], 'capacity' | 'live_runs'> & Partial<Schemas['Runner']>,
): Schemas['Runner'] {
  return {
    id: id(30 + n),
    name,
    platform: 'linux',
    enabled: true,
    hours: null,
    outside_hours_until: null,
    live_checks: 0,
    read_access: true,
    priority: 0,
    connected: true,
    last_seen_at: ago(minute / 4),
    version: '0.18.1',
    agent_types: [...new Set(rest.capacity.map((item) => item.agent_type))],
    problems: [],
    boundary: { state: 'active' },
    metrics: host && {
      sampled_at: ago(minute / 4),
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

const runners: Schemas['Runner'][] = [
  runner(
    0,
    'linux-server',
    { cpu: 42, memory: [9, 62], disk: [281, 938] },
    { live_runs: 2, capacity: [capacity('codex', 3, 'work'), capacity('claude', 1, 'team')] },
  ),
  runner(
    1,
    'mini-pc',
    { cpu: 88, memory: [13, 16], disk: [96, 250] },
    { live_runs: 1, capacity: [capacity('codex', 1, 'work')] },
  ),
  runner(2, 'workshop', null, {
    live_runs: 0,
    connected: false,
    last_seen_at: ago(20 * hour),
    capacity: [capacity('claude', 1, 'team')],
  }),
]

const limit = (window: string, left: number, resets: number): Schemas['ProviderLimit'] => ({
  window,
  left_percent: left,
  resets_at: ahead(resets),
  observed_at: ago(3 * minute),
  unavailable: null,
})
const account = (
  name: string,
  provider: 'claude' | 'codex',
  limits: Schemas['ProviderLimit'][],
): Schemas['ProviderAccount'] => ({
  name,
  family: provider === 'claude' ? 'anthropic' : 'openai',
  provider,
  billing: 'subscription',
  reserve_percent: 10,
  public_projects: false,
  limits,
  usage: { today_tokens: 4_000_000, week_tokens: 30_000_000 },
  runners: runners.flatMap((on) =>
    on.capacity
      .filter((item) => item.account === name)
      .map(({ agent_type, slots, sign_in, sign_in_command }) => ({
        runner_id: on.id,
        runner_name: on.name,
        agent_type,
        slots,
        sign_in,
        sign_in_command,
      })),
  ),
  blocked_by: null,
})
const accounts = [
  account('work', 'codex', [limit('week', 61, 4 * day), limit('five_hour', 88, 3 * hour)]),
  account('team', 'claude', [limit('week', 22, 1.7 * day), limit('five_hour', 71, 2 * hour)]),
]

const sums: Schemas['UsageSums'] = {
  runs: 3,
  requests: 60,
  costed_requests: 60,
  estimated_requests: 60,
  input_tokens: 210_000,
  output_tokens: 46_000,
  cache_read_tokens: 890_000,
  cache_creation_tokens: 54_000,
  cost_usd: 2.4,
  run_seconds: 1380,
  split_requests: 0,
  cost_by_kind: null,
  cache_saved_usd: null,
  cache_share: 0.77,
}

export interface PreviewAnswer {
  status: number
  body: unknown
}
const list = (items: unknown[]): PreviewAnswer => ({ status: 200, body: { items, next_cursor: null } })

/** The data of one preview, in the language of the page that asks. */
export function createPreviewData() {
  /** What the person changed: the answered requests and the priorities. */
  const answered = new Map<string, 'approve' | 'reject' | 'answered' | 'done'>()
  const priorities = new Map<string, Schemas['Priority']>()

  const seedOf = (taskId: string) => seeds.find((seed) => id(100 + seed.n) === taskId)

  function request(n: number, german: boolean): Schemas['HumanRequest'] | null {
    if (answered.has(id(100 + n))) return null
    if (n === 3)
      return {
        id: id(803),
        kind: 'approval',
        instruction: german
          ? 'Gib den Plan frei oder lehne ihn mit einem Kommentar ab.'
          : 'Approve the plan, or reject it with a comment.',
        outcomes: ['approve', 'reject'],
      }
    if (n === 8)
      return {
        id: id(808),
        kind: 'answers',
        instruction: german ? 'Beantworte die Frage.' : 'Answer the question.',
        outcomes: ['answered'],
        questions: [
          {
            id: 'place',
            title: german ? 'Zweiter Ort' : 'Second place',
            body: german ? 'Wohin gehen die Backups?' : 'Where do the backups go?',
            kind: 'single',
            options: german
              ? [
                  { label: 'Objektspeicher', description: 'Verschlüsselt, in einem anderen Land.' },
                  { label: 'Zweiter Server', description: 'Günstiger, aber im selben Gebäude.' },
                ]
              : [
                  { label: 'Object storage', description: 'Encrypted, in another country.' },
                  { label: 'Second server', description: 'Cheaper, but in the same building.' },
                ],
            recommended_options: [german ? 'Objektspeicher' : 'Object storage'],
            recommended: german
              ? 'Ein Brand trifft dann nur einen Ort.'
              : 'A fire then takes one place only.',
          },
        ],
      }
    return null
  }

  function link(n: number, german: boolean): Schemas['TaskDependency'] {
    const other = seeds.find((seed) => seed.n === n)!
    return {
      id: id(100 + n),
      number: n,
      project_id: projects[other.project]!.id,
      title: other.title[german ? 1 : 0],
      state: other.extra.state ?? 'active',
      pull_request_url: null,
      created_by: 'user',
      waived: false,
    }
  }

  function task(seed: Seed, german: boolean): Schemas['Task'] {
    const { n, extra } = seed
    const text = german ? 1 : 0
    const taskId = id(100 + n)
    const answer = answered.get(taskId)
    const after: Partial<Schemas['Task']> = answer
      ? {
          step_key: answer === 'approve' ? 'implement' : 'plan',
          step_status: 'waiting',
          actions: ['defer', 'cancel'],
        }
      : {}
    return {
      id: taskId,
      number: n,
      project_id: projects[seed.project]!.id,
      workflow_id: workflowId,
      workflow_revision: 1,
      description_locked: false,
      title: seed.title[text],
      description:
        seed.description?.[text] ??
        (german ? `Was Aufgabe ${n} erreichen soll.` : `What task ${n} is about to reach.`),
      priority: 'normal',
      priority_group: null,
      ask_level: 'owner_decisions',
      branch: `feat/task-${n}`,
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
      blocked_by: heldBy[n] ? [link(heldBy[n], german)] : [],
      blocking: Object.entries(heldBy).flatMap(([held, by]) =>
        by === n ? [link(Number(held), german)] : [],
      ),
      blocked_by_indirect: [],
      report_count: 1,
      reports: [],
      hold: null,
      no_reaction_since: null,
      actions: ['defer', 'cancel'],
      updated_at: ago(12 * minute),
      created_at: ago(day),
      handover: emptyHandover,
      ...extra,
      pending_request: request(n, german),
      ...after,
      ...(priorities.has(taskId) ? { priority: priorities.get(taskId)! } : {}),
    }
  }

  function summary(seed: Seed, german: boolean): Schemas['TaskSummary'] {
    const {
      description: _description,
      actions: _actions,
      pending_request: _request,
      created_at: _created,
      blocking: _blocking,
      blocked_by_indirect: _indirect,
      reports: _reports,
      duplicate_of: _original,
      ...rest
    } = task(seed, german)
    return rest
  }

  function session(
    n: number,
    taskNumber: number,
    step: string,
    agent: 'claude' | 'codex',
    on: number,
    startedAgo: number,
    took: number | null,
    german: boolean,
  ): Schemas['Session'] {
    const seed = seeds.find((item) => item.n === taskNumber)!
    const project = projects[seed.project]!
    return {
      id: id(600 + n),
      task_id: id(100 + taskNumber),
      task_number: taskNumber,
      task_title: seed.title[german ? 1 : 0],
      orchestrator_turn_id: null,
      message_id: null,
      opinion_round_id: null,
      usage_review_id: null,
      projects: [{ id: project.id, name: project.name }],
      step_key: step,
      step_name: steps.find((item) => item.key === step)!.name,
      runner_id: runners[on]!.id,
      runner_name: runners[on]!.name,
      account: agent === 'codex' ? 'work' : 'team',
      agent_type: agent,
      model: '',
      thinking: '',
      runs: [
        {
          id: run(n),
          session_id: id(600 + n),
          attempt: 1,
          state: took === null ? 'running' : 'succeeded',
          cols: 120,
          rows: 40,
          recording_size: 0,
          brief_bytes: null,
          plugins: null,
          skills: null,
          started_at: ago(startedAgo),
          ended_at: took === null ? null : ago(startedAgo - took),
          created_at: ago(startedAgo),
        },
      ],
      ended: took !== null,
      created_at: ago(startedAgo),
      updated_at: ago(minute),
    }
  }
  const sessions = (german: boolean) => [
    session(1, 11, 'implement', 'codex', 0, 38 * minute, null, german),
    session(2, 12, 'review', 'claude', 0, 9 * minute, null, german),
    session(3, 13, 'implement', 'codex', 1, 4 * minute, null, german),
    session(4, 3, 'research', 'claude', 0, 60 * minute, 14 * minute, german),
    session(5, 3, 'plan', 'codex', 0, 21 * minute, 9 * minute, german),
    session(6, 8, 'research', 'claude', 0, 70 * minute, 10 * minute, german),
  ]

  const matches = (seed: Seed, url: URL, german: boolean) => {
    const item = summary(seed, german)
    const within = (name: string, value: string | null | undefined) => {
      const wanted = url.searchParams.get(name)
      return !wanted || wanted.split(',').includes(value ?? '')
    }
    const words = (url.searchParams.get('q') ?? '').toLowerCase().split(/\s+/).filter(Boolean)
    return (
      within('state', item.state) &&
      within('step_status', item.step_status) &&
      within('priority', item.priority) &&
      within('project_id', item.project_id) &&
      words.every((word) => item.title.toLowerCase().includes(word))
    )
  }

  const releases = (projectId: string): Schemas['Release'][] => {
    const counts = { done: 2, late: 0, running: 0, waiting: 0, not_started: 0 }
    const today = (release: string, before: number) => ({
      release,
      published_at: new Date(Math.max(new Date().setHours(0, 0, 1), start - before)).toISOString(),
      counts,
    })
    if (projectId === projects[0]!.id)
      return [
        today('0.19.0', hour),
        today('0.18.2', 2 * hour),
        { release: '0.18.1', published_at: ago(5 * day), counts },
      ]
    if (projectId === projects[2]!.id) return [today('1.4.0', 3 * hour)]
    return []
  }

  function respond(seed: Seed, input: Record<string, unknown>, german: boolean): PreviewAnswer {
    const taskId = id(100 + seed.n)
    const open = request(seed.n, german)
    if (!open || input.request_id !== open.id)
      return { status: 409, body: { type: 'about:blank', title: 'Conflict', status: 409, code: 'conflict' } }
    const outcome = String(input.outcome ?? 'answered')
    answered.set(taskId, outcome === 'approve' || outcome === 'reject' ? outcome : 'answered')
    return { status: 200, body: task(seed, german) }
  }

  function read(path: string, url: URL, german: boolean): PreviewAnswer | null {
    const all = (wanted: readonly Seed[]) => wanted.map((seed) => summary(seed, german))
    switch (path) {
      case '/v1/projects':
        return list(projects)
      case '/v1/runners':
        return list(runners)
      case '/v1/provider-accounts':
        return { status: 200, body: { items: accounts } }
      case '/v1/tasks':
        return list(all(seeds.filter((seed) => matches(seed, url, german))))
      case '/v1/sessions': {
        const taskId = url.searchParams.get('task_id')
        const running = url.searchParams.get('running') === 'true'
        return list(
          sessions(german).filter(
            (item) => (!taskId || item.task_id === taskId) && (!running || !item.ended),
          ),
        )
      }
      case '/v1/scheduler':
        return {
          status: 200,
          body: {
            paused: false,
            agent_types: [
              { agent_type: 'codex', slots: 4, running: 2 },
              { agent_type: 'claude', slots: 1, running: 1 },
            ],
            limit_pauses: [],
            budget_stops: [],
            waiting: 9,
            running_tasks: 3,
          } satisfies Schemas['Scheduler'],
        }
      case '/v1/activity/today': {
        const person = 2 - answered.size
        return {
          status: 200,
          body: {
            date: new Intl.DateTimeFormat('sv-SE', {
              timeZone: url.searchParams.get('time_zone') ?? 'UTC',
            }).format(new Date()),
            time_zone: url.searchParams.get('time_zone') ?? 'UTC',
            open: 14 + person,
            backlog: 6,
            running: 3,
            waiting: {
              total: 11 + person,
              runner: 9,
              dependency: 2,
              person,
              limit: 0,
              orchestrator: 0,
              other: 0,
            },
            closed: { done: 5, canceled: 0 },
          } satisfies Schemas['ActivityToday'],
        }
      }
      case '/v1/inbox': {
        const items =
          url.searchParams.get('audience') === 'orchestrator'
            ? []
            : seeds.flatMap((seed): Schemas['InboxItem'][] => {
                const open = request(seed.n, german)
                if (!open) return []
                return [
                  {
                    id: id(100 + seed.n),
                    kind: 'task',
                    secret: null,
                    audience: 'person',
                    level: 'important',
                    task: summary(seed, german),
                    project_name: projects[seed.project]!.name,
                    proposal: null,
                    open_proposals: 0,
                    reason: 'human_step',
                    human_kind: open.kind,
                    waiting_since: ago(seed.n === 3 ? 12 * minute : hour),
                  },
                ]
              })
        return { status: 200, body: { items, next_cursor: null, total: items.length } }
      }
      case '/v1/releases':
        return list(
          projects.flatMap((project) =>
            releases(project.id).map((item) => ({
              ...item,
              project_id: project.id,
              project_name: project.name,
            })),
          ),
        )
    }
    const revision = /^\/v1\/workflows\/([^/]+)\/revisions\/\d+$/.exec(path)
    if (revision?.[1] === workflowId)
      return {
        status: 200,
        body: { workflow_id: workflowId, number: 1, name: 'Default', rules: '', steps },
      }
    const ofRunner = /^\/v1\/runners\/([^/]+)$/.exec(path)
    const foundRunner = runners.find((item) => item.id === ofRunner?.[1])
    if (foundRunner) return { status: 200, body: foundRunner }

    const ofProject = /^\/v1\/projects\/([^/]+)\/(board|releases)$/.exec(path)
    const project = projects.find((item) => item.id === ofProject?.[1])
    if (project && ofProject?.[2] === 'releases') return list(releases(project.id))
    if (project) {
      const own = seeds.filter((seed) => projects[seed.project] === project && matches(seed, url, german))
      const columns = steps.map(({ key, name, type }): Schemas['BoardColumn'] => {
        const found = own.filter((seed) => {
          const item = summary(seed, german)
          return item.state === 'active' && item.step_key === key
        })
        return { kind: 'step', key, name, step_type: type, count: found.length, tasks: all(found) }
      })
      return {
        status: 200,
        body: { project_id: project.id, workflow_id: workflowId, columns } satisfies Schemas['Board'],
      }
    }

    const ofTask = /^\/v1\/tasks\/([^/]+)(?:\/([a-z-]+))?$/.exec(path)
    const seed = ofTask && seedOf(ofTask[1]!)
    if (!seed) return null
    if (!ofTask[2]) return { status: 200, body: task(seed, german) }
    if (ofTask[2] === 'usage')
      return { status: 200, body: { total: sums, steps: [] } satisfies Schemas['TaskUsage'] }
    if (
      ofTask[2] === 'comments' ||
      ofTask[2] === 'rounds' ||
      ofTask[2] === 'opinion-rounds' ||
      ofTask[2] === 'opinions'
    )
      return list([])
    return null
  }

  return {
    /** The answer of the preview, or `null` for everything that the mock API answers. */
    answer(method: string, url: URL, input: Record<string, unknown>, german: boolean): PreviewAnswer | null {
      if (method === 'GET') return read(url.pathname, url, german)
      const change = /^\/v1\/tasks\/([^/]+)(\/respond)?$/.exec(url.pathname)
      const seed = change && seedOf(change[1]!)
      if (!seed) return null
      if (change[2] && method === 'POST') return respond(seed, input, german)
      if (!change[2] && method === 'PATCH') {
        if (typeof input.priority === 'string')
          priorities.set(change[1]!, input.priority as Schemas['Priority'])
        return { status: 200, body: task(seed, german) }
      }
      return null
    },
  }
}

/** The tasks that the printed links open. */
export const previewTasks = { approval: id(103), question: id(108), running: id(111) }
