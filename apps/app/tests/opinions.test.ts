// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it } from 'vitest'
import { initialModels, modelName, modelsErrorKey, opinionRuns, validateModels } from '../app/utils/opinions'
import type { ChoiceValues } from '../app/utils/run-choice'

const choice = (model: string): ChoiceValues => ({ provider: 'claude', account: '', model, thinking: '' })

describe('opinionRuns', () => {
  it('counts the runs without and with a disputed point', () => {
    expect(opinionRuns(2)).toEqual({ runs: 3, max: 6 })
    expect(opinionRuns(5)).toEqual({ runs: 6, max: 12 })
  })
})

describe('initialModels', () => {
  it('takes the models of the setting', () => {
    expect(initialModels([{ provider: 'codex', model: 'x' }])).toEqual([
      { provider: 'codex', account: '', model: 'x', thinking: '' },
    ])
  })
  it('starts with two different models without a setting', () => {
    const models = initialModels([])
    expect(models).toHaveLength(2)
    expect(validateModels('models', models, [])).toEqual({})
  })
})

describe('validateModels', () => {
  it.each([
    ['one', [choice('a')], 'errors.field.too_short'],
    ['six', ['a', 'b', 'c', 'd', 'e', 'f'].map(choice), 'errors.field.too_long'],
    ['the same twice', [choice('a'), choice('a')], 'errors.field.not_unique'],
  ])('refuses %s', (_, models, key) => {
    expect(validateModels('models', models, []).models).toBe(key)
  })
  it('takes an empty list only for the setting', () => {
    expect(validateModels('opinion_runs', [], [], true)).toEqual({})
    expect(validateModels('models', [], []).models).toBe('errors.field.too_short')
  })
  it('names the choice with an unknown account', () => {
    const models = [choice('a'), { ...choice('b'), account: 'gone' }]
    expect(validateModels('models', models, [])['models[1].account']).toBe(
      'errors.field.unknown_provider_account',
    )
  })
})

describe('texts', () => {
  it('gives the list its own errors', () => {
    expect(modelsErrorKey('errors.field.not_unique')).toBe('opinions.error.notUnique')
    expect(modelsErrorKey(undefined)).toBeNull()
  })
  it('names a model by what its choice pins', () => {
    expect(modelName({ provider: 'claude' }, 'Claude')).toBe('Claude')
    expect(modelName({ provider: 'claude', account: 'work', model: 'opus' }, 'Claude')).toBe(
      'Claude · work · opus',
    )
  })
})
