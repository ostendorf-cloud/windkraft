// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { FormErrors } from './task-forms'
import { choiceBody, choiceValues, validateChoice, type ChoiceValues } from './run-choice'

/** The fewest and the most models of a round. */
export const minOpinionModels = 2
export const maxOpinionModels = 5

/** The runs a round of `models` models costs: without a disputed point, and at most with one. */
export function opinionRuns(models: number): { runs: number; max: number } {
  return { runs: models + 1, max: 2 * models + 2 }
}

/** The models of a new form: those of the setting, else two that differ. */
export function initialModels(runs: readonly Schemas['RunChoice'][] | undefined): ChoiceValues[] {
  if (runs && runs.length > 0) return runs.map(choiceValues)
  return (['claude', 'codex'] as const).map((provider) => ({
    provider,
    account: '',
    model: '',
    thinking: '',
  }))
}

/**
 * The errors of a list of models under `field`: each choice under `field[i]` and the list itself under
 * `field`. An empty list is allowed only for the setting.
 */
export function validateModels(
  field: string,
  models: readonly ChoiceValues[],
  accounts: readonly Pick<Schemas['ProviderAccount'], 'name' | 'provider'>[],
  optional = false,
): FormErrors {
  const errors: FormErrors = {}
  models.forEach((values, index) =>
    Object.assign(errors, validateChoice(`${field}[${index}]`, values, accounts)),
  )
  const count = models.length
  if (count < minOpinionModels && !(optional && count === 0)) errors[field] = 'errors.field.too_short'
  else if (count > maxOpinionModels) errors[field] = 'errors.field.too_long'
  else if (new Set(models.map((values) => JSON.stringify(choiceBody(values)))).size < count) {
    errors[field] = 'errors.field.not_unique'
  }
  return errors
}

/** The text of an error of the list itself, which the texts of a single field would not fit. */
export function modelsErrorKey(key: string | undefined): string | null {
  switch (key) {
    case undefined:
      return null
    case 'errors.field.too_short':
    case 'errors.field.required':
      return 'opinions.error.tooFew'
    case 'errors.field.too_long':
      return 'opinions.error.tooMany'
    case 'errors.field.not_unique':
      return 'opinions.error.notUnique'
    default:
      return key
  }
}

/** The name of a model: its provider, then what the choice pins. */
export function modelName(run: Schemas['RunChoice'], provider: string): string {
  return [provider, run.account, run.model, run.thinking].filter(Boolean).join(' · ')
}
