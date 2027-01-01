// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import {
  heldOffProjects,
  messageLines,
  needsSignIn,
  pauseView,
  programRows,
  runnerMessages,
  slotTotals,
} from '../app/utils/runner-card'

type Capacity = Schemas['RunnerCapacityState']

const now = Date.parse('2026-12-21T12:00:00Z')

const signIn = (over: Partial<Capacity['sign_in']> = {}): Capacity['sign_in'] => ({
  state: 'signed_in',
  kind: 'subscription',
  ends_at: null,
  reason: null,
  checked_at: null,
  checking: false,
  ...over,
})

const item = (over: Partial<Capacity> = {}): Capacity => ({
  agent_type: 'claude',
  slots: 2,
  account: 'personal',
  sign_in_command: 'claude auth login',
  sign_in: signIn(),
  ...over,
})

const run = (agentType: Schemas['AgentType'], account = 'personal') => ({ agentType, account })

describe('programRows', () => {
  it('hides a program without slots unless it is signed in or has a live run', () => {
    const unknown = signIn({ state: 'unknown' })
    const capacity = [
      item({ agent_type: 'opencode', slots: 0, account: null, sign_in: unknown }),
      item({ agent_type: 'codex', slots: 0, sign_in: signIn({ state: 'signed_out' }) }),
      item({ agent_type: 'claude', slots: 0 }),
    ]
    expect(programRows({ capacity }, []).map((row) => row.agentType)).toEqual(['claude'])
    expect(programRows({ capacity }, null).map((row) => row.agentType)).toEqual(['claude'])
    const live = programRows({ capacity }, [run('codex')])
    expect(live.map((row) => row.agentType)).toEqual(['codex', 'claude'])
    expect(live[0]).toMatchObject({ slots: 0, used: 1, percent: 100 })
  })

  it('counts the live runs of each program', () => {
    const capacity = [item(), item({ agent_type: 'codex', slots: 1 })]
    expect(programRows({ capacity }, [run('claude')]).map((row) => [row.used, row.percent])).toEqual([
      [1, 50],
      [0, 0],
    ])
  })

  it('does not know the used slots while the runs are not known', () => {
    expect(programRows({ capacity: [item()] }, null)[0]).toMatchObject({ used: null, percent: null })
  })

  it('keeps the number above the slots and stops the bar at 100', () => {
    const rows = programRows({ capacity: [item({ slots: 1 })] }, [run('claude'), run('claude')])
    expect(rows[0]).toMatchObject({ used: 2, slots: 1, percent: 100 })
  })

  it('gives each account of a program its own row and runs', () => {
    const rows = programRows({ capacity: [item(), item({ account: 'work' })] }, [run('claude', 'work')])
    expect(rows.map((row) => [row.key, row.used])).toEqual([
      ['claude:personal', 0],
      ['claude:work', 1],
    ])
    expect(rows.map((row) => row.id)).toEqual(['claude-personal', 'claude-work'])
  })
})

describe('heldOffProjects', () => {
  const entry = (id: string, until: string): Schemas['RunnerProjectRefusal'] => ({
    project_id: id,
    project_name: id,
    reason: 'mise install failed',
    until,
  })

  it('keeps the projects whose time has not passed', () => {
    const refused_projects = [entry('shop', '2026-12-21T12:05:00Z'), entry('site', '2026-12-21T11:59:00Z')]
    expect(heldOffProjects({ refused_projects }, now).map((e) => e.project_id)).toEqual(['shop'])
  })

  it('is empty for a runner without the field', () => {
    expect(heldOffProjects({}, now)).toEqual([])
  })
})

describe('needsSignIn', () => {
  const of = (over: Partial<Capacity['sign_in']>, agentType: Schemas['AgentType'] = 'claude') =>
    needsSignIn({ agentType, signIn: signIn(over) }, now)

  it('is true when the program is signed out, unknown or ends soon', () => {
    expect(of({ state: 'signed_out' })).toBe(true)
    expect(of({ state: 'unknown' })).toBe(true)
    expect(of({ ends_at: '2026-12-23T12:00:00Z' })).toBe(true)
    expect(of({ ends_at: '2026-12-20T12:00:00Z' })).toBe(true)
  })

  it('is false for a sign-in that works, a check that runs and a program without a login', () => {
    expect(of({})).toBe(false)
    expect(of({ ends_at: '2027-03-01T00:00:00Z' })).toBe(false)
    expect(of({ state: 'signed_out', checking: true })).toBe(false)
    expect(of({ state: 'unknown' }, 'opencode')).toBe(false)
  })
})

describe('runnerMessages', () => {
  const read = (problems: string[], capacity: Capacity[] = []) => runnerMessages({ problems, capacity })

  it.each([
    [
      'warning: codex is version 0.180.0, windkraft was verified with 0.179.0',
      'versionMismatch',
      { program: 'codex', version: '0.180.0', verified: '0.179.0' },
    ],
    [
      'agent program "claude" not found: exec: "claude": executable file not found in $PATH',
      'programUnavailable',
      { program: 'claude' },
    ],
    [
      'the agent program /usr/local/bin/agy does not run: --version exited with code 1',
      'programUnavailable',
      { program: 'agy' },
    ],
    [
      'the agent opencode reports that it is not signed in: runs still start, sign in with opencode auth login',
      'notSignedIn',
      { program: 'opencode' },
    ],
    ['the required plugin a@b is not loaded', 'pluginMissing', { plugin: 'a@b' }],
    [
      'the required plugin a@b needs version 1.2.0, loaded: 1.0.0',
      'pluginVersion',
      { plugin: 'a@b', version: '1.2.0' },
    ],
    ['git is not installed or does not run', 'gitMissing', {}],
    ['gh is not installed: checks cannot run', 'ghMissing', {}],
    ['gh is not logged in: run gh auth login', 'ghLogin', {}],
    ['git cannot sign a commit: error: gpg failed to sign the data', 'gitSign', {}],
  ])('knows %s', (text, key, params) => {
    const level = text.startsWith('warning: ') ? 'hint' : 'problem'
    expect(read([text])).toEqual([{ level, key, params, text }])
  })

  it('gives an unknown text a general line', () => {
    expect(read(['something else', 'warning: something new'])).toEqual([
      { level: 'problem', key: 'problem', params: {}, text: 'something else' },
      { level: 'hint', key: 'hint', params: {}, text: 'warning: something new' },
    ])
  })

  it('has no short line for the old text of a program that is signed in by now', () => {
    const text =
      'the agent codex reports that it is not signed in: runs still start, sign in with codex login'
    expect(read([text], [item({ agent_type: 'codex' })])[0]).toMatchObject({ key: null, text })
    const out = item({ agent_type: 'codex', sign_in: signIn({ state: 'signed_out' }) })
    expect(read([text], [out])[0]).toMatchObject({ key: 'notSignedIn' })
  })

  it('shows equal lines once with their number, problems first', () => {
    const lines = messageLines(read(['warning: new', 'first', 'second']))
    expect(lines.map((line) => [line.key, line.count])).toEqual([
      ['problem', 2],
      ['hint', 1],
    ])
  })
})

describe('pauseView', () => {
  const view = (
    enabled: boolean,
    live_runs: number,
    live_checks: number,
    outside_hours_until: string | null = null,
  ) => pauseView({ enabled, live_runs, live_checks, outside_hours_until })

  it('shows nothing for a runner that is not paused', () => {
    expect(view(true, 2, 1)).toBeNull()
  })

  it('counts the runs first, then the checks, then says that nothing is left', () => {
    expect(view(false, 2, 1)).toEqual({ badge: 'pausing', text: 'runsLeft', count: 2, until: null })
    expect(view(false, 0, 1)).toEqual({ badge: 'pausing', text: 'checksLeft', count: 1, until: null })
    expect(view(false, 0, 0)).toEqual({ badge: 'paused', text: 'done', count: 0, until: null })
  })

  it('names the work left and the time of a runner outside its hours', () => {
    const until = '2026-12-21T18:00:00Z'
    expect(view(true, 1, 0, until)).toEqual({ badge: 'outsideHours', text: 'runsLeft', count: 1, until })
    expect(view(true, 0, 0, until)).toEqual({ badge: 'outsideHours', text: 'done', count: 0, until })
  })

  it('shows a pause by a person before the hours', () => {
    expect(view(false, 0, 0, '2026-12-21T18:00:00Z')).toMatchObject({ badge: 'paused', until: null })
  })
})

describe('slotTotals', () => {
  it('adds up the slots and the runs of all programs', () => {
    const rows = programRows({ capacity: [item(), item({ agent_type: 'codex', slots: 1 })] }, [run('codex')])
    expect(slotTotals(rows)).toEqual({ used: 1, slots: 3 })
  })

  it('does not count while the live runs are not known', () => {
    expect(slotTotals(programRows({ capacity: [item()] }, null))).toEqual({ used: null, slots: 2 })
  })

  it('has no slot for a runner without a program', () => {
    expect(slotTotals([])).toEqual({ used: 0, slots: 0 })
  })
})
