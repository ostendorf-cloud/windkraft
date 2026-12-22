// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import {
  accountsFor,
  applyStepRun,
  choiceBody,
  choiceValues,
  thinkingAfterProvider,
  maxFallbacks,
  moveEntry,
  stepRunValues,
  validateStepRun,
} from '../app/utils/run-choice'
import { sessionAgent, sessionProjects, thinkingLine } from '../app/utils/providers'

const accounts = [
  { name: 'work', provider: 'claude' },
  { name: 'team', provider: 'codex' },
] as Schemas['ProviderAccount'][]

describe('choiceBody', () => {
  it('leaves out an empty account and an empty model', () => {
    expect(choiceBody({ provider: 'claude', account: '', model: ' ', thinking: '' })).toEqual({
      provider: 'claude',
    })
    expect(choiceBody({ provider: 'codex', account: 'team', model: ' gpt-5.5 ', thinking: '' })).toEqual({
      provider: 'codex',
      account: 'team',
      model: 'gpt-5.5',
    })
  })
})

describe('applyStepRun', () => {
  const agent = {
    instruction: 'Do it.',
    run: { provider: 'claude' },
    fallbacks: [{ provider: 'codex' }],
  } as unknown as Schemas['AgentStep']

  it('takes the run and the fallbacks of the form, and drops the old ones', () => {
    const values = stepRunValues(agent)
    values.fallbacks = []
    expect(applyStepRun(agent, values)).toEqual({ instruction: 'Do it.', run: { provider: 'claude' } })
  })

  it('without a run the step takes the default, and fallbacks go with the run', () => {
    expect(
      applyStepRun(agent, {
        run: null,
        fallbacks: [{ provider: 'codex', account: '', model: '', thinking: '' }],
      }),
    ).toEqual({
      instruction: 'Do it.',
    })
  })
})

describe('validateStepRun', () => {
  const choice = { provider: 'claude', account: '', model: '', thinking: '' } as const

  it('accepts any account and the default model', () => {
    expect(validateStepRun({ run: choice, fallbacks: [] }, accounts)).toEqual({})
  })

  it('refuses a model with a space, with the path of the field', () => {
    const errors = validateStepRun({ run: { ...choice, model: 'opus 4' }, fallbacks: [] }, accounts)
    expect(errors['run.model']).toBe('errors.field.invalid_format')
  })

  it('refuses an account that does not exist and one of another family', () => {
    const errors = validateStepRun(
      {
        run: { ...choice, account: 'ghost' },
        fallbacks: [{ provider: 'codex', account: 'work', model: '', thinking: '' }],
      },
      accounts,
    )
    expect(errors['run.account']).toBe('errors.field.unknown_provider_account')
    expect(errors['fallbacks[0].account']).toBe('errors.field.provider_account_mismatch')
  })

  it('refuses an account of another program for opencode', () => {
    expect(
      validateStepRun(
        { run: { provider: 'opencode', account: 'work', model: '', thinking: '' }, fallbacks: [] },
        accounts,
      ),
    ).toEqual({ 'run.account': 'errors.field.provider_account_mismatch' })
  })

  it('allows three fallbacks and no more', () => {
    const many = (n: number) => Array.from({ length: n }, () => ({ ...choice }))
    expect(validateStepRun({ run: choice, fallbacks: many(maxFallbacks) }, accounts)).toEqual({})
    expect(validateStepRun({ run: choice, fallbacks: many(maxFallbacks + 1) }, accounts).fallbacks).toBe(
      'errors.field.out_of_range',
    )
  })
})

describe('moveEntry', () => {
  it('moves an entry by one place and stays at the ends', () => {
    expect(moveEntry(['a', 'b', 'c'], 1, -1)).toEqual(['b', 'a', 'c'])
    expect(moveEntry(['a', 'b', 'c'], 1, 1)).toEqual(['a', 'c', 'b'])
    expect(moveEntry(['a', 'b'], 0, -1)).toEqual(['a', 'b'])
    expect(moveEntry(['a', 'b'], 1, 1)).toEqual(['a', 'b'])
  })
})

describe('accountsFor', () => {
  it('lists the accounts of the same family only', () => {
    expect(accountsFor('claude', accounts).map((a) => a.name)).toEqual(['work'])
    expect(accountsFor('opencode', accounts)).toEqual([])
  })
})

describe('sessionProjects', () => {
  it('joins the names and is empty without a project', () => {
    expect(sessionProjects({ projects: [] })).toBe('')
    expect(sessionProjects({ projects: [{ id: '1', name: 'app' }] })).toBe('app')
    expect(
      sessionProjects({
        projects: [
          { id: '1', name: 'app' },
          { id: '2', name: 'shop' },
        ],
      }),
    ).toBe('app, shop')
  })
})

describe('sessionAgent', () => {
  it('leaves out a default model', () => {
    expect(sessionAgent({ agent_type: 'claude', account: 'work', model: '' })).toBe('claude · work')
    expect(sessionAgent({ agent_type: 'codex', account: 'team', model: 'gpt-5.5' })).toBe(
      'codex · team · gpt-5.5',
    )
  })
})

describe('the thinking level of a choice', () => {
  const levels = {
    claude: ['low', 'medium', 'high'],
    opencode: [],
  } as Record<string, Schemas['ThinkingLevel'][]>

  it('is read from the body, and an absent level is the default', () => {
    expect(choiceValues({ provider: 'claude', thinking: 'high' }).thinking).toBe('high')
    expect(choiceValues({ provider: 'claude' }).thinking).toBe('')
  })

  it('goes into the body, and the default is left out', () => {
    expect(choiceBody({ provider: 'claude', account: '', model: '', thinking: 'medium' })).toEqual({
      provider: 'claude',
      thinking: 'medium',
    })
    expect(choiceBody({ provider: 'claude', account: '', model: '', thinking: '' })).toEqual({
      provider: 'claude',
    })
  })

  it('survives the round trip of a step', () => {
    const agent = { run: { provider: 'claude', thinking: 'low' } } as unknown as Schemas['AgentStep']
    expect(applyStepRun(agent, stepRunValues(agent)).run).toEqual({ provider: 'claude', thinking: 'low' })
  })

  it('stays when the new provider offers it and is reset when it does not', () => {
    expect(thinkingAfterProvider(levels, 'claude', 'high')).toBe('high')
    expect(thinkingAfterProvider(levels, 'opencode', 'high')).toBe('')
    expect(thinkingAfterProvider(levels, 'codex', 'high')).toBe('')
    expect(thinkingAfterProvider(levels, 'claude', '')).toBe('')
  })

  it('shows on a session line only when it is set', () => {
    const t = (key: string, params?: Record<string, unknown>) => `${key}:${JSON.stringify(params ?? {})}`
    expect(thinkingLine(t, '')).toBe('')
    expect(thinkingLine(t, 'high')).toContain('runChoice.thinking.line')
    expect(sessionAgent({ agent_type: 'claude', account: 'work', model: 'opus' }, 'High thinking')).toBe(
      'claude · work · opus · High thinking',
    )
  })
})
