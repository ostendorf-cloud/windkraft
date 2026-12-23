// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { FormErrors } from './task-forms'

// The rules of the form of a host and the readings of an operation.

/** A user name on a Linux host. */
export const hostUserPattern = /^[a-z_][a-z0-9_-]{0,31}$/
const labelPattern = /^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$/

export interface HostValues {
  /** How windkraft reaches the machine. It cannot change for a host that exists. */
  connection: Schemas['HostConnection']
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
        connection: host.connection,
        name: host.name,
        address: host.address ?? '',
        port: String(host.port ?? 22),
        login_user: host.login_user ?? 'root',
        key_source: 'keep',
        private_key: '',
      }
    : {
        connection: 'command',
        name: '',
        address: '',
        port: '22',
        login_user: 'root',
        key_source: 'generate',
        private_key: '',
      }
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
  // A host that is added with its command has only a name.
  if (values.connection === 'command') return errors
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
  if (values.connection === 'command') return { name: values.name.trim(), connection: 'command' }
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
  if (values.connection === 'command') return { name: values.name.trim() }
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

/** The command on a machine that removes the service of a host that was added with its command. */
export const uninstallHostCommand = 'sudo /opt/windkraft-host/current/windkraft-runner host-service uninstall'

/** The line for `~/.ssh/authorized_keys` of the login user. */
export function authorizedKeysCommand(publicKey: string): string {
  return `echo '${publicKey.replaceAll("'", "'\\''")}' >> ~/.ssh/authorized_keys`
}

/** The agent programs a setup can install, in the order of the form. */
export const setupAgents = ['claude', 'codex', 'antigravity'] as const
export type SetupAgent = (typeof setupAgents)[number]

/** The form of a setup. The git login comes from the store of the settings. */
export interface SetupValues {
  claude: boolean
  codex: boolean
  antigravity: boolean
  /** The slots as typed. */
  claude_slots: string
  codex_slots: string
  antigravity_slots: string
}

export function setupValues(chosen: Partial<Record<SetupAgent, boolean>> = {}): SetupValues {
  return {
    claude: chosen.claude ?? false,
    codex: chosen.codex ?? false,
    antigravity: chosen.antigravity ?? false,
    claude_slots: '1',
    codex_slots: '1',
    antigravity_slots: '1',
  }
}

/**
 * The chosen programs whose slots the form asks for. A program the runner already has keeps its slots,
 * which change on the Runners page.
 */
export function slotsAsked(values: SetupValues, onRunner: readonly string[]): SetupAgent[] {
  return setupAgents.filter((agent) => values[agent] && !onRunner.includes(agent))
}

export function validateSetup(values: SetupValues, onRunner: readonly string[] = []): FormErrors {
  const errors: FormErrors = {}
  for (const agent of slotsAsked(values, onRunner)) {
    const slots = values[`${agent}_slots`].trim()
    if (!/^\d+$/.test(slots) || Number(slots) < 1 || Number(slots) > 50)
      errors[`${agent}_slots`] = 'errors.field.out_of_range'
  }
  return errors
}

/** The body of a setup. It names no login: the server takes the stored one. */
export function setupBody(values: SetupValues, onRunner: readonly string[] = []): Schemas['HostSetup'] {
  const body: Schemas['HostSetup'] = {
    agents: { claude: values.claude, codex: values.codex, antigravity: values.antigravity },
  }
  for (const agent of slotsAsked(values, onRunner)) body[`${agent}_slots`] = Number(values[`${agent}_slots`])
  return body
}

/** The field of the form that a field of the server's error names. */
export function setupFieldName(field: string): string {
  return field.replace(/^setup\./, '')
}
