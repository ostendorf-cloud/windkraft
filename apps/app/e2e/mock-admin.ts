// SPDX-License-Identifier: Elastic-2.0

// The part of the mock API for projects, workflows, runners, settings and the
// scheduler. It keeps its data in memory and checks what the contract says a server checks.
import type { components } from '@windkraft/api-client'
import { problem } from './mock-problem.ts'

type Schemas = components['schemas']

export interface Answer {
  status: number
  body?: unknown
  /** The media type of a body that is not JSON. */
  type?: string
}

const id = (n: number) => `0192f0a0-0000-7000-8000-${String(n).padStart(12, '0')}`

const invalid = (errors: Schemas['FieldError'][]) => problem(422, 'validation_failed', { errors })

const repositoryPattern =
  /^(git@github\.com:|https:\/\/github\.com\/)[A-Za-z0-9][A-Za-z0-9._-]*\/[A-Za-z0-9._-]+(\.git)?$/
const reserved = ['next', 'done', 'canceled', 'backlog']

interface Seed {
  project: Schemas['Project']
  workflow: Schemas['Workflow']
  runner: Schemas['Runner']
  /** Whether a task of the project is not done or canceled. */
  openTasks: () => boolean
}

/** The command of the server that signs an account in on the host: a further one has a login of its own. */
function commandOf(type: Schemas['AgentType'], further: string | null = null): string | null {
  if (further) return `windkraft-runner sign-in ${type} ${further}`
  if (type === 'claude') return 'claude auth login'
  if (type === 'codex') return 'codex login --device-auth'
  return type === 'antigravity' ? 'agy login --no-browser' : null
}

/**
 * A capacity as the server returns it: a new one has not been checked yet and gets the account of its
 * program when there is only one, an old one keeps its account and sign-in, and a new one with 0 slots is
 * not stored.
 */
function withSignIn(
  items: Schemas['RunnerCapacity'][],
  accounts: Schemas['ProviderAccount'][],
  known: Schemas['RunnerCapacityState'][] = [],
): Schemas['RunnerCapacityState'][] {
  const onlyOf = (type: Schemas['AgentType']) => {
    const fitting = accounts.filter((account) => account.provider === type)
    return fitting.length === 1 ? fitting[0]!.name : null
  }
  const stored = items.filter((item) => item.slots > 0 || known.some((k) => k.agent_type === item.agent_type))
  return stored.map((item) => {
    const before = known.find(
      (k) => k.agent_type === item.agent_type && (!item.account || k.account === item.account),
    )
    return {
      ...item,
      account: before?.account ?? onlyOf(item.agent_type),
      sign_in: before?.sign_in ?? {
        state: 'unknown',
        kind: null,
        ends_at: null,
        reason: null,
        checked_at: null,
        checking: false,
      },
      sign_in_command: before ? before.sign_in_command : commandOf(item.agent_type),
    }
  })
}

const page = <T>(items: T[]) => ({ items, next_cursor: null })

/** The runner of the host vm-managed right after a setup, and the accounts there are. */
export interface HostScenario {
  missing?: boolean
  platform?: Schemas['RunnerPlatform']
  accounts: {
    name: string
    provider: Schemas['AgentType']
    billing?: Schemas['ProviderBilling']
    /** Another runner that uses the account already. */
    otherRunner?: string
  }[]
  capacity: {
    agent_type: Schemas['AgentType']
    account: string | null
    /** A further account, with a login of its own. */
    further?: boolean
    /** A further account on a runner that is too old to use it. */
    outdated?: boolean
  }[]
  /** Accounts that have a budget already. */
  budgets?: string[]
}

const familyOf: Record<Schemas['AgentType'], Schemas['ProviderFamily']> = {
  claude: 'anthropic',
  codex: 'openai',
  antigravity: 'google',
  opencode: 'other',
}

const signInOf = (state: Schemas['RunnerSignInState'], checking = false): Schemas['RunnerSignIn'] => ({
  state,
  kind: state === 'signed_in' ? 'subscription' : null,
  ends_at: null,
  reason: state === 'signed_out' ? 'not_signed_in' : null,
  checked_at: null,
  checking,
})

/** The second built-in workflow of the mock: the one that writes a concept, which only a person approves. */
function conceptWorkflow(base: Schemas['Workflow']): Schemas['Workflow'] {
  return {
    ...structuredClone(base),
    id: id(21),
    name: 'Concept',
    steps: [
      {
        key: 'concept_approval',
        name: 'Concept approval',
        type: 'human',
        skip_for_user_tasks: false,
        human: { kind: 'approval', skip_without_questions: false, person_only: true },
        outcomes: [
          { key: 'approve', to: 'done' },
          { key: 'reject', to: 'concept_approval' },
        ],
      },
    ],
  }
}

export function createAdmin(seed: Seed) {
  let counter = 7000
  let projects: Schemas['Project'][] = []
  // The priority groups in their order. The position and the count are computed for each answer.
  let priorityGroups: { id: string; name: string }[] = []
  let workflows: Schemas['Workflow'][] = []
  let runners: Schemas['Runner'][] = []
  let signIns: Schemas['SignIn'][] = []
  let settings: Schemas['Settings'] = {
    independent_family: false,
    suggestion_projects: { tool: null, prompt: null, skill: null },
  }
  // The last body of a workflow that the server accepted, so that a test can read what was sent.
  let lastWorkflow: unknown = null
  let apiTokens: Schemas['ApiToken'][] = []
  let reporters: Schemas['UsageReporter'][] = []
  let webhook: Schemas['Webhook'] | null = null
  let scheduler: Schemas['Scheduler'] = {
    paused: false,
    agent_types: [],
    limit_pauses: [],
    budget_stops: [],
    waiting: 0,
    running_tasks: 0,
  }
  let budgets: Schemas['Budget'][] = []
  let providerAccounts: Schemas['ProviderAccount'][] = []
  let hosts: Schemas['Host'][] = []
  // In the scenario of a host setup an account that is put on the runner starts a check, as on the server.
  let checksOnAttach = false

  const budgetOf = (account: string, daily: number | null, monthly: number | null): Schemas['Budget'] => ({
    account,
    monthly_usd: monthly,
    daily_usd: daily,
    spent_usd: 0,
    spent_today_usd: 0,
    period_start: '2026-12-01T00:00:00Z',
    day_start: '2026-12-21T00:00:00Z',
    exceeded: false,
  })

  /** The reason that stops an account, as the server judges its kind and its budget. */
  function blockOf(account: { name: string; billing: string }): Schemas['ProviderAccount']['blocked_by'] {
    if (account.billing === 'unknown') return 'billing_unknown'
    if (account.billing === 'api' && !budgets.some((budget) => budget.account === account.name))
      return 'api_without_budget'
    return null
  }

  function takeOff(account: Schemas['ProviderAccount'], runnerId: string) {
    const host = runners.find((item) => item.id === runnerId)
    if (host) {
      const several = host.capacity.filter((c) => c.agent_type === account.provider).length > 1
      if (several) host.capacity = host.capacity.filter((c) => c.account !== account.name)
    }
    account.runners = account.runners.filter((r) => r.runner_id !== runnerId)
  }

  function setUpHost(scenario: HostScenario) {
    checksOnAttach = true
    budgets = (scenario.budgets ?? []).map((account) => budgetOf(account, null, 50))
    const host = runners[0]!
    host.agent_types = scenario.missing ? [] : scenario.capacity.map((item) => item.agent_type)
    if (scenario.missing) host.version = '1.0.0'
    if (scenario.platform) host.platform = scenario.platform
    const signInFor = (item: HostScenario['capacity'][number]): Schemas['RunnerSignIn'] =>
      scenario.missing
        ? { ...signInOf('unknown'), reason: 'program_missing' }
        : item.outdated
          ? { ...signInOf('unknown'), reason: 'runner_outdated' }
          : signInOf('signed_out')
    const commandFor = (item: HostScenario['capacity'][number]) =>
      commandOf(item.agent_type, item.further ? item.account : null)
    host.capacity = scenario.capacity.map((item) => ({
      agent_type: item.agent_type,
      account: item.account,
      slots: 1,
      sign_in: signInFor(item),
      sign_in_command: commandFor(item),
    }))
    providerAccounts = scenario.accounts.map((item) => {
      const account = { name: item.name, billing: item.billing ?? ('subscription' as const) }
      const on = scenario.capacity.filter((capacity) => capacity.account === item.name)
      const used: Schemas['ProviderAccountRunner'][] = on.map((capacity) => ({
        runner_id: host.id,
        runner_name: host.name,
        agent_type: capacity.agent_type,
        slots: 1,
        sign_in: signInFor(capacity),
        sign_in_command: commandFor(capacity),
      }))
      if (item.otherRunner) {
        used.push({
          runner_id: id(31),
          runner_name: item.otherRunner,
          agent_type: item.provider,
          slots: 1,
          sign_in: signInOf('signed_in'),
          sign_in_command: 'claude auth login',
        })
      }
      return {
        ...account,
        family: familyOf[item.provider],
        provider: item.provider,
        reserve_percent: 20,
        public_projects: false,
        limits: [],
        usage: { today_tokens: 0, week_tokens: 0 },
        runners: used,
        paused_until: null,
        blocked_by: blockOf(account),
      }
    })
  }

  /** Stores the sign-in state of a capacity, on the runner and under its account. */
  function report(
    host: Schemas['Runner'],
    agentType: Schemas['AgentType'],
    signIn: Schemas['RunnerSignIn'],
    name?: string | null,
  ) {
    for (const capacity of host.capacity) {
      if (capacity.agent_type === agentType && (!name || capacity.account === name)) capacity.sign_in = signIn
    }
    for (const account of providerAccounts) {
      if (name && account.name !== name) continue
      const on = account.runners.find((item) => item.runner_id === host.id && item.agent_type === agentType)
      if (on) on.sign_in = signIn
    }
  }

  /** The runner answers every check that runs. */
  function runnerAnswers(state: Schemas['RunnerSignInState']) {
    for (const host of runners) {
      for (const capacity of host.capacity) {
        if (capacity.sign_in.checking) report(host, capacity.agent_type, signInOf(state), capacity.account)
      }
    }
  }

  /** The person entered the code at the vendor. */
  function finishSignIn() {
    const last = signIns.at(-1)
    if (!last) return
    Object.assign(last, { state: 'succeeded', url: null, user_code: null })
    report(runners[0]!, last.agent_type, signInOf('signed_in'), last.account || null)
  }
  let runnerLogin: Schemas['RunnerLogin'] = { gh_token_set: false, plugins: [] }

  /** A connected host as added, and one that was set up: it has the seeded runner. */
  function seedHosts(): Schemas['Host'][] {
    const base = {
      connected: true,
      login_state: 'none' as const,
      created_at: '2026-12-20T10:00:00Z',
      updated_at: '2026-12-20T10:00:00Z',
    }
    return [
      { ...base, id: id(900), name: 'vm-new' },
      {
        ...base,
        id: id(901),
        name: 'vm-managed',
        setup_succeeded: true,
        runner_id: seed.runner.id,
        platform: seed.runner.platform,
      },
    ]
  }
  let sources: Schemas['Source'][] = []
  let incoming: Schemas['IncomingItem'][] = []

  function reset() {
    counter = 7000
    checksOnAttach = false
    hosts = seedHosts()
    runnerLogin = { gh_token_set: false, plugins: [] }
    projects = [structuredClone(seed.project)]
    priorityGroups = []
    workflows = [structuredClone(seed.workflow), conceptWorkflow(seed.workflow)]
    runners = [structuredClone(seed.runner)]
    signIns = []
    apiTokens = []
    reporters = []
    webhook = null
    settings = {
      independent_family: false,
      suggestion_projects: { tool: null, prompt: null, skill: null },
      usage_review: { weekly: false, run: null },
    }
    scheduler = {
      paused: false,
      agent_types: [{ agent_type: 'claude', slots: 2, running: 1 }],
      limit_pauses: [{ account: 'personal', agent_type: 'claude', paused_until: '2026-12-17T18:00:00Z' }],
      budget_stops: [],
      waiting: 0,
      running_tasks: 0,
    }
    budgets = []
    providerAccounts = [
      {
        name: 'personal',
        family: 'anthropic',
        billing: 'unknown',
        provider: 'claude',
        reserve_percent: 20,
        public_projects: true,
        limits: [
          {
            window: 'model:opus',
            left_percent: 70,
            resets_at: inHours(50),
            observed_at: inHours(0),
            unavailable: null,
          },
          {
            window: 'week',
            left_percent: 90,
            resets_at: inHours(50),
            observed_at: inHours(0),
            unavailable: null,
          },
          {
            window: 'five_hour',
            left_percent: 62,
            resets_at: inHours(2.2),
            observed_at: inHours(0),
            unavailable: null,
          },
        ],
        usage: { today_tokens: 1_200_000, week_tokens: 9_800_000 },
        runners: [],
        paused_until: null,
        blocked_by: 'billing_unknown',
      },
      {
        // An account whose plan reported no five hour window: it shows only the weekly limit.
        name: 'weekly',
        family: 'anthropic',
        billing: 'unknown',
        provider: 'claude',
        reserve_percent: 20,
        public_projects: true,
        limits: [
          {
            window: 'week',
            left_percent: 75,
            resets_at: inHours(50),
            observed_at: inHours(0),
            unavailable: null,
          },
        ],
        usage: { today_tokens: 0, week_tokens: 0 },
        runners: [],
        paused_until: null,
        blocked_by: 'billing_unknown',
      },
      {
        name: 'team',
        family: 'openai',
        billing: 'api',
        provider: 'codex',
        reserve_percent: 20,
        public_projects: false,
        limits: [
          {
            window: 'five_hour',
            left_percent: 35,
            resets_at: inHours(3),
            observed_at: inHours(0),
            unavailable: null,
          },
        ],
        usage: { today_tokens: 0, week_tokens: 0 },
        runners: [],
        paused_until: null,
        blocked_by: 'api_without_budget',
      },
    ]
    sources = []
    incoming = [
      incomingItem(1, 'Crash on login <b>now</b>', 'waiting'),
      incomingItem(2, 'Add a dark mode', 'waiting'),
      incomingItem(3, 'Update the docs', 'started'),
    ]
  }

  function incomingItem(n: number, title: string, state: Schemas['IncomingState']): Schemas['IncomingItem'] {
    return {
      id: id(900 + n),
      source_id: id(890),
      source_name: 'Shop issues',
      kind: 'github',
      number_label: `#${n}`,
      url: `https://github.com/example/shop-api/issues/${n}`,
      title,
      body: n === 1 ? 'It crashes. <script>alert(1)</script>' : 'Please.',
      author: 'octocat',
      labels: ['bug'],
      state,
      task_id: state === 'started' ? id(950) : null,
      decided_by_user_id: null,
      created_at: '2026-12-01T10:00:00Z',
      updated_at: '2026-12-01T10:00:00Z',
    }
  }
  reset()

  const now = () => new Date().toISOString()
  function inHours(hours: number): string {
    return new Date(Date.now() + hours * 3_600_000).toISOString()
  }
  const next = () => id(counter++)

  /**
   * The checks the server makes of a workflow body: unknown fields, the object of the type of a step and
   * no other, the fixed outcomes of human and check steps, one outcome of a queue step, no `blocked`
   * outcome on an agent step, and the keys and targets.
   */
  function checkWorkflow(body: Record<string, unknown>, allowed: string[]): Schemas['FieldError'][] {
    const errors: Schemas['FieldError'][] = []
    const bad = (field: string, code: Schemas['FieldErrorCode']) => errors.push({ field, code })
    const unknown = (path: string, value: Record<string, unknown>, fields: string[]) => {
      for (const name of Object.keys(value))
        if (!fields.includes(name)) bad(path ? `${path}.${name}` : name, 'invalid_format')
    }
    unknown('', body, allowed)
    const steps = (body.steps ?? []) as Record<string, unknown>[]
    const keys = new Set<string>()
    steps.forEach((step, i) => {
      const key = String(step.key)
      if (reserved.includes(key)) bad(`steps[${i}].key`, 'reserved_key')
      else if (keys.has(key)) bad(`steps[${i}].key`, 'not_unique')
      keys.add(key)
    })
    const fixed: Record<string, string[]> = {
      approval: ['approve', 'reject'],
      answers: ['answered'],
      action: ['done'],
    }
    steps.forEach((step, i) => {
      const at = `steps[${i}]`
      unknown(at, step, [
        'key',
        'name',
        'type',
        'agent',
        'human',
        'check',
        'outcomes',
        'max_visits',
        'skip_for_user_tasks',
      ])
      // A step has the object of its type and no other.
      for (const object of ['agent', 'human', 'check']) {
        if (step.type === object && step[object] === undefined) bad(`${at}.${object}`, 'required')
        if (step.type !== object && step[object] !== undefined) bad(`${at}.${object}`, 'invalid_format')
      }
      const agent = step.agent as Record<string, unknown> | undefined
      const human = step.human as Record<string, unknown> | undefined
      const check = step.check as Record<string, unknown> | undefined
      if (agent) {
        unknown(`${at}.agent`, agent, [
          'run',
          'fallbacks',
          'result_schema',
          'instruction',
          'timeout_seconds',
          'command_output_chars',
          'run_warning_tokens',
          'run_stop_tokens',
          'task_limit_tokens',
          'read_other_repositories',
          'independent',
          'push',
        ])
        const choices = [
          ...(agent.run ? [[`${at}.agent.run`, agent.run]] : []),
          ...((agent.fallbacks as unknown[] | undefined) ?? []).map((item, k) => [
            `${at}.agent.fallbacks[${k}]`,
            item,
          ]),
        ] as [string, Schemas['RunChoice']][]
        if (((agent.fallbacks as unknown[] | undefined) ?? []).length > 3)
          bad(`${at}.agent.fallbacks`, 'too_long')
        for (const [field, choice] of choices) {
          if (choice.model && !/^[A-Za-z0-9][A-Za-z0-9._:/[\]-]{0,79}$/.test(choice.model))
            bad(`${field}.model`, 'invalid_model')
          const levels = choice.provider === 'opencode' ? [] : ['low', 'medium', 'high']
          if (choice.thinking !== undefined && !levels.includes(choice.thinking))
            bad(`${field}.thinking`, 'invalid_thinking')
          if (choice.account) {
            const found = providerAccounts.find((account) => account.name === choice.account)
            if (!found) bad(`${field}.account`, 'unknown_provider_account')
            else if (found.provider !== choice.provider) bad(`${field}.account`, 'provider_account_mismatch')
          }
        }
      }
      if (human) {
        unknown(`${at}.human`, human, ['kind', 'instruction', 'skip_without_questions', 'person_only'])
        if (human.kind !== 'answers' && human.skip_without_questions === true)
          bad(`${at}.human.skip_without_questions`, 'invalid_format')
        if (human.person_only === true && (human.kind !== 'approval' || step.skip_for_user_tasks === true))
          bad(`${at}.human.person_only`, 'invalid_format')
      }
      if (check) unknown(`${at}.check`, check, ['action', 'timeout_seconds'])

      const outcomes = (step.outcomes ?? []) as { key: string; to: string }[]
      outcomes.forEach((outcome, j) => {
        unknown(`${at}.outcomes[${j}]`, outcome as unknown as Record<string, unknown>, ['key', 'to'])
        if (!['next', 'done', 'canceled', ...keys].includes(outcome.to))
          bad(`${at}.outcomes[${j}].to`, 'unknown_step')
        if (outcomes.findIndex((other) => other.key === outcome.key) !== j)
          bad(`${at}.outcomes[${j}].key`, 'not_unique')
        if (step.type === 'agent' && outcome.key === 'blocked')
          bad(`${at}.outcomes[${j}].key`, 'reserved_key')
      })
      const wanted =
        step.type === 'check'
          ? ['ok', 'failed']
          : step.type === 'human'
            ? fixed[String(human?.kind)]
            : undefined
      const have = outcomes
        .map((outcome) => outcome.key)
        .sort()
        .join(',')
      if (wanted && have !== [...wanted].sort().join(',')) bad(`${at}.outcomes`, 'outcomes_do_not_fit')
      if (step.type === 'queue' && outcomes.length !== 1) bad(`${at}.outcomes`, 'outcomes_do_not_fit')
      // A marker, so that a test can make the server refuse a field of a step.
      if (step.name === 'Refuse me') bad(`${at}.name`, 'too_long')
    })
    return errors
  }

  /** The server writes the defaults of the contract into the steps it stores. */
  function withDefaults(steps: Schemas['Step'][]): Schemas['Step'][] {
    return steps.map((step) => ({
      ...step,
      skip_for_user_tasks: step.skip_for_user_tasks ?? false,
      max_visits: step.max_visits ?? null,
      ...(step.agent
        ? {
            agent: {
              ...step.agent,
              timeout_seconds: step.agent.timeout_seconds ?? 3600,
              read_other_repositories: step.agent.read_other_repositories ?? false,
              push: step.agent.push ?? true,
            },
          }
        : {}),
      ...(step.human
        ? {
            human: {
              ...step.human,
              skip_without_questions: step.human.skip_without_questions ?? false,
              person_only: step.human.person_only ?? false,
            },
          }
        : {}),
      ...(step.check
        ? { check: { ...step.check, timeout_seconds: step.check.timeout_seconds ?? 7200 } }
        : {}),
    }))
  }

  function groupAnswer(group: { id: string; name: string }): Schemas['PriorityGroup'] {
    return {
      ...group,
      position: priorityGroups.indexOf(group) + 1,
      project_count: projects.filter((p) => !p.archived && p.priority_group_id === group.id).length,
      created_at: '2026-12-01T10:00:00Z',
      updated_at: '2026-12-01T10:00:00Z',
    }
  }

  function priorityGroupRoute(method: string, path: string, input: Record<string, unknown>): Answer | null {
    const taken = (name: unknown, own?: string) => priorityGroups.some((g) => g.name === name && g.id !== own)
    if (path === '/v1/priority-groups' && method === 'GET') {
      return { status: 200, body: { items: priorityGroups.map(groupAnswer) } }
    }
    if (path === '/v1/priority-groups' && method === 'POST') {
      const { name } = input as Schemas['PriorityGroupCreate']
      if (taken(name)) return invalid([{ field: 'name', code: 'not_unique' }])
      const group = { id: id(counter++), name }
      priorityGroups.push(group)
      return { status: 201, body: groupAnswer(group) }
    }
    const one = /^\/v1\/priority-groups\/([^/]+)$/.exec(path)
    if (one) {
      const group = priorityGroups.find((g) => g.id === one[1])
      if (!group) return problem(404, 'not_found')
      if (method === 'DELETE') {
        priorityGroups = priorityGroups.filter((g) => g !== group)
        for (const p of projects) if (p.priority_group_id === group.id) p.priority_group_id = null
        return { status: 204 }
      }
      const changes = input as Schemas['PriorityGroupUpdate']
      if (changes.name !== undefined) {
        if (taken(changes.name, group.id)) return invalid([{ field: 'name', code: 'not_unique' }])
        group.name = changes.name
      }
      if (changes.position !== undefined) {
        priorityGroups = priorityGroups.filter((g) => g !== group)
        priorityGroups.splice(changes.position - 1, 0, group)
      }
      return { status: 200, body: groupAnswer(group) }
    }
    const member = /^\/v1\/projects\/([^/]+)\/priority-group$/.exec(path)
    if (member && method === 'PUT') {
      const found = projects.find((p) => p.id === member[1])
      if (!found) return problem(404, 'not_found')
      found.priority_group_id = (input as Schemas['ProjectPriorityGroup']).priority_group_id
      return { status: 200, body: found }
    }
    return null
  }

  function route(
    method: string,
    path: string,
    url: URL,
    input: Record<string, unknown>,
    raw: string,
  ): Answer | null {
    const grouped = priorityGroupRoute(method, path, input)
    if (grouped) return grouped
    // Projects
    if (path === '/v1/projects' && method === 'GET') {
      const archived = url.searchParams.get('archived') === 'true'
      return { status: 200, body: page(projects.filter((p) => archived || !p.archived)) }
    }
    if (path === '/v1/projects' && method === 'POST') {
      const body = input as unknown as Schemas['ProjectCreate']
      const errors: Schemas['FieldError'][] = []
      if (!repositoryPattern.test(body.repository_url ?? ''))
        errors.push({ field: 'repository_url', code: 'invalid_format' })
      if (!workflows.some((w) => w.id === body.workflow_id))
        errors.push({ field: 'workflow_id', code: 'unknown_workflow' })
      ;(body.runner_ids ?? []).forEach((runnerId, i) => {
        if (!runners.some((r) => r.id === runnerId))
          errors.push({ field: `runner_ids[${i}]`, code: 'unknown_runner' })
      })
      if (errors.length > 0) return invalid(errors)
      const created = {
        id: next(),
        name: body.name,
        repository_url: body.repository_url,
        default_branch: body.default_branch ?? 'main',
        workflow_id: body.workflow_id,
        runner_ids: body.runner_ids ?? [],
        archived: false,
        default_ask_level: body.default_ask_level ?? 'everything',
        private: body.private ?? false,
        priority_group_id: null,
        push_rule: {
          require_signoff: body.push_rule?.require_signoff ?? false,
          require_signature: body.push_rule?.require_signature ?? false,
          blocked_paths: body.push_rule?.blocked_paths ?? [],
        },
        created_at: now(),
        updated_at: now(),
      } satisfies Schemas['Project']
      projects.push(created)
      return { status: 201, body: created }
    }
    const project = /^\/v1\/projects\/([^/]+)$/.exec(path)
    if (project && method === 'GET') {
      const found = projects.find((p) => p.id === project[1])
      return found ? { status: 200, body: found } : problem(404, 'not_found')
    }
    if (project && method === 'PATCH') {
      const found = projects.find((p) => p.id === project[1])
      if (!found) return problem(404, 'not_found')
      const changes = input as Schemas['ProjectUpdate']
      if (changes.archived === true && seed.openTasks() && found.id === seed.project.id)
        return problem(409, 'invalid_state', 'The project cannot be archived while a task of it is open')
      if (
        changes.repository_url !== undefined &&
        changes.repository_url !== found.repository_url &&
        seed.openTasks() &&
        found.id === seed.project.id
      ) {
        return problem(
          409,
          'invalid_state',
          'The repository cannot change while a task of the project is open',
        )
      }
      const { push_rule: rule, ...rest } = changes
      Object.assign(found, rest, { updated_at: now() })
      if (rule) {
        found.push_rule = {
          require_signoff: rule.require_signoff ?? false,
          require_signature: rule.require_signature ?? false,
          blocked_paths: rule.blocked_paths ?? [],
        }
      }
      return { status: 200, body: found }
    }

    // Workflows
    // Sorted by name, as the server does it: `Concept` comes before `Default`.
    if (path === '/v1/workflows' && method === 'GET') {
      return { status: 200, body: page(workflows.toSorted((a, b) => a.name.localeCompare(b.name))) }
    }
    if (path === '/v1/workflows' && method === 'POST') {
      const body = input as unknown as Schemas['WorkflowWrite']
      const errors = checkWorkflow(input, ['name', 'rules', 'steps'])
      if (errors.length > 0) return invalid(errors)
      lastWorkflow = input
      const created = {
        id: next(),
        name: body.name,
        version: 1,
        revision: 1,
        origin: null,
        rules: body.rules ?? seed.workflow.rules,
        built_in: false,
        release: null,
        steps: withDefaults(body.steps),
        created_at: now(),
        updated_at: now(),
      }
      workflows.push(created)
      return { status: 201, body: created }
    }
    if (path === '/v1/workflows/import' && method === 'POST') {
      // The stand-in reads the name and one marker. A real server parses the YAML.
      const name = /^name:\s*(.+)$/m.exec(raw)?.[1]?.trim() ?? 'Imported'
      if (raw.includes('unknown_target'))
        return invalid([{ field: 'steps[1].outcomes[0].to', code: 'unknown_step' }])
      const created = {
        id: next(),
        name,
        version: 1,
        revision: 1,
        origin: null,
        rules: seed.workflow.rules,
        built_in: false,
        release: null,
        steps: structuredClone(seed.workflow.steps),
        created_at: now(),
        updated_at: now(),
      } satisfies Schemas['Workflow']
      workflows.push(created)
      return { status: 201, body: created }
    }
    const revision = /^\/v1\/workflows\/([^/]+)\/revisions\/(\d+)$/.exec(path)
    if (revision && method === 'GET') {
      // The stand-in keeps only the newest text. A test of an older revision answers the request itself.
      const found = workflows.find((w) => w.id === revision[1])
      if (!found) return problem(404, 'not_found')
      const { name, rules, steps } = found
      return {
        status: 200,
        body: { workflow_id: found.id, number: Number(revision[2]), name, rules, steps },
      }
    }
    const copy = /^\/v1\/workflows\/([^/]+)\/copy$/.exec(path)
    if (copy && method === 'POST') {
      const source = workflows.find((w) => w.id === copy[1])
      if (!source) return problem(404, 'not_found')
      const taken = new Set(workflows.map((w) => w.name))
      let name = `${source.name} (own)`
      for (let n = 2; taken.has(name); n += 1) name = `${source.name} (own ${n})`
      const created: Schemas['Workflow'] = {
        ...structuredClone(source),
        id: next(),
        name,
        version: 1,
        revision: 1,
        origin: source.built_in
          ? { workflow_id: source.id, name: source.name, revision: source.revision }
          : source.origin,
        built_in: false,
        release: null,
      }
      workflows.push(created)
      return { status: 201, body: created }
    }
    const compare = /^\/v1\/workflows\/([^/]+)\/compare$/.exec(path)
    if (compare && method === 'GET') {
      const found = workflows.find((w) => w.id === compare[1])
      const origin = found?.origin
      const source = workflows.find((w) => w.id === origin?.workflow_id)
      if (!found || !origin || !source) return problem(404, 'not_found')
      // The stand-in compares the instructions only, line by line.
      const sections: Schemas['WorkflowDiffSection'][] = found.steps.flatMap((step) => {
        const before = source.steps.find((s) => s.key === step.key)?.agent?.instruction
        const after = step.agent?.instruction
        if (before === after) return []
        const lines = (text: string | undefined, kind: 'added' | 'removed') =>
          (text?.split('\n') ?? []).map((line) => ({ kind, text: line }))
        const kept = Array.from({ length: 12 }, (_, i) => ({ kind: 'same' as const, text: `kept ${i}` }))
        return [
          {
            kind: 'step',
            key: step.key,
            lines: [...kept, ...lines(before, 'removed'), ...lines(after, 'added')],
          },
        ]
      })
      return { status: 200, body: { origin, sections } }
    }
    const workflow = /^\/v1\/workflows\/([^/]+)(\/export)?$/.exec(path)
    if (workflow) {
      const found = workflows.find((w) => w.id === workflow[1])
      if (!found) return problem(404, 'not_found')
      if (workflow[2] && method === 'GET') {
        return { status: 200, type: 'application/yaml', body: `name: ${found.name}\nsteps: []\n` }
      }
      if (method === 'GET') return { status: 200, body: found }
      if (method === 'DELETE') {
        if (found.built_in) return problem(409, 'built_in_workflow')
        const used = projects.filter((project) => project.workflow_id === found.id)
        if (used.length > 0) {
          const names = used.map((project) => `the project ${project.name}`).join(', ')
          return problem(
            409,
            'conflict',
            `The workflow is used by ${names}. Choose another workflow for the projects and finish or cancel the tasks first`,
          )
        }
        workflows = workflows.filter((w) => w.id !== found.id)
        return { status: 204, body: null }
      }
      if (method === 'PUT') {
        const body = input as unknown as Schemas['WorkflowReplace']
        if (body.version !== found.version)
          return problem(409, 'conflict', 'The workflow changed since you read it')
        const errors = checkWorkflow(input, ['name', 'version', 'rules', 'steps'])
        if (errors.length > 0) return invalid(errors)
        // A built-in workflow accepts other run settings, and no other change.
        const bare = (steps: Schemas['Step'][]) =>
          JSON.stringify(
            withDefaults(steps).map((step) => {
              if (!step.agent) return step
              const {
                run: _run,
                fallbacks: _fallbacks,
                timeout_seconds: _limit,
                command_output_chars: _chars,
                run_warning_tokens: _warn,
                run_stop_tokens: _stop,
                task_limit_tokens: _task,
                ...agent
              } = step.agent
              return { ...step, agent }
            }),
          )
        if (
          found.built_in &&
          (body.name !== found.name ||
            (body.rules !== undefined && body.rules !== found.rules) ||
            bare(body.steps) !== bare(found.steps))
        )
          return problem(409, 'built_in_workflow')
        lastWorkflow = input
        Object.assign(found, {
          name: body.name,
          rules: body.rules ?? found.rules,
          steps: withDefaults(body.steps),
          version: found.version + 1,
          revision: found.revision + 1,
          updated_at: now(),
        })
        return { status: 200, body: found }
      }
    }

    // The stored login. A change reaches the hosts that hold one.
    if (path === '/v1/runner-login') {
      if (method === 'PATCH') {
        const change = input as unknown as Schemas['RunnerLoginUpdate']
        if (change.git_name) runnerLogin.git_name = change.git_name
        if (change.git_email) runnerLogin.git_email = change.git_email
        if (change.gh_token) runnerLogin.gh_token_set = true
        if (change.signing_key_source) runnerLogin.signing_public_key = 'ssh-ed25519 AAAAstored windkraft'
        if (change.plugins) runnerLogin.plugins = change.plugins
        for (const field of change.clear ?? []) {
          if (field === 'gh_token') runnerLogin.gh_token_set = false
          else if (field === 'signing_key') delete runnerLogin.signing_public_key
          else if (field === 'git_name') delete runnerLogin.git_name
          else delete runnerLogin.git_email
        }
        for (const host of hosts) if (host.login_state !== 'none') host.login_state = 'outdated'
      }
      if (method === 'DELETE') {
        runnerLogin = { gh_token_set: false, plugins: runnerLogin.plugins }
        return { status: 204 }
      }
      return { status: 200, body: runnerLogin }
    }

    // Hosts
    if (path === '/v1/hosts' && method === 'GET') return { status: 200, body: page(hosts) }
    // The mock has no machine, so a new host stays waiting.
    if (path === '/v1/hosts' && method === 'POST') {
      const created: Schemas['Host'] = {
        id: next(),
        name: (input as unknown as Schemas['HostCreate']).name,
        connected: false,
        login_state: 'none',
        created_at: now(),
        updated_at: now(),
      }
      hosts.push(created)
      return { status: 201, body: created }
    }
    const hostCommand = /^\/v1\/hosts\/([^/]+)\/command$/.exec(path)
    if (hostCommand && method === 'POST') {
      if (!hosts.some((h) => h.id === hostCommand[1])) return problem(404, 'not_found')
      return {
        status: 201,
        body: {
          command: `curl -fsSL https://windkraft.example.com/v1/host-install | sudo sh -s -- --token wke_${'x'.repeat(43)}`,
          token: `wke_${'x'.repeat(43)}`,
          expires_at: '2026-12-21T11:00:00Z',
        } satisfies Schemas['HostCommand'],
      }
    }
    const hostItem = /^\/v1\/hosts\/([^/]+)$/.exec(path)
    if (hostItem && (method === 'PUT' || method === 'DELETE')) {
      const host = hosts.find((h) => h.id === hostItem[1])
      if (!host) return problem(404, 'not_found')
      if (method === 'DELETE') {
        hosts = hosts.filter((h) => h !== host)
        return { status: 204 }
      }
      host.name = (input as unknown as Schemas['HostUpdate']).name
      return { status: 200, body: host }
    }
    const hostOperations = /^\/v1\/hosts\/([^/]+)\/operations$/.exec(path)
    if (hostOperations && method === 'POST') {
      const host = hosts.find((h) => h.id === hostOperations[1])
      if (!host) return problem(404, 'not_found')
      host.last_operation = {
        id: next(),
        host_id: host.id,
        kind: input.kind as Schemas['HostOperationKind'],
        state: 'running',
        steps: [{ key: 'connect', state: 'running', message: '' }],
        started_at: now(),
      }
      return { status: 202, body: host.last_operation }
    }

    // Runners. The mock does not compute the hours: a runner with hours is always outside them.
    const hoursOf = (hours: Schemas['RunnerHours'] | null) => ({
      hours,
      outside_hours_until: hours ? new Date(Date.parse(now()) + 3 * 3_600_000).toISOString() : null,
    })
    if (path === '/v1/runners' && method === 'GET') return { status: 200, body: page(runners) }
    if (path === '/v1/runners' && method === 'POST') {
      const body = input as unknown as Schemas['RunnerWrite']
      const created = {
        id: next(),
        ...body,
        ...hoursOf(body.hours ?? null),
        priority: body.priority ?? 0,
        capacity: withSignIn(body.capacity, providerAccounts),
        connected: false,
        live_runs: 0,
        live_checks: 0,
        last_seen_at: null,
        version: null,
        agent_types: [],
        problems: [],
        created_at: now(),
        updated_at: now(),
      } satisfies Schemas['Runner']
      runners.push(created)
      // The account of a capacity lists the runner.
      for (const capacity of created.capacity) {
        providerAccounts
          .find((account) => account.name === capacity.account)
          ?.runners.push({
            runner_id: created.id,
            runner_name: created.name,
            agent_type: capacity.agent_type,
            slots: capacity.slots,
            sign_in: capacity.sign_in,
            sign_in_command: 'claude auth login',
          })
      }
      return {
        status: 201,
        body: { runner: created, token: `wkr_mock_token_${counter}` } satisfies Schemas['RunnerWithToken'],
      }
    }
    const metrics = /^\/v1\/runners\/([^/]+)\/metrics$/.exec(path)
    if (metrics && method === 'GET') {
      if (!runners.some((r) => r.id === metrics[1])) return problem(404, 'not_found')
      // Twelve ten-minute buckets that end at the time of the mock.
      const end = Date.parse(now())
      const points = Array.from({ length: 12 }, (_, i) => ({
        at: new Date(end - (12 - i) * 600_000).toISOString(),
        cpu_percent: 10 + i,
        memory_used_bytes: (3 + i / 10) * 1024 ** 3,
        memory_total_bytes: 16 * 1024 ** 3,
        disk_used_bytes: 40 * 1024 ** 3,
        disk_total_bytes: 200 * 1024 ** 3,
        uptime_seconds: 86_400 + i * 600,
      }))
      return {
        status: 200,
        body: { range: '24h', bucket_seconds: 600, points } satisfies Schemas['RunnerMetricsSeries'],
      }
    }
    const runner = /^\/v1\/runners\/([^/]+)(\/rotate-token)?$/.exec(path)
    if (runner) {
      const found = runners.find((r) => r.id === runner[1])
      if (!found) return problem(404, 'not_found')
      if (runner[2] && method === 'POST') {
        return {
          status: 200,
          body: {
            runner: found,
            token: `wkr_rotated_token_${counter++}`,
          } satisfies Schemas['RunnerWithToken'],
        }
      }
      if (method === 'GET') return { status: 200, body: found }
      if (method === 'DELETE') {
        if (found.enabled) return problem(409, 'invalid_state', 'The runner is not paused. Pause it first.')
        // One task has work that only this runner holds: the delete needs a confirmation.
        if (url.searchParams.get('discard_unpushed') !== 'true') {
          const tasks = [{ id: found.id, number: 12, title: `Work_${'x'.repeat(120)}` }]
          const answer = problem(409, 'commits_may_be_lost', { tasks })
          answer.body.detail = 'The last run of these tasks did not succeed. Confirm the delete to go on.'
          return answer
        }
        runners = runners.filter((r) => r.id !== found.id)
        return { status: 204, body: undefined }
      }
      if (method === 'PUT') {
        const body = input as unknown as Schemas['RunnerWrite']
        const known = found.capacity
        Object.assign(found, body, {
          // Left out keeps the stored hours.
          ...hoursOf(body.hours === undefined ? found.hours : body.hours),
          priority: body.priority ?? found.priority,
          capacity: withSignIn(body.capacity, providerAccounts, known),
          updated_at: now(),
        })
        return { status: 200, body: found }
      }
    }

    // Sign in to an agent program on a runner. The mock keeps the sign-ins in memory like the server.
    const signInCheck = /^\/v1\/runners\/([^/]+)\/sign-in-check$/.exec(path)
    if (signInCheck && method === 'POST') {
      if (!runners.some((r) => r.id === signInCheck[1])) return problem(404, 'not_found')
      return { status: 202 }
    }
    const signInStart = /^\/v1\/runners\/([^/]+)\/sign-ins$/.exec(path)
    if (signInStart && method === 'POST') {
      if (!runners.some((r) => r.id === signInStart[1])) return problem(404, 'not_found')
      const body = input as unknown as Schemas['SignInStart']
      if (body.agent_type !== 'codex') return invalid([{ field: 'agent_type', code: 'invalid_format' }])
      const created = {
        id: next(),
        agent_type: body.agent_type,
        account: body.account ?? '',
        state: 'waiting',
        url: 'https://auth.openai.com/codex/device',
        user_code: 'WXYZ-12345',
        expires_at: new Date(Date.parse(now()) + 15 * 60_000).toISOString(),
        reason: null,
      } satisfies Schemas['SignIn']
      signIns.push(created)
      return { status: 201, body: created }
    }
    const signInOne = /^\/v1\/runners\/([^/]+)\/sign-ins\/([^/]+)$/.exec(path)
    if (signInOne) {
      const found = signIns.find((item) => item.id === signInOne[2])
      if (!found) return problem(404, 'not_found')
      if (method === 'DELETE') {
        Object.assign(found, { state: 'canceled', url: null, user_code: null })
      }
      return { status: 200, body: found }
    }

    // API tokens of the signed-in person
    if (path === '/v1/me/tokens' && method === 'GET') return { status: 200, body: { items: apiTokens } }
    if (path === '/v1/me/tokens' && method === 'POST') {
      const body = input as unknown as Schemas['ApiTokenCreate']
      if (apiTokens.length >= 50) return problem(409, 'token_limit_reached')
      const created = {
        id: next(),
        name: body.name,
        access: body.access ?? 'full',
        expires_at:
          body.expires_in_days === null
            ? null
            : new Date(Date.parse(now()) + body.expires_in_days * 86_400_000).toISOString(),
        last_used_at: null,
        created_at: now(),
      } satisfies Schemas['ApiToken']
      apiTokens.unshift(created)
      return {
        status: 201,
        body: { api_token: created, token: `wkp_mock_token_${counter}` } satisfies Schemas['ApiTokenCreated'],
      }
    }
    const apiToken = /^\/v1\/me\/tokens\/([^/]+)$/.exec(path)
    if (apiToken && method === 'DELETE') {
      if (!apiTokens.some((item) => item.id === apiToken[1])) return problem(404, 'not_found')
      apiTokens = apiTokens.filter((item) => item.id !== apiToken[1])
      return { status: 204 }
    }

    // Computers that report usage
    if (path === '/v1/usage/reporters' && method === 'GET') return { status: 200, body: { items: reporters } }
    if (path === '/v1/usage/reporters' && method === 'POST') {
      const body = input as unknown as Schemas['UsageReporterCreate']
      const created = {
        id: next(),
        name: body.name,
        account: body.account,
        agent_type: 'claude',
        last_report_at: null,
        created_at: now(),
      } satisfies Schemas['UsageReporter']
      reporters.unshift(created)
      return {
        status: 201,
        body: {
          reporter: created,
          token: `wku_mock_token_${counter}`,
        } satisfies Schemas['UsageReporterCreated'],
      }
    }
    const reporter = /^\/v1\/usage\/reporters\/([^/]+)$/.exec(path)
    if (reporter && method === 'DELETE') {
      if (!reporters.some((item) => item.id === reporter[1])) return problem(404, 'not_found')
      reporters = reporters.filter((item) => item.id !== reporter[1])
      return { status: 204 }
    }

    // The webhook of the signed-in person
    if (path === '/v1/me/webhook') {
      if (method === 'GET') return webhook ? { status: 200, body: webhook } : problem(404, 'not_found')
      if (method === 'PUT') {
        const body = input as unknown as Schemas['WebhookPut']
        if (!body.url.startsWith('https://')) {
          return invalid([{ field: 'url', code: 'invalid_format' }])
        }
        const created = webhook === null
        webhook = {
          url: body.url,
          enabled: body.enabled,
          created_at: webhook?.created_at ?? now(),
          last_delivery: webhook?.last_delivery ?? null,
        }
        return {
          status: 200,
          body: {
            ...webhook,
            secret: created ? `mock_secret_${counter++}` : null,
          } satisfies Schemas['WebhookSaved'],
        }
      }
      if (method === 'DELETE') {
        if (!webhook) return problem(404, 'not_found')
        webhook = null
        return { status: 204 }
      }
    }
    if (path === '/v1/me/webhook/secret' && method === 'POST') {
      if (!webhook) return problem(404, 'not_found')
      return { status: 200, body: { secret: `mock_secret_${counter++}` } satisfies Schemas['WebhookSecret'] }
    }

    // Settings and scheduler
    if (path === '/v1/settings' && method === 'GET') return { status: 200, body: settings }
    if (path === '/v1/settings' && method === 'PUT') {
      const body = input as unknown as Schemas['SettingsWrite']
      const errors: Schemas['FieldError'][] = []
      for (const [target, projectId] of Object.entries(body.suggestion_projects ?? {})) {
        const found = projects.find((p) => p.id === projectId)
        if (projectId && !found)
          errors.push({ field: `suggestion_projects.${target}`, code: 'unknown_project' })
        else if (found?.archived)
          errors.push({ field: `suggestion_projects.${target}`, code: 'archived_project' })
      }
      if (body.decisions_project) {
        const found = projects.find((p) => p.id === body.decisions_project)
        if (!found) errors.push({ field: 'decisions_project', code: 'unknown_project' })
        else if (found.archived) errors.push({ field: 'decisions_project', code: 'archived_project' })
      }
      if (errors.length > 0) return invalid(errors)
      // A missing field keeps its value, as on the server, and null clears the default run.
      settings = {
        independent_family: body.independent_family ?? settings.independent_family,
        suggestion_projects: body.suggestion_projects ?? settings.suggestion_projects,
        task_limits: body.task_limits ?? settings.task_limits,
        default_run: body.default_run === undefined ? (settings.default_run ?? null) : body.default_run,
        opinion_runs: body.opinion_runs ?? settings.opinion_runs ?? [],
        usage_review: body.usage_review ?? settings.usage_review,
        decisions_project:
          body.decisions_project === undefined
            ? (settings.decisions_project ?? null)
            : body.decisions_project,
      }
      return { status: 200, body: settings }
    }
    if (path === '/v1/budgets' && method === 'GET') return { status: 200, body: budgets }
    if (path === '/v1/budgets' && method === 'PUT') {
      budgets = (input as unknown as Schemas['BudgetUpdate'][]).map((budget) => ({
        account: budget.account,
        monthly_usd: budget.monthly_usd ?? null,
        daily_usd: budget.daily_usd ?? null,
        spent_usd: 0,
        spent_today_usd: 0,
        period_start: '2026-12-01T00:00:00Z',
        day_start: '2026-12-21T00:00:00Z',
        exceeded: false,
      }))
      for (const account of providerAccounts) {
        if (account.blocked_by === 'api_without_budget') account.blocked_by = blockOf(account)
      }
      return { status: 200, body: budgets }
    }
    if (path === '/v1/provider-accounts' && method === 'GET')
      return {
        status: 200,
        body: {
          items: providerAccounts,
          known_models: {
            claude: ['opus', 'sonnet', 'haiku'],
            codex: ['gpt-5.5', 'gpt-5.4'],
            antigravity: [],
            opencode: [],
          },
          thinking_levels: {
            claude: ['low', 'medium', 'high'],
            codex: ['low', 'medium', 'high'],
            antigravity: ['low', 'medium', 'high'],
            opencode: [],
          },
        } satisfies Schemas['ProviderAccountList'],
      }
    const programOf: Record<string, Schemas['AgentType']> = {
      anthropic: 'claude',
      openai: 'codex',
      google: 'antigravity',
      other: 'opencode',
    }
    const nameError = (name: string) => {
      if (providerAccounts.some((account) => account.name === name))
        return problem(400, 'validation_failed', { errors: [{ field: 'name', code: 'not_unique' }] })
      if (name === 'retired')
        return problem(400, 'validation_failed', {
          errors: [
            {
              field: 'name',
              code: 'name_in_history',
              detail: `No account is called ${name}, but earlier runs, sessions, budgets, runners or computers that report usage still use the name. Choose another one.`,
            },
          ],
        })
    }
    if (path === '/v1/provider-accounts' && method === 'POST') {
      const body = input as unknown as Schemas['ProviderAccountWrite']
      const refusal = nameError(body.name)
      if (refusal) return refusal
      const created: Schemas['ProviderAccount'] = {
        ...body,
        provider: programOf[body.family] ?? 'opencode',
        limits: [],
        usage: { today_tokens: 0, week_tokens: 0 },
        runners: [],
        paused_until: null,
        blocked_by: body.billing === 'unknown' ? 'billing_unknown' : checksOnAttach ? blockOf(body) : null,
      }
      providerAccounts.push(created)
      return { status: 201, body: created }
    }
    const accountPath = /^\/v1\/provider-accounts\/([^/]+)(?:\/runners\/([^/]+))?$/.exec(path)
    if (accountPath) {
      const found = providerAccounts.find((account) => account.name === accountPath[1])
      if (!found) return problem(404, 'not_found')
      const runnerId = accountPath[2]
      if (!runnerId && method === 'PATCH') {
        const changes = input as Schemas['ProviderAccountPatch']
        const from = found.name
        const to = changes.name ?? from
        if (to !== from) {
          const refusal = nameError(to)
          if (refusal) return refusal
          for (const host of runners)
            for (const capacity of host.capacity) if (capacity.account === from) capacity.account = to
          for (const budget of budgets) if (budget.account === from) budget.account = to
          for (const step of workflows.flatMap((workflow) => workflow.steps))
            for (const choice of [step.agent?.run, ...(step.agent?.fallbacks ?? [])])
              if (choice?.account === from) choice.account = to
        }
        Object.assign(found, changes)
        found.blocked_by =
          found.billing === 'unknown' ? 'billing_unknown' : checksOnAttach ? blockOf(found) : null
        return { status: 200, body: found }
      }
      if (!runnerId && method === 'DELETE') {
        const detach = url.searchParams.get('detach') === 'true'
        if (!detach && found.runners.length > 0)
          return problem(
            409,
            'invalid_state',
            `The account ${found.name} is on a runner and cannot be removed. Take it off the runners first`,
          )
        const names = (choice?: Schemas['RunChoice'] | null) => choice?.account === found.name
        const namedBy = [
          ...(names(settings.default_run) ? ['the setting default_run'] : []),
          ...((settings.opinion_runs ?? []).some(names) ? ['the setting opinion_runs'] : []),
          ...workflows
            .filter((workflow) =>
              workflow.steps.some((step) => [step.agent?.run, ...(step.agent?.fallbacks ?? [])].some(names)),
            )
            .map((workflow) => `the workflow ${workflow.name}`),
        ]
        if (namedBy.length > 0)
          return problem(
            409,
            'conflict',
            `The account ${found.name} is named by ${namedBy.join(', ')}. Choose another account there first`,
          )
        for (const on of [...found.runners]) takeOff(found, on.runner_id)
        providerAccounts = providerAccounts.filter((account) => account !== found)
        return { status: 204, body: null }
      }
      if (runnerId && method === 'PUT') {
        const host = runners.find((item) => item.id === runnerId)
        if (!host) return problem(404, 'not_found')
        const other = providerAccounts.find(
          (account) =>
            account !== found &&
            account.provider === found.provider &&
            account.runners.some((r) => r.runner_id === runnerId),
        )
        const replace = url.searchParams.get('replace') === 'true'
        const ofProgram = host.capacity.filter((capacity) => capacity.agent_type === found.provider)
        // The capacity of the default login.
        let held = ofProgram.find((capacity) => !capacity.sign_in_command?.startsWith('windkraft-runner'))
        // Without a default login, replacing takes the place of the only account of the program.
        if (replace && !held && ofProgram.length === 1) {
          held = ofProgram[0]!
          const replaced = held.account
          for (const account of providerAccounts) {
            if (account.name === replaced && account !== found) {
              account.runners = account.runners.filter((r) => r.runner_id !== runnerId)
            }
          }
          held.sign_in_command = commandOf(found.provider)
        }
        const holdsOther = other !== undefined || (!!held?.account && held.account !== found.name)
        // Claude Code and Codex take a further account beside the others. The other programs hold one.
        const several = found.provider === 'claude' || found.provider === 'codex'
        let further: string | null = null
        if (holdsOther && !replace && !several)
          return problem(
            409,
            'invalid_state',
            `The runner has the account ${other?.name ?? held?.account} for ${found.provider} already. Replace it on purpose`,
          )
        if (holdsOther && !replace) {
          further = found.name
          held = ofProgram.find((capacity) => capacity.account === found.name)
          if (!held) {
            held = {
              agent_type: found.provider,
              slots: 1,
              account: found.name,
              sign_in: signInOf('signed_out'),
              sign_in_command: commandOf(found.provider, found.name),
            }
            host.capacity.push(held)
          }
        } else {
          if (other) other.runners = other.runners.filter((r) => r.runner_id !== runnerId)
          if (held) held.account = found.name
        }
        if (!found.runners.some((r) => r.runner_id === runnerId)) {
          found.runners.push({
            runner_id: host.id,
            runner_name: host.name,
            agent_type: found.provider,
            slots: 1,
            sign_in: {
              state: 'signed_out',
              kind: null,
              ends_at: null,
              reason: found.provider === 'codex' ? 'incomplete_credentials' : 'not_signed_in',
              checked_at: null,
              checking: false,
            },
            sign_in_command: commandOf(found.provider, further),
          })
        }
        const onRunner = found.runners.find((r) => r.runner_id === runnerId)!
        if (checksOnAttach) {
          if (held) held.sign_in = signInOf(held.sign_in.state, true)
          onRunner.sign_in = signInOf(onRunner.sign_in.state, true)
        }
        return { status: 200, body: onRunner }
      }
      if (runnerId && method === 'DELETE') {
        takeOff(found, runnerId)
        return { status: 204, body: null }
      }
    }
    // Nothing blocks runs here. A test about the banner answers this path itself.
    if (path === '/v1/run-blockers' && method === 'GET') return { status: 200, body: { items: [] } }

    // Sources and incoming items
    if (path === '/v1/sources' && method === 'GET')
      return { status: 200, body: { ...page(sources), available_kinds: ['github', 'linear'] } }
    if (path === '/v1/sources' && method === 'POST') {
      const body = input as unknown as Schemas['SourceCreate']
      const errors: Schemas['FieldError'][] = []
      if (
        body.kind === 'github' &&
        !/^[A-Za-z0-9][A-Za-z0-9._-]*\/[A-Za-z0-9._-]+$/.test(body.repository ?? '')
      )
        errors.push({ field: 'repository', code: 'invalid_format' })
      if (body.kind === 'github' && sources.some((item) => item.repository === body.repository))
        errors.push({ field: 'repository', code: 'not_unique' })
      // The one repository the signed-in person cannot read.
      if (body.kind === 'github' && body.repository === 'example/private-api')
        errors.push({ field: 'repository', code: 'not_readable' })
      if (errors.length > 0) return invalid(errors)
      const created: Schemas['Source'] = {
        id: next(),
        kind: body.kind,
        name: body.name,
        repository: body.repository ?? null,
        team_id: body.team_id ?? null,
        linear_project_id: body.linear_project_id || null,
        project_id: body.project_id ?? projects[0]?.id ?? id(1),
        start_labels: body.start_labels ?? [],
        start_authors: body.start_authors ?? [],
        enabled: body.enabled ?? true,
        reconciled_at: null,
        created_at: now(),
        updated_at: now(),
      }
      sources.push(created)
      return { status: 201, body: created }
    }
    const source = /^\/v1\/sources\/([^/]+)$/.exec(path)
    if (source) {
      const found = sources.find((item) => item.id === source[1])
      if (!found) return problem(404, 'not_found')
      if (method === 'PATCH') {
        Object.assign(found, input, { updated_at: now() })
        return { status: 200, body: found }
      }
      if (method === 'DELETE') {
        sources = sources.filter((item) => item.id !== found.id)
        return { status: 204 }
      }
    }
    if (path === '/v1/incoming' && method === 'GET') {
      const state = url.searchParams.get('state')
      const items = incoming.filter((item) => !state || item.state === state)
      return {
        status: 200,
        body: { ...page(items), waiting_count: incoming.filter((item) => item.state === 'waiting').length },
      }
    }
    const decision = /^\/v1\/incoming\/([^/]+)\/(accept|ignore)$/.exec(path)
    if (decision && method === 'POST') {
      const found = incoming.find((item) => item.id === decision[1])
      if (!found) return problem(404, 'not_found')
      if (found.state !== 'waiting')
        return problem(409, 'invalid_state', 'The item is not waiting for a decision')
      found.state = decision[2] === 'accept' ? 'started' : 'ignored'
      if (decision[2] === 'accept') found.task_id = id(950)
      return { status: 200, body: found }
    }
    if (path === '/v1/scheduler' && method === 'GET') return { status: 200, body: scheduler }
    if (path === '/v1/scheduler' && method === 'PATCH') {
      scheduler = { ...scheduler, paused: (input as Schemas['SchedulerUpdate']).paused }
      return { status: 200, body: scheduler }
    }
    return null
  }

  /** Changes the workflow behind the back of the editor, so that a test can provoke a conflict. */
  function bump(workflowId: string) {
    const found = workflows.find((w) => w.id === workflowId)
    if (found) found.version += 1
  }

  /** A fresh installation: nothing was created yet. */
  function empty() {
    projects = []
    workflows = []
    runners = []
    providerAccounts = []
    hosts = []
    sources = []
    incoming = []
  }

  /** A further project without a release, first in the list. */
  const addProjectFirst = (name: string) => {
    const added = { ...structuredClone(seed.project), id: next(), name }
    projects.unshift(added)
    return added
  }
  const archiveProject = (projectId: string) => {
    for (const p of projects) if (p.id === projectId) p.archived = true
  }

  return {
    addProjectFirst,
    archiveProject,
    projects: () => projects,
    reset,
    route,
    bump,
    empty,
    setUpHost,
    finishInstall(success: boolean) {
      const runner = runners[0]!
      const operation = hosts.find((host) => host.runner_id === runner.id)?.last_operation
      if (!operation || operation.state !== 'running') throw new Error('No running installation')
      operation.state = success ? 'succeeded' : 'failed'
      operation.steps = [{ key: 'agents', state: success ? 'succeeded' : 'failed', message: '' }]
      if (success) {
        runner.agent_types = ['codex']
        runner.last_seen_at = now()
        report(runner, 'codex', signInOf('signed_out'))
      }
    },
    runnerAnswers,
    finishSignIn,
    lastWorkflow: () => lastWorkflow,
  }
}
