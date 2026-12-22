// SPDX-License-Identifier: Elastic-2.0

import { agentTypes, type Schemas } from '@windkraft/api-client'
import { familyOfProvider } from './providers'
import type { FormErrors } from './task-forms'

// The rules of the forms for projects and runners.

/** The pattern of the contract for the repository of a project. */
export const repositoryPattern =
  /^(git@github\.com:|https:\/\/github\.com\/)[A-Za-z0-9][A-Za-z0-9._-]*\/[A-Za-z0-9._-]+(\.git)?$/
export const branchPattern = /^[A-Za-z0-9._/-]+$/
export const accountPattern = /^[a-z0-9][a-z0-9._-]*$/

export interface ProjectValues {
  name: string
  repository_url: string
  default_branch: string
  workflow_id: string
  /** Empty means every runner. */
  runner_ids: string[]
  default_ask_level: Schemas['AskLevel']
  /** Whether the repository is private. */
  private: boolean
  require_signoff: boolean
  require_signature: boolean
  /** One pattern a line, written like the lines of a .gitignore file. */
  blocked_paths: string
}

/** The limits of the push rule of the contract. */
export const maxBlockedPaths = 100
export const maxBlockedPathLength = 200

/** The patterns of the text area: one a line, empty lines dropped. */
export function blockedPathList(text: string): string[] {
  return text
    .split('\n')
    .map((line) => line.trim())
    .filter((line) => line !== '')
}

export function blockedPathText(paths: readonly string[]): string {
  return paths.join('\n')
}

/**
 * The workflow a new project starts with: the built-in `Default`, wherever the list has it. The server
 * sorts the list by name, so the first entry is another one. Without `Default` it is the first.
 */
export function defaultWorkflowId(
  workflows: readonly Pick<Schemas['Workflow'], 'id' | 'name' | 'built_in'>[],
): string {
  const preset = workflows.find((item) => item.built_in && item.name === 'Default') ?? workflows[0]
  return preset?.id ?? ''
}

export function validateProject(values: ProjectValues): FormErrors {
  const errors: FormErrors = {}
  const name = values.name.trim()
  if (name === '') errors.name = 'errors.field.required'
  else if (name.length > 100) errors.name = 'errors.field.too_long'
  const url = values.repository_url.trim()
  if (url === '') errors.repository_url = 'errors.field.required'
  else if (url.length > 300) errors.repository_url = 'errors.field.too_long'
  else if (!repositoryPattern.test(url)) errors.repository_url = 'errors.field.invalid_format'
  const branch = values.default_branch.trim()
  if (branch === '') errors.default_branch = 'errors.field.required'
  else if (branch.length > 200) errors.default_branch = 'errors.field.too_long'
  else if (!branchPattern.test(branch)) errors.default_branch = 'errors.field.invalid_format'
  if (values.workflow_id === '') errors.workflow_id = 'errors.field.required'
  const paths = blockedPathList(values.blocked_paths)
  if (paths.length > maxBlockedPaths || paths.some((path) => path.length > maxBlockedPathLength)) {
    errors.blocked_paths = 'errors.field.too_long'
  }
  return errors
}

export function projectBody(values: ProjectValues): Schemas['ProjectCreate'] {
  return {
    name: values.name.trim(),
    repository_url: values.repository_url.trim(),
    default_branch: values.default_branch.trim(),
    workflow_id: values.workflow_id,
    runner_ids: [...values.runner_ids],
    default_ask_level: values.default_ask_level,
    private: values.private,
    push_rule: {
      require_signoff: values.require_signoff,
      require_signature: values.require_signature,
      blocked_paths: blockedPathList(values.blocked_paths),
    },
  }
}

export interface RunnerValues {
  name: string
  /** The runner priority as typed. */
  priority: string
  enabled: boolean
  /** Whether the runs of the runner get a read-only token for the API. */
  readAccess: boolean
  /** Slots as typed, by the key of a field. */
  slots: Record<string, string>
  /** The fields of the slots, in the order of the capacities that are sent. */
  fields?: SlotField[]
}

/** One field of slots: of a program, or of one account of a program the runner has several of. */
export interface SlotField {
  key: string
  type: Schemas['AgentType']
  account: string | null
}

export function slotFields(runner?: Pick<Schemas['Runner'], 'capacity'>): SlotField[] {
  return agentTypes.flatMap((type) => {
    const accounts = runner?.capacity.filter((item) => item.agent_type === type) ?? []
    if (accounts.length < 2) return [{ key: type, type, account: null }]
    return accounts.map((item) => ({ key: `${type}/${item.account}`, type, account: item.account }))
  })
}

/** A new runner gets one slot of `claude`. The other types stay off until a host sets them up. */
export function emptySlots(): Record<string, string> {
  return Object.fromEntries(agentTypes.map((type) => [type, type === 'claude' ? '1' : '0']))
}

export function validateRunner(values: RunnerValues): FormErrors {
  const errors: FormErrors = {}
  const name = values.name.trim()
  if (name === '') errors.name = 'errors.field.required'
  else if (name.length > 60) errors.name = 'errors.field.too_long'
  const priority = Number(values.priority)
  if (values.priority.trim() === '' || !Number.isInteger(priority) || Math.abs(priority) > 100) {
    errors.priority = 'errors.field.out_of_range'
  }
  for (const [type, text] of Object.entries(values.slots)) {
    const slots = Number(text)
    if (text.trim() === '' || !Number.isInteger(slots) || slots < 0 || slots > 50) {
      errors[`capacity.${type}`] = 'errors.field.out_of_range'
    }
  }
  return errors
}

export function runnerBody(values: RunnerValues): Schemas['RunnerWrite'] {
  return {
    name: values.name.trim(),
    enabled: values.enabled,
    read_access: values.readAccess,
    priority: Number(values.priority),
    capacity: (values.fields ?? slotFields()).map((field) => ({
      agent_type: field.type,
      slots: Number(values.slots[field.key] ?? 0),
      ...(field.account ? { account: field.account } : {}),
    })),
  }
}

export function runnerValues(runner: Schemas['Runner']): RunnerValues {
  // A type the runner has no capacity for is off, whatever a new runner gets by default.
  const fields = slotFields(runner)
  const slots = Object.fromEntries(
    fields.map((field) => {
      const item = runner.capacity.find(
        (c) => c.agent_type === field.type && (field.account === null || c.account === field.account),
      )
      return [field.key, String(item?.slots ?? 0)]
    }),
  )
  return {
    name: runner.name,
    priority: String(runner.priority),
    enabled: runner.enabled,
    readAccess: runner.read_access,
    slots,
    fields,
  }
}

/** Toggles a runner in the list of allowed runners. `null` as the ID chooses every runner. */
export function toggleRunner(ids: readonly string[], id: string | null): string[] {
  if (id === null) return []
  return ids.includes(id) ? ids.filter((item) => item !== id) : [...ids, id]
}

/** The parts of the settings that a form of another part passes on unchanged. */
export type SettingsRest = Partial<
  Pick<Schemas['Settings'], 'independent_family' | 'default_run' | 'initiative_turns' | 'initiative_run'>
>

/**
 * What runs the steps and the conversation. A replace of the settings sets the two choices as sent, so
 * every form passes the current ones on, or they would be cleared.
 */
export function keepRuns(
  current: Pick<Schemas['Settings'], 'default_run' | 'initiative_turns' | 'initiative_run'>,
): Pick<Schemas['Settings'], 'default_run' | 'initiative_turns' | 'initiative_run'> {
  return {
    default_run: current.default_run ?? null,
    initiative_turns: current.initiative_turns,
    initiative_run: current.initiative_run ?? null,
  }
}

/**
 * The change a settings form sends. The settings are replaced as a whole, so the form of one part
 * passes the current value of the other. An empty choice is `null`: the suggestions stay comments.
 */
export function settingsBody(
  choice: Record<'tool' | 'prompt' | 'skill', string>,
  rest: SettingsRest = {},
): Schemas['Settings'] {
  const pick = (value: string) => (value === '' ? null : value)
  return {
    independent_family: rest.independent_family ?? false,
    suggestion_projects: { tool: pick(choice.tool), prompt: pick(choice.prompt), skill: pick(choice.skill) },
    ...keepRuns({
      default_run: rest.default_run,
      initiative_turns: rest.initiative_turns,
      initiative_run: rest.initiative_run,
    }),
  }
}

/** A provider account as the dialog holds it: the reserve is text until it is saved. */
export interface ProviderValues {
  name: string
  billing: Schemas['ProviderBilling']
  reserve: string
  publicProjects: boolean
  /** The runners the account is on after the save. */
  runnerIds: string[]
}

export function providerValues(account?: Schemas['ProviderAccount']): ProviderValues {
  return {
    name: account?.name ?? '',
    billing: account?.billing ?? 'subscription',
    reserve: String(account?.reserve_percent ?? 20),
    publicProjects: account?.public_projects ?? false,
    runnerIds: account?.runners.map((runner) => runner.runner_id) ?? [],
  }
}

export function validateProvider(values: ProviderValues, taken: readonly string[] = []): FormErrors {
  const errors: FormErrors = {}
  const name = values.name.trim()
  if (name === '') errors.name = 'errors.field.required'
  else if (name.length > 60) errors.name = 'errors.field.too_long'
  else if (!accountPattern.test(name)) errors.name = 'errors.field.invalid_format'
  else if (taken.includes(name)) errors.name = 'errors.field.not_unique'
  const text = values.reserve.trim()
  const reserve = Number(text)
  if (text === '' || !Number.isInteger(reserve) || reserve < 0 || reserve > 90)
    errors.reserve = 'errors.field.out_of_range'
  return errors
}

/** The body of `POST /provider-accounts`. The family follows from the program. */
export function providerCreateBody(
  provider: Schemas['AgentType'],
  values: ProviderValues,
): Schemas['ProviderAccountWrite'] {
  return {
    name: values.name.trim(),
    family: familyOfProvider[provider],
    billing: values.billing,
    reserve_percent: Number(values.reserve.trim()),
    public_projects: values.publicProjects,
  }
}

/** The body of `PATCH /provider-accounts/{name}`. `current` is the name the account has: it is sent only when it changes. */
export function providerPatchBody(values: ProviderValues, current: string): Schemas['ProviderAccountPatch'] {
  const name = values.name.trim()
  return {
    ...(name === current ? {} : { name }),
    billing: values.billing,
    reserve_percent: Number(values.reserve.trim()),
    public_projects: values.publicProjects,
  }
}

/** The runners to put the account on and to take it off, from what it has and what the person chose. */
export function runnerChanges(
  current: readonly string[],
  wanted: readonly string[],
): { attach: string[]; detach: string[] } {
  return {
    attach: wanted.filter((id) => !current.includes(id)),
    detach: current.filter((id) => !wanted.includes(id)),
  }
}

/** The page where OpenAI says a stored ChatGPT sign-in does not belong in automation on public repositories. */
export const codexPublicRepoWarningUrl = 'https://learn.chatgpt.com/docs/auth/ci-cd-auth'

/** Whether the account is a stored ChatGPT sign-in, which OpenAI warns against on public repositories. */
export function storedSignInWarning(
  provider: Schemas['AgentType'],
  billing: Schemas['ProviderBilling'],
): boolean {
  return provider === 'codex' && billing === 'subscription'
}
