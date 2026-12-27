// SPDX-License-Identifier: Elastic-2.0

import { readFileSync } from 'node:fs'
import { ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import {
  clock,
  codexSignOut,
  hostCommand,
  secondsLeft,
  setupHostCommand,
  signInBadge,
  signInEnd,
  signInEnded,
  signInVariant,
  signsInFromApp,
} from '../app/utils/sign-in'
import { useFormat } from '../app/composables/useFormat'

const base: Schemas['RunnerSignIn'] = {
  state: 'signed_in',
  kind: 'subscription',
  ends_at: null,
  reason: null,
  checked_at: '2026-12-21T12:00:00Z',
  checking: false,
}

it('explains only a current Codex sign-out', () => {
  const status = { ...base, state: 'signed_out' as const, reason: 'incomplete_credentials' }
  expect(codexSignOut('codex', status)).toBe('runner.signIn.incomplete')
  expect(codexSignOut('codex', { ...status, checking: true })).toBeNull()
  expect(codexSignOut('claude', status)).toBeNull()
  expect(codexSignOut('codex', { ...status, reason: 'not_signed_in' })).toBe('runner.signIn.rejected')
})

describe('signInBadge', () => {
  it('names the four states', () => {
    expect(signInBadge(base)).toBe('signedIn')
    expect(signInBadge({ ...base, kind: 'api_key' })).toBe('signedInKey')
    expect(signInBadge({ ...base, state: 'signed_out', kind: null })).toBe('signedOut')
    expect(signInBadge({ ...base, state: 'unknown', kind: null })).toBe('unknown')
    expect(signInBadge(undefined)).toBe('unknown')
  })

  it('says checking while the runner is asked, whatever is stored', () => {
    expect(signInBadge({ ...base, state: 'signed_out', kind: null, checking: true })).toBe('checking')
    expect(signInVariant('checking')).toBe('outline')
  })

  it('has the commands of the host setup', () => {
    const setup = readFileSync(new URL('../../../internal/hosts/setup/setup.go', import.meta.url), 'utf8')
    for (const agentType of ['claude', 'antigravity'] as const) {
      expect(setup).toContain(`Command: "${setupHostCommand(hostCommand(agentType))}"`)
    }
    expect(setupHostCommand(hostCommand('codex'))).toBeNull()
    expect(setupHostCommand(null)).toBeNull()
    // A further account has a login of its own.
    expect(setupHostCommand('windkraft-runner sign-in claude work-2')).toBe(
      'sudo -u windkraft -i windkraft-runner sign-in claude work-2',
    )
  })

  it('never shows an API key as a subscription', () => {
    expect(signInBadge({ ...base, kind: 'api_key' })).not.toBe('signedIn')
  })

  it('warns only for a host that is signed out', () => {
    expect(signInVariant('signedOut')).toBe('destructive')
    expect(signInVariant('signedIn')).toBe('secondary')
    expect(signInVariant('unknown')).toBe('outline')
  })
})

describe('signInEnd', () => {
  afterEach(() => vi.unstubAllGlobals())
  const now = new Date('2026-12-21T12:00:00Z').getTime()
  it('shows the end and warns within three days', () => {
    expect(signInEnd({ ...base, ends_at: '2026-12-24T12:00:00Z' }, now)).toEqual({
      at: '2026-12-24T12:00:00Z',
      warn: true,
    })
    expect(signInEnd({ ...base, ends_at: '2026-12-24T12:00:01Z' }, now)?.warn).toBe(false)
    expect(signInEnd({ ...base, ends_at: '2026-12-20T12:00:00Z' }, now)?.warn).toBe(true)
  })
  it('shows nothing without an end or without a sign-in', () => {
    expect(signInEnd(base, now)).toBeNull()
    expect(signInEnd({ ...base, state: 'signed_out', ends_at: '2026-12-24T12:00:00Z' }, now)).toBeNull()
    expect(signInEnd(undefined, now)).toBeNull()
  })
  it('formats the date of the end', () => {
    vi.stubGlobal('useI18n', () => ({ locale: ref('en-US') }))
    const format = useFormat()
    expect(format.date('2026-12-24T12:00:00Z')).toMatch(/12\/24\/2026|24\.12\.2026/)
  })
})

describe('the way to sign in', () => {
  it('signs in from the app only for Codex', () => {
    expect(signsInFromApp('codex')).toBe(true)
    expect(signsInFromApp('claude')).toBe(false)
    expect(signsInFromApp('antigravity')).toBe(false)
    expect(signsInFromApp('opencode')).toBe(false)
  })
  it('names the command of the host', () => {
    expect(hostCommand('claude')).toBe('claude auth login')
    expect(hostCommand('antigravity')).toBe('agy login --no-browser')
    expect(hostCommand('codex')).toBeNull()
    expect(hostCommand('opencode')).toBeNull()
  })
})

describe('the clock of a sign-in', () => {
  it('counts down and stops at zero', () => {
    const now = new Date('2026-12-21T12:00:00Z').getTime()
    expect(secondsLeft('2026-12-21T12:14:30Z', now)).toBe(870)
    expect(secondsLeft('2026-12-21T11:00:00Z', now)).toBe(0)
    expect(clock(870)).toBe('14:30')
    expect(clock(5)).toBe('0:05')
    expect(clock(-3)).toBe('0:00')
  })
  it('knows the end states', () => {
    expect(signInEnded('starting')).toBe(false)
    expect(signInEnded('waiting')).toBe(false)
    for (const s of ['succeeded', 'failed', 'expired', 'canceled'] as const) expect(signInEnded(s)).toBe(true)
  })
})
