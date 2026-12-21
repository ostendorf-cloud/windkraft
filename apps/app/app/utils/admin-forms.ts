// SPDX-License-Identifier: Elastic-2.0

import { agentTypes, type Schemas } from '@windkraft/api-client'
import type { FormErrors } from './task-forms'

// The rules of the forms for projects, agent profiles and runners.

/** The pattern of the contract for the repository of a project. */
export const repositoryPattern =
  /^(git@github\.com:|https:\/\/github\.com\/)[A-Za-z0-9][A-Za-z0-9._-]*\/[A-Za-z0-9._-]+(\.git)?$/
export const branchPattern = /^[A-Za-z0-9._/-]+$/
export const profileNamePattern = /^[a-z0-9][a-z0-9._-]*$/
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
  }
}

export interface ProfileValues {
  name: string
  agent_type: Schemas['AgentType']
  model: string
  arguments: string[]
}

export function validateProfile(values: ProfileValues): FormErrors {
  const errors: FormErrors = {}
  const name = values.name.trim()
  if (name === '') errors.name = 'errors.field.required'
  else if (name.length > 60) errors.name = 'errors.field.too_long'
  else if (!profileNamePattern.test(name)) errors.name = 'errors.field.invalid_format'
  const model = values.model.trim()
  if (model === '') errors.model = 'errors.field.required'
  else if (model.length > 100) errors.model = 'errors.field.too_long'
  if (values.arguments.length > 20) errors.arguments = 'errors.field.too_long'
  values.arguments.forEach((argument, index) => {
    if (argument.length > 200) errors[`arguments[${index}]`] = 'errors.field.too_long'
  })
  return errors
}

/** Empty rows are dropped. Every other value is one argument and is kept as typed. */
export function profileBody(values: ProfileValues): Schemas['AgentProfileWrite'] {
  return {
    name: values.name.trim(),
    agent_type: values.agent_type,
    model: values.model.trim(),
    arguments: values.arguments.filter((argument) => argument.trim() !== ''),
  }
}

export interface RunnerValues {
  name: string
  account: string
  enabled: boolean
  /** Whether the runs of the runner get a read-only token for the API. */
  readAccess: boolean
  /** Slots per agent type, as typed. */
  slots: Record<string, string>
  /** The provider account per agent type. Empty means the account of the runner. */
  accounts: Record<string, string>
}

/** No agent type has an account of its own: all use the account of the runner. */
export function emptyAccounts(): Record<string, string> {
  return Object.fromEntries(agentTypes.map((type) => [type, '']))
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
  const account = values.account.trim()
  if (account === '') errors.account = 'errors.field.required'
  else if (account.length > 60) errors.account = 'errors.field.too_long'
  else if (!accountPattern.test(account)) errors.account = 'errors.field.invalid_format'
  for (const [type, own] of Object.entries(values.accounts)) {
    const value = own.trim()
    if (value.length > 60) errors[`account.${type}`] = 'errors.field.too_long'
    else if (value !== '' && !accountPattern.test(value))
      errors[`account.${type}`] = 'errors.field.invalid_format'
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
    account: values.account.trim(),
    enabled: values.enabled,
    read_access: values.readAccess,
    capacity: agentTypes.map((type) => {
      const own = (values.accounts[type] ?? '').trim()
      return {
        agent_type: type,
        slots: Number(values.slots[type] ?? 0),
        ...(own === '' ? {} : { account: own }),
      }
    }),
  }
}

export function runnerValues(runner: Schemas['Runner']): RunnerValues {
  // A type the runner has no capacity for is off, whatever a new runner gets by default.
  const slots = Object.fromEntries(agentTypes.map((type) => [type, '0']))
  const accounts = emptyAccounts()
  for (const item of runner.capacity) {
    slots[item.agent_type] = String(item.slots)
    // An account that equals the one of the runner is the default: the form shows the field empty.
    if (item.account && item.account !== runner.account) accounts[item.agent_type] = item.account
  }
  return {
    name: runner.name,
    account: runner.account,
    enabled: runner.enabled,
    readAccess: runner.read_access,
    slots,
    accounts,
  }
}

/** Toggles a runner in the list of allowed runners. `null` as the ID chooses every runner. */
export function toggleRunner(ids: readonly string[], id: string | null): string[] {
  if (id === null) return []
  return ids.includes(id) ? ids.filter((item) => item !== id) : [...ids, id]
}

export type SkillsValues = Schemas['Settings']['skills']

const noSkills: SkillsValues = { repository_url: '', ref: '' }

/** The parts of the settings that a form of another part passes on unchanged. */
export type SettingsRest = Partial<Pick<Schemas['Settings'], 'independent_family' | 'skills'>>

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
    skills: { ...(rest.skills ?? noSkills) },
  }
}

/** The change the skills form sends: the trimmed repository and ref, with the rest as it is. */
export function skillsBody(
  values: SkillsValues,
  current: Pick<Schemas['Settings'], 'independent_family' | 'suggestion_projects'>,
): Schemas['Settings'] {
  return {
    independent_family: current.independent_family,
    suggestion_projects: { ...current.suggestion_projects },
    skills: { repository_url: values.repository_url.trim(), ref: values.ref.trim() },
  }
}

/** A provider account as the form holds it: the reserve is text until it is saved. */
export interface ProviderDraft {
  name: string
  family: Schemas['ProviderFamily']
  billing: Schemas['ProviderBilling']
  extra_usage: boolean
  reserve: string
  public_projects: boolean
}

export function providerDrafts(accounts: Schemas['ProviderAccount'][]): ProviderDraft[] {
  return accounts.map((account) => ({
    name: account.name,
    family: account.family,
    billing: account.billing,
    extra_usage: account.extra_usage,
    reserve: String(account.reserve_percent),
    public_projects: account.public_projects,
  }))
}

export type ProviderProblem = 'name' | 'duplicate' | 'reserve'

/**
 * The body of `PUT /provider-accounts`, or the problems of the form: a name that does not fit the pattern or is
 * twice in the list, a reserve that is not a whole number from 0 to 90.
 */
export function providerBody(drafts: ProviderDraft[]): {
  body: Schemas['ProviderAccountWrite'][]
  errors: Record<number, ProviderProblem>
} {
  const body: Schemas['ProviderAccountWrite'][] = []
  const errors: Record<number, ProviderProblem> = {}
  const seen = new Set<string>()
  drafts.forEach((draft, index) => {
    const name = draft.name.trim()
    const text = draft.reserve.trim()
    const reserve = Number(text)
    if (!accountPattern.test(name) || name.length > 60) errors[index] = 'name'
    else if (seen.has(name)) errors[index] = 'duplicate'
    else if (text === '' || !Number.isInteger(reserve) || reserve < 0 || reserve > 90)
      errors[index] = 'reserve'
    else {
      seen.add(name)
      body.push({
        name,
        family: draft.family,
        billing: draft.billing,
        extra_usage: draft.extra_usage,
        reserve_percent: reserve,
        public_projects: draft.public_projects,
      })
    }
  })
  return { body, errors }
}

/** The page where OpenAI says a stored ChatGPT sign-in does not belong in automation on public repositories. */
export const codexPublicRepoWarningUrl = 'https://learn.chatgpt.com/docs/auth/ci-cd-auth'

/** Whether the account is a stored ChatGPT sign-in, which OpenAI warns against on public repositories. */
export function storedSignInWarning(draft: Pick<ProviderDraft, 'family' | 'billing'>): boolean {
  return draft.family === 'openai' && draft.billing === 'subscription'
}
