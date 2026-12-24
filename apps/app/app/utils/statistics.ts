// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

export const statisticsGroups = [
  'step',
  'project',
  'agent_type',
  'model',
] as const satisfies readonly Schemas['StatisticsGroupBy'][]

export function statisticsGroup(value: string | null | undefined): Schemas['StatisticsGroupBy'] {
  return statisticsGroups.find((group) => group === value) ?? 'step'
}

const metrics: Record<Schemas['StatisticsMetric'], true> = {
  returned: true,
  not_first_pass: true,
  rounds: true,
  failed: true,
  repeated: true,
  check_failed: true,
  check_repeated: true,
  finding: true,
}

/** A value of a table of the view "Results". */
export interface StatisticsCell {
  text: string
  /** The list of the tasks behind the value. */
  to?: { path: string; query: Query }
  note?: string
  /** A second line below the note. */
  detail?: string
}

export interface StatisticsRow {
  id: string
  name: string
  /** A second line below the name. */
  note?: string
  cells: StatisticsCell[]
  total?: boolean
}

/** The number a list of tasks stands behind. */
export interface StatisticsSelection {
  metric: Schemas['StatisticsMetric']
  key?: string
  reason?: string
  check?: string
  /** Only the runs of this runner. It is not the filter `runner`, so the way back does not set that. */
  on_runner?: string
}

export function isStatisticsMetric(value: string | null | undefined): value is Schemas['StatisticsMetric'] {
  return Object.hasOwn(metrics, value ?? '')
}

export type Query = Record<string, string | null | (string | null)[] | undefined>

/** The parameters of the page Activity that the list of tasks keeps: period, filters and split. */
const kept = ['range', 'from', 'to', 'project', 'account', 'runner', 'split'] as const

function keep(query: Query): Query {
  return Object.fromEntries(kept.flatMap((name) => (query[name] ? [[name, query[name]]] : [])))
}

/** The query of the list of the tasks behind a number. */
export function statisticsTasksQuery(query: Query, selection: StatisticsSelection): Query {
  const chosen = Object.entries(selection).filter(([, value]) => value)
  return { ...keep(query), ...Object.fromEntries(chosen) }
}

/** The query that leads from a list back to the view "Results". */
export function statisticsBackQuery(query: Query): Query {
  return { ...keep(query), view: 'results' }
}
