// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

export const specialTargets = ['next', 'done', 'canceled'] as const

export interface FlowRow {
  key: string
  name: string
  type: Schemas['StepType']
  outcomes: { key: string; label: string; special: boolean; back: boolean }[]
  /** What the agent or the person of the step is told to do, empty without a text. */
  instruction: string
  /** Only a signed-in person answers the step. */
  personOnly: boolean
  /** Only an agent step has these. */
  agent?: {
    resultSchema: Schemas['ResultSchema']
    run: Schemas['RunChoice'] | null
    fallbacks: Schemas['RunChoice'][]
  }
}

/** One line of what runs a step: a choice, or no choice when any signed-in provider may run it. */
export interface RunLine {
  /** `default` when the step has no run and the default of the installation applies, `any` when there is none. */
  via: 'own' | 'default' | 'any'
  choice: Schemas['RunChoice'] | null
}

/**
 * What runs an agent step, in the order the scheduler tries it: the run, or else the default of the
 * installation, or else any provider, then the fallbacks. A step may have fallbacks without a run.
 */
export function runLines(
  agent: { run: Schemas['RunChoice'] | null; fallbacks: Schemas['RunChoice'][] },
  defaultRun: Schemas['RunChoice'] | null | undefined,
): RunLine[] {
  const first: RunLine = agent.run
    ? { via: 'own', choice: agent.run }
    : defaultRun
      ? { via: 'default', choice: defaultRun }
      : { via: 'any', choice: null }
  return [first, ...agent.fallbacks.map((choice): RunLine => ({ via: 'own', choice }))]
}

/** The workflow as rows for the read-only flow list. `back` marks a jump to this step or an earlier one. */
export function describeFlow(steps: readonly Schemas['Step'][]): FlowRow[] {
  const position = new Map(steps.map((step, index) => [step.key, index]))
  return steps.map((step, index) => ({
    key: step.key,
    name: step.name || step.key,
    type: step.type,
    outcomes: step.outcomes.map((outcome) => {
      const target = position.get(outcome.to)
      const special = target === undefined
      const label = special ? outcome.to : steps[target]?.name || outcome.to
      return { key: outcome.key, label, special, back: target !== undefined && target <= index }
    }),
    instruction: step.agent?.instruction ?? step.human?.instruction ?? '',
    personOnly: step.human?.person_only ?? false,
    agent: step.agent
      ? {
          resultSchema: step.agent.result_schema ?? 'work',
          run: step.agent.run ?? null,
          fallbacks: step.agent.fallbacks ?? [],
        }
      : undefined,
  }))
}
