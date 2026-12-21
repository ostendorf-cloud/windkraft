// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { FormErrors } from './task-forms'

// The rules of the form of a host and the readings of an operation.

/** A user name on a Linux host. */
export const hostUserPattern = /^[a-z_][a-z0-9_-]{0,31}$/
const labelPattern = /^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$/

export interface HostValues {
  name: string
  address: string
  /** The port as typed. */
  port: string
  login_user: string
  /** `keep` is only for a host that exists: the key stays. */
  key_source: Schemas['HostKeySource'] | 'keep'
  private_key: string
}

export function hostValues(host?: Schemas['Host']): HostValues {
  return host
    ? {
        name: host.name,
        address: host.address,
        port: String(host.port),
        login_user: host.login_user,
        key_source: 'keep',
        private_key: '',
      }
    : { name: '', address: '', port: '22', login_user: 'root', key_source: 'generate', private_key: '' }
}

function validAddress(value: string): boolean {
  if (/^\d{1,3}(\.\d{1,3}){3}$/.test(value)) return value.split('.').every((part) => Number(part) <= 255)
  if (value.includes(':')) return /^[0-9a-fA-F:.]+$/.test(value)
  return value.length <= 253 && value.split('.').every((label) => labelPattern.test(label))
}

export function validateHost(values: HostValues): FormErrors {
  const errors: FormErrors = {}
  const name = values.name.trim()
  if (name === '') errors.name = 'errors.field.required'
  else if (name.length > 60) errors.name = 'errors.field.too_long'
  const address = values.address.trim()
  if (address === '') errors.address = 'errors.field.required'
  else if (!validAddress(address)) errors.address = 'errors.field.invalid_format'
  const port = values.port.trim()
  if (port === '') errors.port = 'errors.field.required'
  else if (!/^\d+$/.test(port) || Number(port) < 1 || Number(port) > 65535)
    errors.port = 'errors.field.out_of_range'
  if (values.login_user === '') errors.login_user = 'errors.field.required'
  else if (!hostUserPattern.test(values.login_user)) errors.login_user = 'errors.field.invalid_format'
  if (values.key_source === 'paste' && values.private_key.trim() === '')
    errors.private_key = 'errors.field.required'
  return errors
}

export function hostCreateBody(values: HostValues): Schemas['HostCreate'] {
  const paste = values.key_source === 'paste'
  return {
    name: values.name.trim(),
    address: values.address.trim(),
    port: Number(values.port),
    login_user: values.login_user,
    key_source: paste ? 'paste' : 'generate',
    ...(paste ? { private_key: values.private_key } : {}),
  }
}

export function hostUpdateBody(values: HostValues): Schemas['HostUpdate'] {
  const body: Schemas['HostUpdate'] = {
    name: values.name.trim(),
    address: values.address.trim(),
    port: Number(values.port),
    login_user: values.login_user,
  }
  if (values.key_source === 'generate') body.key_source = 'generate'
  if (values.key_source === 'paste') {
    body.key_source = 'paste'
    body.private_key = values.private_key
  }
  return body
}

/** How long a step took, in milliseconds. Null while it has not ended. */
export function stepMillis(step: Schemas['HostStep']): number | null {
  if (!step.started_at || !step.ended_at) return null
  return Math.max(0, Date.parse(step.ended_at) - Date.parse(step.started_at))
}

/** The line for `~/.ssh/authorized_keys` of the login user. */
export function authorizedKeysCommand(publicKey: string): string {
  return `echo '${publicKey.replaceAll("'", "'\\''")}' >> ~/.ssh/authorized_keys`
}

/** The form of a setup. The logins live in this object only while the dialog is open. */
export interface SetupValues {
  runner_name: string
  /** One `owner` or `owner/repository` on each line. */
  repositories: string
  codex: boolean
  antigravity: boolean
  /** The Claude slots as typed. */
  claude_slots: string
  git_name: string
  git_email: string
  signing_key: string
  gh_token: string
  claude_env: string
  mise_env: string
  claude_settings: string
  claude_json: string
  /** One plugin on each line: `owner/repository ref plugin@marketplace`. */
  plugins: string
}

export function setupValues(options: { codex?: boolean; antigravity?: boolean } = {}): SetupValues {
  return {
    runner_name: '',
    repositories: '',
    codex: options.codex ?? false,
    antigravity: options.antigravity ?? false,
    claude_slots: '1',
    git_name: '',
    git_email: '',
    signing_key: '',
    gh_token: '',
    claude_env: '',
    mise_env: '',
    claude_settings: '',
    claude_json: '',
    plugins: '',
  }
}

const envLine = /^[A-Za-z_][A-Za-z0-9_]*=.*$/
const branchNames = new Set(['main', 'master', 'develop', 'dev', 'trunk', 'head'])

function lines(text: string): string[] {
  return text
    .split('\n')
    .map((line) => line.trim())
    .filter((line) => line !== '')
}

function validEnv(text: string): boolean {
  return lines(text).every((line) => line.startsWith('#') || envLine.test(line))
}

function validJson(text: string): boolean {
  if (text.trim() === '') return true
  try {
    const value: unknown = JSON.parse(text)
    return typeof value === 'object' && value !== null && !Array.isArray(value)
  } catch {
    return false
  }
}

/** The plugins of the form, or null for a line that is not `owner/repository ref plugin@marketplace`. */
export function parsePlugins(text: string): Schemas['HostSetupPlugin'][] | null {
  const out: Schemas['HostSetupPlugin'][] = []
  for (const line of lines(text)) {
    const [marketplace, ref, plugin, ...rest] = line.split(/\s+/)
    if (!marketplace || !ref || !plugin || rest.length > 0) return null
    if (!/^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/.test(marketplace) || !/^[^@\s]+@[^@\s]+$/.test(plugin))
      return null
    out.push({ marketplace, ref, plugin })
  }
  return out
}

export function validateSetup(values: SetupValues): FormErrors {
  const errors: FormErrors = {}
  const name = values.runner_name.trim()
  if (name === '') errors.runner_name = 'errors.field.required'
  else if (name.length > 60) errors.runner_name = 'errors.field.too_long'
  const repositories = lines(values.repositories)
  if (repositories.length === 0) errors.repositories = 'errors.field.required'
  else if (!repositories.every((r) => /^[A-Za-z0-9_.-]+(\/[A-Za-z0-9_.-]+)?$/.test(r)))
    errors.repositories = 'errors.field.invalid_format'
  const slots = values.claude_slots.trim()
  if (!/^\d+$/.test(slots) || Number(slots) < 1 || Number(slots) > 50)
    errors.claude_slots = 'errors.field.out_of_range'
  if (values.signing_key.trim() !== '' && !values.signing_key.includes('PRIVATE KEY'))
    errors.signing_key = 'errors.field.invalid_format'
  if (!validEnv(values.claude_env)) errors.claude_env = 'errors.field.invalid_format'
  if (!validEnv(values.mise_env)) errors.mise_env = 'errors.field.invalid_format'
  if (!validJson(values.claude_settings)) errors.claude_settings = 'errors.field.invalid_format'
  if (!validJson(values.claude_json)) errors.claude_json = 'errors.field.invalid_format'
  const plugins = parsePlugins(values.plugins)
  if (plugins === null) errors.plugins = 'errors.field.invalid_format'
  else if (plugins.some((p) => branchNames.has(p.ref.toLowerCase()) || p.ref.startsWith('refs/heads/')))
    errors.plugins = 'errors.field.invalid_ref'
  return errors
}

/** The body of a setup. A login the person left empty is not sent, so the host keeps its file. */
export function setupBody(values: SetupValues): Schemas['HostSetup'] {
  const body: Schemas['HostSetup'] = {
    runner_name: values.runner_name.trim(),
    allowed_repositories: lines(values.repositories),
    agents: { codex: values.codex, antigravity: values.antigravity },
    claude_slots: Number(values.claude_slots),
  }
  const optional = {
    git_name: values.git_name.trim(),
    git_email: values.git_email.trim(),
    signing_key: values.signing_key.trim(),
    gh_token: values.gh_token.trim(),
    claude_env: values.claude_env.trim(),
    mise_env: values.mise_env.trim(),
    claude_settings: values.claude_settings.trim(),
    claude_json: values.claude_json.trim(),
  }
  for (const [key, value] of Object.entries(optional)) {
    if (value !== '') (body as Record<string, unknown>)[key] = value
  }
  const plugins = parsePlugins(values.plugins)
  if (plugins && plugins.length > 0) body.plugins = plugins
  return body
}

/** The field of the form that a field of the server's error names. */
export function setupFieldName(field: string): string {
  const name = field.replace(/^setup\./, '').replace(/\[\d+\].*$/, '')
  return name === 'allowed_repositories' ? 'repositories' : name
}
