// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import {
  authorizedKeysCommand,
  hostCreateBody,
  hostUpdateBody,
  hostValues,
  setupBody,
  setupFieldName,
  setupValues,
  validateSetup,
  slotsAsked,
  stepMillis,
  validateHost,
} from '../app/utils/host-forms'

describe('validateHost', () => {
  const good = {
    ...hostValues(),
    connection: 'ssh' as const,
    name: 'build',
    address: 'build.example.com',
  }

  it('asks only for a name of a host that is added with its command', () => {
    const values = hostValues()
    expect(values.connection).toBe('command')
    expect(Object.keys(validateHost(values))).toEqual(['name'])
    expect(validateHost({ ...values, name: 'pc' })).toEqual({})
    expect(hostCreateBody({ ...values, name: ' pc ' })).toEqual({ name: 'pc', connection: 'command' })
    expect(hostUpdateBody({ ...values, name: 'pc' })).toEqual({ name: 'pc' })
  })

  it('accepts a name, a host name and the defaults', () => {
    expect(validateHost(good)).toEqual({})
    expect(validateHost({ ...good, address: '10.0.0.7' })).toEqual({})
    expect(validateHost({ ...good, address: 'fe80::1' })).toEqual({})
  })

  it('names each wrong field', () => {
    const errors = validateHost({
      ...good,
      name: ' ',
      address: 'not a host',
      port: '70000',
      login_user: 'Admin',
      key_source: 'paste',
    })
    expect(Object.keys(errors).sort()).toEqual(['address', 'login_user', 'name', 'port', 'private_key'])
    expect(errors.port).toBe('errors.field.out_of_range')
    expect(validateHost({ ...good, address: '999.1.1.1' }).address).toBe('errors.field.invalid_format')
    expect(validateHost({ ...good, port: '2.5' }).port).toBe('errors.field.out_of_range')
  })
})

describe('bodies', () => {
  it('sends a pasted key only when it is pasted', () => {
    const values = {
      ...hostValues(),
      connection: 'ssh' as const,
      name: ' a ',
      address: 'a.example.com',
      port: '2222',
    }
    expect(hostCreateBody(values)).toEqual({
      name: 'a',
      address: 'a.example.com',
      port: 2222,
      login_user: 'root',
      key_source: 'generate',
    })
    expect(hostCreateBody({ ...values, key_source: 'paste', private_key: 'KEY' }).private_key).toBe('KEY')
  })

  it('keeps the key of a host unless a new one is chosen', () => {
    const host = {
      id: 'h',
      name: 'a',
      connection: 'ssh' as const,
      connected: false,
      address: 'a.example.com',
      port: 22,
      login_user: 'root',
      public_key: 'ssh-ed25519 AAA windkraft',
      login_state: 'none' as const,
      created_at: '',
      updated_at: '',
    }
    expect(hostUpdateBody(hostValues(host))).not.toHaveProperty('key_source')
    expect(hostUpdateBody({ ...hostValues(host), key_source: 'generate' }).key_source).toBe('generate')
  })
})

describe('readings', () => {
  it('measures a finished step only', () => {
    const base = { key: 'connect', state: 'succeeded' as const, message: '' }
    expect(
      stepMillis({ ...base, started_at: '2026-12-21T10:00:00Z', ended_at: '2026-12-21T10:00:01.500Z' }),
    ).toBe(1500)
    expect(stepMillis({ ...base, started_at: '2026-12-21T10:00:00Z', ended_at: null })).toBeNull()
  })

  it('quotes the key for a shell', () => {
    expect(authorizedKeysCommand("ssh-ed25519 A'B windkraft")).toBe(
      "echo 'ssh-ed25519 A'\\''B windkraft' >> ~/.ssh/authorized_keys",
    )
  })
})

describe('setup form', () => {
  it('preselects nothing and accepts no program at all', () => {
    expect(validateSetup(setupValues())).toEqual({})
    expect(setupBody(setupValues())).toEqual({
      agents: { claude: false, codex: false, antigravity: false },
    })
  })

  it('asks the slots of a chosen program the runner does not have', () => {
    const values = setupValues({ claude: true, codex: true })
    expect(slotsAsked(values, [])).toEqual(['claude', 'codex'])
    expect(slotsAsked(values, ['claude'])).toEqual(['codex'])
    const body = setupBody({ ...values, claude_slots: '3', codex_slots: '2' }, ['claude'])
    expect(body).toEqual({
      agents: { claude: true, codex: true, antigravity: false },
      codex_slots: 2,
    })
  })

  it('names each wrong field and never repeats a value', () => {
    const errors = validateSetup({
      ...setupValues({ claude: true, antigravity: true }),
      claude_slots: '0',
      codex_slots: '99',
      antigravity_slots: '1.5',
    })
    expect(errors).toEqual({
      claude_slots: 'errors.field.out_of_range',
      antigravity_slots: 'errors.field.out_of_range',
    })
  })

  it('sends no login: the server takes the stored one', () => {
    expect(Object.keys(setupBody(setupValues({ codex: true }))).sort()).toEqual(['agents', 'codex_slots'])
  })

  it('maps a field of the server to a field of the form', () => {
    expect(setupFieldName('setup.runner_name')).toBe('runner_name')
    expect(setupFieldName('setup.codex_slots')).toBe('codex_slots')
  })
})
