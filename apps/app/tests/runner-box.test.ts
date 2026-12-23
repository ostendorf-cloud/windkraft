// SPDX-License-Identifier: Elastic-2.0
import { describe, expect, it } from 'vitest'
import { runnerBoxNote } from '../app/utils/runner-box'

describe('runnerBoxNote', () => {
  it('says nothing about an active box', () => {
    expect(runnerBoxNote({ version: '1.0.0', boundary: { state: 'active' } })).toBeNull()
  })

  it.each(['off', 'unavailable'] as const)('names the state %s', (state) => {
    expect(runnerBoxNote({ version: '1.0.0', boundary: { state, reason: 'why' } })).toBe(state)
  })

  it('takes a runner that says nothing for one of an earlier release', () => {
    expect(runnerBoxNote({ version: '0.7.1' })).toBe('earlier')
  })

  it('says nothing about a runner that never connected', () => {
    expect(runnerBoxNote({ version: null })).toBeNull()
  })
})
