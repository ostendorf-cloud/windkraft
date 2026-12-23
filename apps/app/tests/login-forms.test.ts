// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import {
  loginBody,
  hostsRead,
  loginHosts,
  loginValues,
  parsePlugins,
  setupLacksLogin,
  validateLogin,
} from '../app/utils/login-forms'

const stored = {
  git_name: 'Build Bot',
  git_email: 'bot@example.com',
  gh_token_set: true,
  signing_public_key: 'ssh-ed25519 AAAA windkraft',
  plugins: [{ marketplace: 'acme/skills', plugin: 'one@skills', ref: 'v1.0.0' }],
}

const host = {
  id: 'h',
  name: 'a',
  connection: 'ssh' as const,
  connected: false,
  address: 'a.example.com',
  port: 22,
  login_user: 'root',
  public_key: 'k',
  login_state: 'none' as const,
  created_at: '',
  updated_at: '',
}

describe('the form of the stored login', () => {
  it('sends nothing when nothing was changed, and no empty field', () => {
    expect(loginBody(loginValues(stored), stored)).toEqual({})
    expect(loginBody({ ...loginValues(stored), git_name: ' ' }, stored)).toEqual({})
  })

  it('sends what was typed', () => {
    const values = {
      ...loginValues(stored),
      gh_token: ' ghp_x ',
      key_source: 'generate' as const,
      plugins: '',
    }
    expect(loginBody(values, stored)).toEqual({
      gh_token: 'ghp_x',
      signing_key_source: 'generate',
      plugins: [],
    })
  })

  it('reads one plugin per line', () => {
    expect(parsePlugins('acme/skills one@skills\n\n acme/more two@more v2 ')).toEqual([
      { marketplace: 'acme/skills', plugin: 'one@skills' },
      { marketplace: 'acme/more', plugin: 'two@more', ref: 'v2' },
    ])
    expect(parsePlugins('one@skills')).toBeNull()
    expect(validateLogin({ ...loginValues(), plugins: 'nonsense', key_source: 'paste' })).toEqual({
      plugins: 'errors.field.invalid_format',
      signing_key: 'errors.field.required',
    })
  })

  it('knows the hosts only once every page was read', () => {
    expect(hostsRead('pending', false)).toBe('loading')
    expect(hostsRead('success', true)).toBe('loading')
    expect(hostsRead('error', true)).toBe('failed')
    expect(hostsRead('success', false)).toBe('ready')
  })

  it('names the hosts that get a change and warns before a setup', () => {
    expect(loginHosts([host, { ...host, id: 'b', login_state: 'outdated' }]).map((h) => h.id)).toEqual(['b'])
    expect(setupLacksLogin(stored, host)).toBe(false)
    expect(setupLacksLogin({ ...stored, gh_token_set: false }, host)).toBe(true)
    expect(setupLacksLogin({ ...stored, gh_token_set: false }, { ...host, has_login: true })).toBe(false)
  })
})
