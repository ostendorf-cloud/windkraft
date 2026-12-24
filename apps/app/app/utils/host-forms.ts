// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { FormErrors } from './task-forms'

// The rules of the form of a host and the readings of an operation.

export interface HostValues {
  name: string
}

export function hostValues(host?: Schemas['Host']): HostValues {
  return { name: host?.name ?? '' }
}

export function validateHost(values: HostValues): FormErrors {
  const errors: FormErrors = {}
  const name = values.name.trim()
  if (name === '') errors.name = 'errors.field.required'
  else if (name.length > 60) errors.name = 'errors.field.too_long'
  return errors
}

/** The body of a new host and of a rename. */
export function hostBody(values: HostValues): Schemas['HostCreate'] & Schemas['HostUpdate'] {
  return { name: values.name.trim() }
}

/** How long a step took, in milliseconds. Null while it has not ended. */
export function stepMillis(step: Schemas['HostStep']): number | null {
  if (!step.started_at || !step.ended_at) return null
  return Math.max(0, Date.parse(step.ended_at) - Date.parse(step.started_at))
}

/** The command on a machine that removes the service of its host. */
export const uninstallHostCommand = 'sudo /opt/windkraft-host/current/windkraft-runner host-service uninstall'

/** The agent programs a setup can install, in the order of the form. */
export const setupAgents = ['claude', 'codex', 'antigravity'] as const
export type SetupAgent = (typeof setupAgents)[number]

/** The form of a setup. The git login comes from the store of the settings. */
export interface SetupValues {
  claude: boolean
  codex: boolean
  antigravity: boolean
  /** The slots as typed. */
  claude_slots: string
  codex_slots: string
  antigravity_slots: string
}

export function setupValues(chosen: Partial<Record<SetupAgent, boolean>> = {}): SetupValues {
  return {
    claude: chosen.claude ?? false,
    codex: chosen.codex ?? false,
    antigravity: chosen.antigravity ?? false,
    claude_slots: '1',
    codex_slots: '1',
    antigravity_slots: '1',
  }
}

/**
 * The chosen programs whose slots the form asks for. A program the runner already has keeps its slots,
 * which change on the Runners page.
 */
export function slotsAsked(values: SetupValues, onRunner: readonly string[]): SetupAgent[] {
  return setupAgents.filter((agent) => values[agent] && !onRunner.includes(agent))
}

export function validateSetup(values: SetupValues, onRunner: readonly string[] = []): FormErrors {
  const errors: FormErrors = {}
  for (const agent of slotsAsked(values, onRunner)) {
    const slots = values[`${agent}_slots`].trim()
    if (!/^\d+$/.test(slots) || Number(slots) < 1 || Number(slots) > 50)
      errors[`${agent}_slots`] = 'errors.field.out_of_range'
  }
  return errors
}

/** The body of a setup. It names no login: the server takes the stored one. */
export function setupBody(values: SetupValues, onRunner: readonly string[] = []): Schemas['HostSetup'] {
  const body: Schemas['HostSetup'] = {
    agents: { claude: values.claude, codex: values.codex, antigravity: values.antigravity },
  }
  for (const agent of slotsAsked(values, onRunner)) body[`${agent}_slots`] = Number(values[`${agent}_slots`])
  return body
}

/** The field of the form that a field of the server's error names. */
export function setupFieldName(field: string): string {
  return field.replace(/^setup\./, '')
}
