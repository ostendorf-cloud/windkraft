// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import {
  blockedPathList,
  blockedPathText,
  emptySlots,
  defaultWorkflowId,
  projectBody,
  providerCreateBody,
  providerPatchBody,
  providerValues,
  runnerChanges,
  validateProvider,
  runnerBody,
  type RunnerValues,
  runnerValues,
  settingsBody,
  storedSignInWarning,
  toggleRunner,
  validateProject,
  validateRunner,
  type ProjectValues,
} from '../app/utils/admin-forms'
import { hoursValues } from '../app/utils/runner-hours'

const project: ProjectValues = {
  name: ' shop-api ',
  repository_url: 'git@github.com:example/shop-api.git',
  default_branch: 'main',
  default_ask_level: 'everything',
  private: false,
  workflow_id: 'w1',
  runner_ids: [],
  require_signoff: false,
  require_signature: false,
  blocked_paths: '',
}

describe('defaultWorkflowId', () => {
  const item = (id: string, name: string, built_in = true) => ({ id, name, built_in })

  it('takes the built-in Default, not the first entry', () => {
    const list = [item('1', 'Audit', false), item('2', 'Concept'), item('3', 'Default')]
    expect(defaultWorkflowId(list)).toBe('3')
  })

  it('takes the first entry when the built-in Default is missing', () => {
    expect(defaultWorkflowId([item('1', 'Concept'), item('2', 'Default', false)])).toBe('1')
    expect(defaultWorkflowId([])).toBe('')
  })
})

describe('validateProject', () => {
  it('accepts a complete project', () => {
    expect(validateProject(project)).toEqual({})
  })

  it.each([
    'git@github.com:example/shop',
    'https://github.com/example/shop-api.git',
    'https://github.com/example/shop.api',
  ])('accepts the repository %s', (url) => {
    expect(validateProject({ ...project, repository_url: url }).repository_url).toBeUndefined()
  })

  it.each([
    '',
    'github.com/example/shop',
    'https://gitlab.com/example/shop',
    'git@github.com:example',
    'https://github.com/a/b/c',
  ])('refuses the repository %j', (url) => {
    expect(validateProject({ ...project, repository_url: url }).repository_url).toBeDefined()
  })

  it('needs a name, a branch and a workflow', () => {
    const errors = validateProject({ ...project, name: ' ', default_branch: '', workflow_id: '' })
    expect(Object.keys(errors).sort()).toEqual(['default_branch', 'name', 'workflow_id'])
  })

  it('refuses a branch with characters the contract does not allow', () => {
    expect(validateProject({ ...project, default_branch: 'my branch' }).default_branch).toBe(
      'errors.field.invalid_format',
    )
  })

  it('sends the trimmed values', () => {
    expect(projectBody(project).name).toBe('shop-api')
  })

  it('sends no rule when nothing is chosen, and one pattern for each line otherwise', () => {
    expect(projectBody(project).push_rule).toEqual({
      require_signoff: false,
      require_signature: false,
      blocked_paths: [],
    })
    const body = projectBody({
      ...project,
      require_signoff: true,
      require_signature: true,
      blocked_paths: ' secrets/ \n\n*.pem\n',
    })
    expect(body.push_rule).toEqual({
      require_signoff: true,
      require_signature: true,
      blocked_paths: ['secrets/', '*.pem'],
    })
  })

  it('refuses too many patterns and a pattern that is too long', () => {
    const many = Array.from({ length: 101 }, (_, i) => `p${i}`).join('\n')
    expect(validateProject({ ...project, blocked_paths: many }).blocked_paths).toBe('errors.field.too_long')
    expect(validateProject({ ...project, blocked_paths: 'x'.repeat(201) }).blocked_paths).toBe(
      'errors.field.too_long',
    )
    expect(validateProject({ ...project, blocked_paths: 'x'.repeat(200) }).blocked_paths).toBeUndefined()
  })

  it('reads the patterns of a project into the text area and back', () => {
    expect(blockedPathText(['secrets/', '*.pem'])).toBe('secrets/\n*.pem')
    expect(blockedPathList(blockedPathText(['secrets/', '*.pem']))).toEqual(['secrets/', '*.pem'])
  })
})

describe('toggleRunner', () => {
  it('chooses every runner with null', () => {
    expect(toggleRunner(['a', 'b'], null)).toEqual([])
  })

  it('adds and removes a runner', () => {
    expect(toggleRunner([], 'a')).toEqual(['a'])
    expect(toggleRunner(['a', 'b'], 'a')).toEqual(['b'])
  })
})

describe('runners', () => {
  const values = {
    name: 'workstation',
    priority: '0',
    enabled: true,
    readAccess: true,
    slots: { claude: '2', codex: '0', opencode: '0', antigravity: '0' },
  }

  it('accepts a runner and sends the slots as numbers', () => {
    expect(validateRunner(values)).toEqual({})
    expect(runnerBody(values)).toEqual({
      name: 'workstation',
      enabled: true,
      read_access: true,
      priority: 0,
      capacity: [
        { agent_type: 'claude', slots: 2 },
        { agent_type: 'codex', slots: 0 },
        { agent_type: 'opencode', slots: 0 },
        { agent_type: 'antigravity', slots: 0 },
      ],
    })
  })

  it('sends read access off when the box is cleared', () => {
    expect(runnerBody({ ...values, readAccess: false }).read_access).toBe(false)
  })

  it.each(['', '-1', '51', '1.5', 'many'])('refuses %j slots', (text) => {
    expect(validateRunner({ ...values, slots: { ...values.slots, claude: text } })['capacity.claude']).toBe(
      'errors.field.out_of_range',
    )
  })

  it.each(['-100', '-1', '10', '100'])('sends the runner priority %j as a number', (text) => {
    expect(validateRunner({ ...values, priority: text })).toEqual({})
    expect(runnerBody({ ...values, priority: text }).priority).toBe(Number(text))
  })

  it.each(['', '-101', '101', '1.5', 'high'])('refuses %j as the runner priority', (text) => {
    expect(validateRunner({ ...values, priority: text }).priority).toBe('errors.field.out_of_range')
  })

  it('keeps the runner priority of a runner it reads back', () => {
    const runner = { name: 'a', enabled: true, read_access: true, priority: -5, capacity: [] }
    expect(runnerBody(runnerValues(runner as unknown as Schemas['Runner'])).priority).toBe(-5)
  })

  it('reads the slots of a runner back into the form', () => {
    const runner = {
      name: 'a',
      priority: 0,
      enabled: false,
      read_access: false,
      capacity: [
        { agent_type: 'claude', slots: 3, account: 'b' },
        { agent_type: 'codex', slots: 1, account: 'codex-a' },
      ],
    } as Schemas['Runner']
    // A type that is missing from the capacity is off, not one slot.
    expect(runnerValues(runner).slots).toEqual({ claude: '3', codex: '1', opencode: '0', antigravity: '0' })
    expect(runnerValues(runner).readAccess).toBe(false)
    expect(emptySlots()).toEqual({ claude: '1', codex: '0', opencode: '0', antigravity: '0' })
  })
})

describe('settingsBody', () => {
  it('sends only the suggestion projects and turns an empty choice into null', () => {
    expect(settingsBody({ tool: 'p1', prompt: '', skill: '' })).toStrictEqual({
      suggestion_projects: { tool: 'p1', prompt: null, skill: null },
    })
  })
})

describe('provider accounts', () => {
  const values = {
    name: 'claude-a',
    billing: 'subscription',
    reserve: '20',
    publicProjects: false,
    runnerIds: [],
  } as const

  it('sends the reserve as a number and the family of the program', () => {
    expect(providerCreateBody('claude', { ...values, runnerIds: [] })).toEqual({
      name: 'claude-a',
      family: 'anthropic',
      billing: 'subscription',
      reserve_percent: 20,
      public_projects: false,
    })
    expect(providerCreateBody('codex', { ...values, runnerIds: [] }).family).toBe('openai')
    expect(providerPatchBody({ ...values, runnerIds: [], reserve: ' 35 ' }, values.name)).toEqual({
      billing: 'subscription',
      reserve_percent: 35,
      public_projects: false,
    })
  })

  it('sends the name of an account only when it changes', () => {
    const values = { ...providerValues(), name: ' ultra ' }
    expect(providerPatchBody(values, 'claude')).toMatchObject({ name: 'ultra' })
    expect(providerPatchBody(values, 'ultra')).not.toHaveProperty('name')
  })

  it('reads an account back into the form', () => {
    const account = {
      name: 'codex-a',
      billing: 'unknown',
      reserve_percent: 30,
      public_projects: false,
      runners: [{ runner_id: 'r1' }],
    } as Schemas['ProviderAccount']
    expect(providerValues(account)).toEqual({
      name: 'codex-a',
      billing: 'unknown',
      reserve: '30',
      publicProjects: false,
      runnerIds: ['r1'],
    })
    expect(providerValues()).toEqual({
      name: '',
      billing: 'subscription',
      reserve: '20',
      publicProjects: false,
      runnerIds: [],
    })
  })

  it.each([
    ['Claude A', 'errors.field.invalid_format'],
    ['', 'errors.field.required'],
    ['x'.repeat(61), 'errors.field.too_long'],
  ])('refuses the name %j', (name, key) => {
    expect(validateProvider({ ...values, runnerIds: [], name }).name).toBe(key)
  })

  it('refuses a name that is taken', () => {
    expect(validateProvider({ ...values, runnerIds: [] }, ['claude-a']).name).toBe('errors.field.not_unique')
  })

  it.each(['', '-1', '91', '1.5', 'much'])('refuses the reserve %j', (reserve) => {
    expect(validateProvider({ ...values, runnerIds: [], reserve }).reserve).toBe('errors.field.out_of_range')
  })

  it.each(['0', '90'])('accepts the reserve %s', (reserve) => {
    expect(validateProvider({ ...values, runnerIds: [], reserve })).toEqual({})
  })

  it('works out which runners to put the account on and take it off', () => {
    expect(runnerChanges(['a', 'b'], ['b', 'c'])).toEqual({ attach: ['c'], detach: ['a'] })
  })
})

describe('storedSignInWarning', () => {
  it('warns for a Codex account with a subscription', () => {
    expect(storedSignInWarning('codex', 'subscription')).toBe(true)
  })

  it.each([
    ['codex', 'api'],
    ['codex', 'unknown'],
    ['claude', 'subscription'],
  ] as const)('does not warn for %s with %s', (provider, billing) => {
    expect(storedSignInWarning(provider, billing)).toBe(false)
  })
})

describe('the hours of a runner', () => {
  const values: RunnerValues = {
    name: 'a',
    priority: '0',
    enabled: true,
    readAccess: true,
    slots: {},
  }
  const stored = { time_zone: 'UTC', windows: [{ days: ['mon' as const], from: '18:00', to: '23:00' }] }

  it('proposes the zone of the browser and keeps a stored one', () => {
    expect(hoursValues(null, 'Europe/Berlin')).toMatchObject({ on: false, timeZone: 'Europe/Berlin' })
    expect(hoursValues(stored, 'Europe/Berlin')).toMatchObject({ on: true, timeZone: 'UTC' })
  })

  it('sends hours in the order of the week, null when off and nothing without the field', () => {
    const hours = hoursValues(stored, 'UTC')
    hours.windows[0]!.days = ['sun', 'mon']
    expect(runnerBody({ ...values, hours }).hours).toEqual({
      time_zone: 'UTC',
      windows: [{ days: ['mon', 'sun'], from: '18:00', to: '23:00' }],
    })
    expect(runnerBody({ ...values, hours: { ...hours, on: false } }).hours).toBeNull()
    expect(runnerBody(values)).not.toHaveProperty('hours')
  })

  it('names every field that is wrong, and none while the switch is off', () => {
    const hours = { on: true, timeZone: ' ', windows: [{ days: [], from: '', to: '24:00' }] }
    expect(Object.keys(validateRunner({ ...values, hours })).sort()).toEqual([
      'hours.time_zone',
      'hours.windows[0].days',
      'hours.windows[0].from',
      'hours.windows[0].to',
    ])
    expect(validateRunner({ ...values, hours: { ...hours, on: false } })).toEqual({})
  })
})
