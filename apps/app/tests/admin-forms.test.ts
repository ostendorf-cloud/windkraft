// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import {
  emptyAccounts,
  emptySlots,
  profileBody,
  projectBody,
  providerBody,
  providerDrafts,
  runnerBody,
  runnerValues,
  settingsBody,
  skillsBody,
  storedSignInWarning,
  toggleRunner,
  validateProfile,
  validateProject,
  validateRunner,
  type ProjectValues,
  type ProviderDraft,
} from '../app/utils/admin-forms'

const project: ProjectValues = {
  name: ' shop-api ',
  repository_url: 'git@github.com:example/shop-api.git',
  default_branch: 'main',
  default_ask_level: 'everything',
  private: false,
  workflow_id: 'w1',
  runner_ids: [],
}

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

describe('profiles', () => {
  const values = {
    name: 'claude-opus',
    agent_type: 'claude' as const,
    model: 'opus',
    arguments: ['--max-turns', ''],
  }

  it('accepts a profile and drops empty arguments', () => {
    expect(validateProfile(values)).toEqual({})
    expect(profileBody(values).arguments).toEqual(['--max-turns'])
  })

  it('refuses a name the contract does not allow', () => {
    expect(validateProfile({ ...values, name: 'Claude Opus' }).name).toBe('errors.field.invalid_format')
    expect(validateProfile({ ...values, name: '' }).name).toBe('errors.field.required')
  })

  it('limits the arguments', () => {
    expect(validateProfile({ ...values, arguments: Array(21).fill('x') }).arguments).toBe(
      'errors.field.too_long',
    )
    expect(validateProfile({ ...values, arguments: ['x'.repeat(201)] })['arguments[0]']).toBe(
      'errors.field.too_long',
    )
  })
})

describe('runners', () => {
  const values = {
    name: 'workstation',
    account: 'personal',
    enabled: true,
    readAccess: true,
    slots: { claude: '2', codex: '0', opencode: '0', antigravity: '0' },
    accounts: emptyAccounts(),
  }

  it('accepts a runner and sends the slots as numbers', () => {
    expect(validateRunner(values)).toEqual({})
    expect(runnerBody(values)).toEqual({
      name: 'workstation',
      account: 'personal',
      enabled: true,
      read_access: true,
      capacity: [
        { agent_type: 'claude', slots: 2 },
        { agent_type: 'codex', slots: 0 },
        { agent_type: 'opencode', slots: 0 },
        { agent_type: 'antigravity', slots: 0 },
      ],
    })
  })

  it('sends an own account only for the agent types that have one', () => {
    const body = runnerBody({ ...values, accounts: { ...values.accounts, codex: ' codex-a ' } })
    expect(body.capacity).toEqual([
      { agent_type: 'claude', slots: 2 },
      { agent_type: 'codex', slots: 0, account: 'codex-a' },
      { agent_type: 'opencode', slots: 0 },
      { agent_type: 'antigravity', slots: 0 },
    ])
  })

  it('refuses an own account that does not fit the pattern', () => {
    expect(
      validateRunner({ ...values, accounts: { ...values.accounts, codex: 'Codex A' } })['account.codex'],
    ).toBe('errors.field.invalid_format')
  })

  it('sends read access off when the box is cleared', () => {
    expect(runnerBody({ ...values, readAccess: false }).read_access).toBe(false)
  })

  it('refuses an account label in capitals', () => {
    expect(validateRunner({ ...values, account: 'Personal' }).account).toBe('errors.field.invalid_format')
  })

  it.each(['', '-1', '51', '1.5', 'many'])('refuses %j slots', (text) => {
    expect(validateRunner({ ...values, slots: { ...values.slots, claude: text } })['capacity.claude']).toBe(
      'errors.field.out_of_range',
    )
  })

  it('reads the slots of a runner back into the form', () => {
    const runner = {
      name: 'a',
      account: 'b',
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
    // The account of the runner is the default, so the form shows it as empty.
    expect(runnerValues(runner).accounts).toEqual({
      claude: '',
      codex: 'codex-a',
      opencode: '',
      antigravity: '',
    })
    expect(emptySlots()).toEqual({ claude: '1', codex: '0', opencode: '0', antigravity: '0' })
  })
})

describe('settingsBody', () => {
  it('turns an empty choice into null and keeps the skills it is given', () => {
    const skills = { repository_url: 'https://github.com/example/skills', ref: 'v1.0.0' }
    expect(settingsBody({ tool: 'p1', prompt: '', skill: '' }, { skills })).toEqual({
      independent_family: false,
      suggestion_projects: { tool: 'p1', prompt: null, skill: null },
      skills,
    })
  })

  it('sends no skills source when none is given', () => {
    expect(settingsBody({ tool: '', prompt: '', skill: '' }).skills).toEqual({ repository_url: '', ref: '' })
  })
})

describe('skillsBody', () => {
  it('trims the address and the version and keeps the suggestions', () => {
    const projects = { tool: 'p1', prompt: null, skill: null }
    expect(
      skillsBody(
        { repository_url: ' https://github.com/example/skills ', ref: ' v1 ' },
        { independent_family: true, suggestion_projects: projects },
      ),
    ).toEqual({
      independent_family: true,
      suggestion_projects: projects,
      skills: { repository_url: 'https://github.com/example/skills', ref: 'v1' },
    })
  })

  it('carries the family rule', () => {
    expect(
      settingsBody({ tool: '', prompt: '', skill: '' }, { independent_family: true }).independent_family,
    ).toBe(true)
  })
})

describe('provider accounts', () => {
  const draft: ProviderDraft = {
    name: 'claude-a',
    family: 'anthropic',
    billing: 'subscription',
    extra_usage: false,
    reserve: '20',
    public_projects: false,
  }

  it('sends the reserve as a number', () => {
    expect(providerBody([draft])).toEqual({
      body: [
        {
          name: 'claude-a',
          family: 'anthropic',
          billing: 'subscription',
          extra_usage: false,
          reserve_percent: 20,
          public_projects: false,
        },
      ],
      errors: {},
    })
  })

  it('reads an account back into the form', () => {
    const account = {
      name: 'codex-a',
      family: 'openai',
      billing: 'unknown',
      extra_usage: false,
      reserve_percent: 30,
      public_projects: false,
      quota_left_percent: null,
      quota_observed_at: null,
      blocked_by: 'billing_unknown',
    } as Schemas['ProviderAccount']
    expect(providerDrafts([account])).toEqual([
      {
        name: 'codex-a',
        family: 'openai',
        billing: 'unknown',
        extra_usage: false,
        reserve: '30',
        public_projects: false,
      },
    ])
  })

  it.each([
    ['Claude A', 'name'],
    ['', 'name'],
    ['x'.repeat(61), 'name'],
  ])('refuses the name %j', (name, problem) => {
    expect(providerBody([{ ...draft, name }]).errors).toEqual({ 0: problem })
  })

  it.each(['', '-1', '91', '1.5', 'much'])('refuses the reserve %j', (reserve) => {
    expect(providerBody([{ ...draft, reserve }]).errors).toEqual({ 0: 'reserve' })
  })

  it.each(['0', '90'])('accepts the reserve %s', (reserve) => {
    expect(providerBody([{ ...draft, reserve }]).errors).toEqual({})
  })

  it('refuses a name twice', () => {
    expect(providerBody([draft, { ...draft }]).errors).toEqual({ 1: 'duplicate' })
  })
})

describe('storedSignInWarning', () => {
  it('warns for an OpenAI account with a subscription', () => {
    expect(storedSignInWarning({ family: 'openai', billing: 'subscription' })).toBe(true)
  })

  it.each([
    ['openai', 'api'],
    ['openai', 'unknown'],
    ['anthropic', 'subscription'],
  ] as const)('does not warn for %s with %s', (family, billing) => {
    expect(storedSignInWarning({ family, billing })).toBe(false)
  })
})
