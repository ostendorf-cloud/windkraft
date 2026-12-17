// The part of the mock API for projects, workflows, agent profiles, runners, settings and the
// scheduler. It keeps its data in memory and checks what the contract says a server checks.
import type { components } from '@windkraft/api-client'

type Schemas = components['schemas']

export interface Answer {
  status: number
  body?: unknown
  /** The media type of a body that is not JSON. */
  type?: string
}

const id = (n: number) => `0192f0a0-0000-7000-8000-${String(n).padStart(12, '0')}`

function problem(status: number, code: Schemas['ErrorCode'], errors?: Schemas['FieldError'][]): Answer {
  return {
    status,
    body: {
      type: 'about:blank',
      title: code,
      status,
      code,
      ...(errors ? { errors } : {}),
    } satisfies Schemas['Problem'],
  }
}

const invalid = (errors: Schemas['FieldError'][]) => problem(422, 'validation_failed', errors)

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

const page = <T>(items: T[]) => ({ items, next_cursor: null })

export function createAdmin(seed: Seed) {
  let counter = 7000
  let projects: Schemas['Project'][] = []
  let workflows: Schemas['Workflow'][] = []
  let profiles: Schemas['AgentProfile'][] = []
  let runners: Schemas['Runner'][] = []
  let settings: Schemas['Settings'] = { suggestion_projects: { tool: null, prompt: null, skill: null } }
  let scheduler: Schemas['Scheduler'] = { paused: false, agent_types: [], limit_pauses: [], waiting: 0 }

  function reset() {
    counter = 7000
    projects = [structuredClone(seed.project)]
    workflows = [structuredClone(seed.workflow)]
    profiles = [
      {
        id: id(40),
        name: 'claude-sonnet',
        agent_type: 'claude',
        model: 'sonnet',
        arguments: [],
        created_at: '2026-12-01T10:00:00Z',
        updated_at: '2026-12-01T10:00:00Z',
      },
    ]
    runners = [structuredClone(seed.runner)]
    settings = { suggestion_projects: { tool: null, prompt: null, skill: null } }
    scheduler = {
      paused: false,
      agent_types: [{ agent_type: 'claude', slots: 2, running: 1 }],
      limit_pauses: [{ account: 'personal', agent_type: 'claude', paused_until: '2026-12-17T18:00:00Z' }],
      waiting: 0,
    }
  }
  reset()

  const now = () => new Date().toISOString()
  const next = () => id(counter++)

  /** The checks the server makes of a workflow body. */
  function checkWorkflow(body: Schemas['WorkflowWrite']): Schemas['FieldError'][] {
    const errors: Schemas['FieldError'][] = []
    const keys = new Set<string>()
    body.steps.forEach((step, i) => {
      // A marker, so that a test can make the server refuse a field of a step.
      if (step.name === 'Refuse me') errors.push({ field: `steps[${i}].name`, code: 'too_long' })
      if (reserved.includes(step.key)) errors.push({ field: `steps[${i}].key`, code: 'reserved_key' })
      else if (keys.has(step.key)) errors.push({ field: `steps[${i}].key`, code: 'not_unique' })
      keys.add(step.key)
    })
    body.steps.forEach((step, i) => {
      step.outcomes.forEach((outcome, j) => {
        const known = ['next', 'done', 'canceled', ...keys]
        if (!known.includes(outcome.to))
          errors.push({ field: `steps[${i}].outcomes[${j}].to`, code: 'unknown_step' })
      })
      if (step.type === 'agent' && !profiles.some((p) => p.name === step.agent?.agent_profile)) {
        errors.push({ field: `steps[${i}].agent.agent_profile`, code: 'unknown_agent_profile' })
      }
    })
    return errors
  }

  function route(
    method: string,
    path: string,
    url: URL,
    input: Record<string, unknown>,
    raw: string,
  ): Answer | null {
    // Projects
    if (path === '/api/v1/projects' && method === 'GET') {
      const archived = url.searchParams.get('archived') === 'true'
      return { status: 200, body: page(projects.filter((p) => p.archived === archived)) }
    }
    if (path === '/api/v1/projects' && method === 'POST') {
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
        created_at: now(),
        updated_at: now(),
      } satisfies Schemas['Project']
      projects.push(created)
      return { status: 201, body: created }
    }
    const project = /^\/api\/v1\/projects\/([^/]+)$/.exec(path)
    if (project && method === 'PATCH') {
      const found = projects.find((p) => p.id === project[1])
      if (!found) return problem(404, 'not_found')
      const changes = input as Schemas['ProjectUpdate']
      if (changes.archived === true && seed.openTasks() && found.id === seed.project.id)
        return problem(409, 'invalid_state')
      if (
        changes.repository_url !== undefined &&
        changes.repository_url !== found.repository_url &&
        seed.openTasks() &&
        found.id === seed.project.id
      ) {
        return invalid([{ field: 'repository_url', code: 'in_use' }])
      }
      Object.assign(found, changes, { updated_at: now() })
      return { status: 200, body: found }
    }

    // Workflows
    if (path === '/api/v1/workflows' && method === 'GET') return { status: 200, body: page(workflows) }
    if (path === '/api/v1/workflows' && method === 'POST') {
      const body = input as unknown as Schemas['WorkflowWrite']
      const errors = checkWorkflow(body)
      if (errors.length > 0) return invalid(errors)
      const created = {
        id: next(),
        name: body.name,
        version: 1,
        steps: body.steps,
        created_at: now(),
        updated_at: now(),
      }
      workflows.push(created)
      return { status: 201, body: created }
    }
    if (path === '/api/v1/workflows/import' && method === 'POST') {
      // The stand-in reads the name and one marker. A real server parses the YAML.
      const name = /^name:\s*(.+)$/m.exec(raw)?.[1]?.trim() ?? 'Imported'
      if (raw.includes('unknown_target'))
        return invalid([{ field: 'steps[1].outcomes[0].to', code: 'unknown_step' }])
      const created = {
        id: next(),
        name,
        version: 1,
        steps: structuredClone(seed.workflow.steps),
        created_at: now(),
        updated_at: now(),
      } satisfies Schemas['Workflow']
      workflows.push(created)
      return { status: 201, body: created }
    }
    const workflow = /^\/api\/v1\/workflows\/([^/]+)(\/export)?$/.exec(path)
    if (workflow) {
      const found = workflows.find((w) => w.id === workflow[1])
      if (!found) return problem(404, 'not_found')
      if (workflow[2] && method === 'GET') {
        return { status: 200, type: 'application/yaml', body: `name: ${found.name}\nsteps: []\n` }
      }
      if (method === 'GET') return { status: 200, body: found }
      if (method === 'PUT') {
        const body = input as unknown as Schemas['WorkflowReplace']
        if (body.version !== found.version) return problem(409, 'conflict')
        const errors = checkWorkflow(body)
        if (errors.length > 0) return invalid(errors)
        Object.assign(found, {
          name: body.name,
          steps: body.steps,
          version: found.version + 1,
          updated_at: now(),
        })
        return { status: 200, body: found }
      }
    }

    // Agent profiles
    if (path === '/api/v1/agent-profiles' && method === 'GET') return { status: 200, body: page(profiles) }
    if (path === '/api/v1/agent-profiles' && method === 'POST') {
      const body = input as unknown as Schemas['AgentProfileWrite']
      if (profiles.some((p) => p.name === body.name)) return invalid([{ field: 'name', code: 'not_unique' }])
      const created = {
        id: next(),
        ...body,
        arguments: body.arguments ?? [],
        created_at: now(),
        updated_at: now(),
      } satisfies Schemas['AgentProfile']
      profiles.push(created)
      return { status: 201, body: created }
    }
    const profile = /^\/api\/v1\/agent-profiles\/([^/]+)$/.exec(path)
    if (profile && method === 'PUT') {
      const found = profiles.find((p) => p.id === profile[1])
      if (!found) return problem(404, 'not_found')
      const body = input as unknown as Schemas['AgentProfileWrite']
      const named = workflows.some((w) => w.steps.some((s) => s.agent?.agent_profile === found.name))
      if (body.name !== found.name && named) return invalid([{ field: 'name', code: 'in_use' }])
      Object.assign(found, body, { updated_at: now() })
      return { status: 200, body: found }
    }

    // Runners
    if (path === '/api/v1/runners' && method === 'GET') return { status: 200, body: page(runners) }
    if (path === '/api/v1/runners' && method === 'POST') {
      const body = input as unknown as Schemas['RunnerWrite']
      const created = {
        id: next(),
        ...body,
        connected: false,
        last_seen_at: null,
        version: null,
        agent_types: [],
        problems: [],
        created_at: now(),
        updated_at: now(),
      } satisfies Schemas['Runner']
      runners.push(created)
      return {
        status: 201,
        body: { runner: created, token: `wkr_mock_token_${counter}` } satisfies Schemas['RunnerWithToken'],
      }
    }
    const runner = /^\/api\/v1\/runners\/([^/]+)(\/rotate-token)?$/.exec(path)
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
      if (method === 'PUT') {
        Object.assign(found, input, { updated_at: now() })
        return { status: 200, body: found }
      }
    }

    // Settings and scheduler
    if (path === '/api/v1/settings' && method === 'GET') return { status: 200, body: settings }
    if (path === '/api/v1/settings' && method === 'PUT') {
      const body = input as unknown as Schemas['Settings']
      const errors: Schemas['FieldError'][] = []
      for (const [target, projectId] of Object.entries(body.suggestion_projects)) {
        const found = projects.find((p) => p.id === projectId)
        if (projectId && !found)
          errors.push({ field: `suggestion_projects.${target}`, code: 'unknown_project' })
        else if (found?.archived)
          errors.push({ field: `suggestion_projects.${target}`, code: 'archived_project' })
      }
      if (errors.length > 0) return invalid(errors)
      settings = body
      return { status: 200, body: settings }
    }
    if (path === '/api/v1/scheduler' && method === 'GET') return { status: 200, body: scheduler }
    if (path === '/api/v1/scheduler' && method === 'PATCH') {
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

  return { reset, route, bump }
}
