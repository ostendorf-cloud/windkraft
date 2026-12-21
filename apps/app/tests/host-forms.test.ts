// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import {
  authorizedKeysCommand,
  hostCreateBody,
  hostUpdateBody,
  hostValues,
  stepMillis,
  validateHost,
} from '../app/utils/host-forms'

describe('validateHost', () => {
  const good = { ...hostValues(), name: 'build', address: 'build.example.com' }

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
    const values = { ...hostValues(), name: ' a ', address: 'a.example.com', port: '2222' }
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
      address: 'a.example.com',
      port: 22,
      login_user: 'root',
      public_key: 'ssh-ed25519 AAA windkraft',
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
