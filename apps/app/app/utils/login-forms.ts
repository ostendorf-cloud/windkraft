// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { FormErrors } from './task-forms'

// The rules of the form of the stored GitHub login.

/** The fields a person can clear, in the order of the card. */
export const loginFields = ['git_name', 'git_email', 'gh_token', 'signing_key'] as const

export interface LoginValues {
  git_name: string
  git_email: string
  gh_token: string
  /** `keep` leaves the key as it is. */
  key_source: Schemas['HostKeySource'] | 'keep'
  signing_key: string
  /** One plugin per line: `owner/repository plugin@marketplace ref`, the ref optional. */
  plugins: string
}

export function pluginLines(plugins: readonly Schemas['HostSetupPlugin'][]): string {
  return plugins.map((p) => [p.marketplace, p.plugin, p.ref].filter(Boolean).join(' ')).join('\n')
}

/** The plugins the lines name, or nothing when a line is not one. */
export function parsePlugins(text: string): Schemas['HostSetupPlugin'][] | null {
  const out: Schemas['HostSetupPlugin'][] = []
  for (const line of text.split('\n')) {
    if (line.trim() === '') continue
    const [marketplace = '', plugin = '', ref, ...rest] = line.trim().split(/\s+/)
    if (!/^[\w.-]+\/[\w.-]+$/.test(marketplace) || !/^[\w.-]+@[\w.-]+$/.test(plugin) || rest.length > 0)
      return null
    out.push({ marketplace, plugin, ...(ref ? { ref } : {}) })
  }
  return out.length > 20 ? null : out
}

/** The form opens with what is no secret. The token and the key are always empty. */
export function loginValues(stored?: Schemas['RunnerLogin']): LoginValues {
  return {
    git_name: stored?.git_name ?? '',
    git_email: stored?.git_email ?? '',
    gh_token: '',
    key_source: 'keep',
    signing_key: '',
    plugins: pluginLines(stored?.plugins ?? []),
  }
}

export function validateLogin(values: LoginValues): FormErrors {
  const errors: FormErrors = {}
  if (values.key_source === 'paste') {
    if (values.signing_key.trim() === '') errors.signing_key = 'errors.field.required'
    else if (!values.signing_key.includes('PRIVATE KEY')) errors.signing_key = 'errors.field.invalid_format'
  }
  if (parsePlugins(values.plugins) === null) errors.plugins = 'errors.field.invalid_format'
  return errors
}

/** The change: only what the person typed or changed. An empty field stays as it is. */
export function loginBody(
  values: LoginValues,
  stored?: Schemas['RunnerLogin'],
): Schemas['RunnerLoginUpdate'] {
  const body: Schemas['RunnerLoginUpdate'] = {}
  for (const key of ['git_name', 'git_email'] as const) {
    const value = values[key].trim()
    if (value !== '' && value !== stored?.[key]) body[key] = value
  }
  if (values.gh_token.trim() !== '') body.gh_token = values.gh_token.trim()
  if (values.key_source !== 'keep') body.signing_key_source = values.key_source
  if (values.key_source === 'paste') body.signing_key = values.signing_key
  if (values.plugins.trim() !== pluginLines(stored?.plugins ?? []))
    body.plugins = parsePlugins(values.plugins) ?? []
  return body
}

/** Whether the store holds a value for a field. */
export function loginHas(stored: Schemas['RunnerLogin'], field: (typeof loginFields)[number]): boolean {
  if (field === 'gh_token') return stored.gh_token_set
  if (field === 'signing_key') return !!stored.signing_public_key
  return !!stored[field]
}

/** What the app knows of the hosts a change reaches: only `ready` names them all. */
export type HostsRead = 'loading' | 'failed' | 'ready'

export function hostsRead(status: 'pending' | 'success' | 'error', hasNextPage: boolean): HostsRead {
  if (status === 'error') return 'failed'
  return status === 'success' && !hasNextPage ? 'ready' : 'loading'
}

/** The hosts windkraft wrote a login to: a change of the store goes to them. */
export function loginHosts(hosts: readonly Schemas['Host'][]): Schemas['Host'][] {
  return hosts.filter((host) => host.login_state !== 'none')
}

/** Whether a setup of this host is expected to fail: the store lacks a value and the host is not known to have a login. */
export function setupLacksLogin(stored: Schemas['RunnerLogin'], host: Schemas['Host']): boolean {
  return host.has_login !== true && loginFields.some((field) => !loginHas(stored, field))
}
