// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

export const specialTargets = ['next', 'done', 'canceled'] as const

export interface FlowRow {
  key: string
  name: string
  type: Schemas['StepType']
  outcomes: { key: string; label: string; special: boolean; back: boolean }[]
  /** Only an agent step has these. */
  agent?: {
    skills: string[]
    resultSchema: Schemas['ResultSchema']
    instruction: string
    run: Schemas['RunChoice'] | null
    fallbacks: Schemas['RunChoice'][]
  }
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
    agent: step.agent
      ? {
          skills: step.agent.skills ?? [],
          resultSchema: step.agent.result_schema ?? 'work',
          instruction: step.agent.instruction ?? '',
          run: step.agent.run ?? null,
          fallbacks: step.agent.fallbacks ?? [],
        }
      : undefined,
  }))
}
