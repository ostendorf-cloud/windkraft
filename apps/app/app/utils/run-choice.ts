// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { FormErrors } from './task-forms'
import { familyOfProvider } from './providers'

type Choice = Schemas['RunChoice']
type AgentType = Schemas['AgentType']
type Account = Schemas['ProviderAccount']

/** The most fallbacks a step can have. */
export const maxFallbacks = 3

/** The pattern of the contract for a model name. */
export const modelPattern = /^[A-Za-z0-9][A-Za-z0-9._:/[\]-]{0,79}$/

/** One choice as the form holds it: empty `account` means any account, empty `model` the default model. */
export interface ChoiceValues {
  provider: AgentType
  account: string
  model: string
}

/** A run and its fallbacks as the form holds them. `run` is `null` when the step takes the default. */
export interface StepRunValues {
  run: ChoiceValues | null
  fallbacks: ChoiceValues[]
}

export function choiceValues(choice: Choice): ChoiceValues {
  return { provider: choice.provider, account: choice.account ?? '', model: choice.model ?? '' }
}

export function stepRunValues(
  agent: Pick<Schemas['AgentStep'], 'run' | 'fallbacks'> | undefined,
): StepRunValues {
  return {
    run: agent?.run ? choiceValues(agent.run) : null,
    fallbacks: (agent?.fallbacks ?? []).map(choiceValues),
  }
}

/** The body of a choice: an empty account or model is left out. */
export function choiceBody(values: ChoiceValues): Choice {
  const account = values.account.trim()
  const model = values.model.trim()
  return { provider: values.provider, ...(account ? { account } : {}), ...(model ? { model } : {}) }
}

/** The agent of a step with the run and the fallbacks of the form. Fallbacks need a run to follow. */
export function applyStepRun(agent: Schemas['AgentStep'], values: StepRunValues): Schemas['AgentStep'] {
  const { run: _run, fallbacks: _fallbacks, ...rest } = agent
  if (values.run === null) return rest
  return {
    ...rest,
    run: choiceBody(values.run),
    ...(values.fallbacks.length > 0 ? { fallbacks: values.fallbacks.map(choiceBody) } : {}),
  }
}

/** The errors of one choice, keyed by `${prefix}.model` and `${prefix}.account`. */
export function validateChoice(
  prefix: string,
  values: ChoiceValues,
  accounts: readonly Pick<Account, 'name' | 'provider'>[],
): FormErrors {
  const errors: FormErrors = {}
  const model = values.model.trim()
  if (model !== '' && !modelPattern.test(model)) errors[`${prefix}.model`] = 'errors.field.invalid_format'
  const account = values.account.trim()
  if (account !== '') {
    const found = accounts.find((item) => item.name === account)
    if (!found) errors[`${prefix}.account`] = 'errors.field.unknown_provider_account'
    else if (
      values.provider !== 'opencode' &&
      familyOfProvider[found.provider] !== familyOfProvider[values.provider]
    ) {
      errors[`${prefix}.account`] = 'errors.field.provider_account_mismatch'
    }
  }
  return errors
}

export function validateStepRun(
  values: StepRunValues,
  accounts: readonly Pick<Account, 'name' | 'provider'>[],
): FormErrors {
  const errors: FormErrors = {}
  if (values.run) Object.assign(errors, validateChoice('run', values.run, accounts))
  if (values.fallbacks.length > maxFallbacks) errors.fallbacks = 'errors.field.out_of_range'
  values.fallbacks.forEach((choice, index) =>
    Object.assign(errors, validateChoice(`fallbacks[${index}]`, choice, accounts)),
  )
  return errors
}

/** The list with the entry at `index` moved by `by` places, or the same list when it cannot move. */
export function moveEntry<T>(list: readonly T[], index: number, by: -1 | 1): T[] {
  const target = index + by
  const copy = [...list]
  if (target < 0 || target >= copy.length || index < 0 || index >= copy.length) return copy
  const [entry] = copy.splice(index, 1)
  copy.splice(target, 0, entry as T)
  return copy
}

/** The accounts of a provider the choice can name: the same family, any family for opencode. */
export function accountsFor(provider: AgentType, accounts: readonly Account[]): Account[] {
  return accounts.filter(
    (account) => provider === 'opencode' || familyOfProvider[account.provider] === familyOfProvider[provider],
  )
}
