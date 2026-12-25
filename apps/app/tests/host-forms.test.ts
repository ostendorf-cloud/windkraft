// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import {
  hostBody,
  hostValues,
  setupBody,
  setupFieldName,
  setupValues,
  validateSetup,
  slotsAsked,
  stepMillis,
  validateHost,
} from '../app/utils/host-forms'

describe('the form of a host', () => {
  it('asks only for a name', () => {
    expect(hostValues()).toEqual({ name: '' })
    expect(validateHost(hostValues())).toEqual({ name: 'errors.field.required' })
    expect(validateHost({ name: ' ' })).toEqual({ name: 'errors.field.required' })
    expect(validateHost({ name: 'x'.repeat(61) })).toEqual({ name: 'errors.field.too_long' })
    expect(validateHost({ name: 'pc' })).toEqual({})
    expect(hostBody({ name: ' pc ' })).toEqual({ name: 'pc' })
  })

  it('starts a rename with the name of the host', () => {
    const host = {
      id: 'h',
      name: 'a',
      connected: false,
      login_state: 'none' as const,
      created_at: '',
      updated_at: '',
    }
    expect(hostValues(host)).toEqual({ name: 'a' })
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
