// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { knownRuns, runContextView } from '../app/utils/run-context'
import { rowSubject } from '../app/utils/usage-review'

describe('runContextView', () => {
  it('shows nothing when all three values are unknown', () => {
    expect(runContextView({ brief_bytes: null, plugins: null, skills: null })).toBeNull()
    expect(runContextView({})).toBeNull()
  })

  it('keeps unknown apart from none', () => {
    expect(runContextView({ brief_bytes: 10, plugins: [], skills: null })).toEqual({
      briefBytes: 10,
      plugins: [],
      skills: null,
    })
  })

  it('keeps an Antigravity name without a marketplace or version', () => {
    expect(runContextView({ plugins: [{ id: 'conventions', version: '' }] })?.plugins).toEqual([
      'conventions',
    ])
  })

  it('labels a plugin with its version when it has one', () => {
    const view = runContextView({
      plugins: [
        { id: 'a@m', version: '1.0' },
        { id: 'b@m', version: '' },
      ],
      skills: ['commit'],
    })
    expect(view).toEqual({ briefBytes: null, plugins: ['a@m 1.0', 'b@m'], skills: ['commit'] })
  })
})

describe('knownRuns', () => {
  it('says something only when a run has no value', () => {
    expect(knownRuns(6, 6)).toBeNull()
    expect(knownRuns(4, 6)).toEqual({ known: 4, ended: 6 })
  })
})

describe('rowSubject', () => {
  it('names the rows of plugin sets and skills', () => {
    expect(rowSubject({ id: 'plugins:1', plugins: ['a@m', 'b@m'], further_plugins: 3 })).toEqual({
      kind: 'pluginSet',
      name: 'a@m, b@m',
      further: 3,
    })
    expect(rowSubject({ id: 'plugins:unknown' }).kind).toBe('pluginsUnknown')
    expect(rowSubject({ id: 'skills:none' }).kind).toBe('skillsNone')
    expect(rowSubject({ id: 'skill:go:test', name: 'go:test' })).toEqual({ kind: 'skill', name: 'go:test' })
  })
})
