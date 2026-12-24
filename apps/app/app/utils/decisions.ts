// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

export const decisionStatuses = [
  'proposed',
  'accepted',
  'superseded',
  'retired',
] as const satisfies readonly Schemas['DecisionStatus'][]

export const decisionScopes = ['global', 'project'] as const satisfies readonly Schemas['DecisionScope'][]

export const skipReasons = [
  'no_front_matter',
  'unknown_status',
  'too_large',
  'over_limit',
] as const satisfies readonly Schemas['SkippedFile']['reason'][]

/** The number of a record as its file name writes it. */
export const decisionNumber = (value: number) => String(value).padStart(4, '0')

/** The statuses of the `status` parameter of the address, each once. Unknown words are left out. */
export function statusesFromParam(value: string | null): Schemas['DecisionStatus'][] {
  const words = (value ?? '').split(',')
  return decisionStatuses.filter((status) => words.includes(status))
}

/** The `status` parameter for a choice, `null` for none. */
export function statusParam(
  current: Schemas['DecisionStatus'][],
  status: Schemas['DecisionStatus'],
  on: boolean,
): string | null {
  const next = decisionStatuses.filter((other) => (other === status ? on : current.includes(other)))
  return next.length > 0 ? next.join(',') : null
}

/** `owner/name` of a repository address, the address itself when it has another form. */
export function repositoryName(url: string): string {
  const match = /^(?:git@github\.com:|https:\/\/github\.com\/)([^/]+\/[^/]+?)(?:\.git)?\/?$/.exec(url)
  return match?.[1] ?? url
}

/**
 * The day of a record, `YYYY-MM-DD`, in the format of the locale. It is a day and no moment, so no time
 * zone moves it. Another text stays as it is.
 */
export function formatDay(value: string, locale: string): string {
  const day = new Date(`${value}T00:00:00Z`)
  if (Number.isNaN(day.getTime())) return value
  return new Intl.DateTimeFormat(locale, {
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    timeZone: 'UTC',
  }).format(day)
}
