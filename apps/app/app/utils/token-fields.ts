// SPDX-License-Identifier: Elastic-2.0

export interface TokenFields {
  command_output_chars?: number | null
  run_warning_tokens?: number | null
  run_stop_tokens?: number | null
  task_limit_tokens?: number | null
}

export function tokenFields(input?: TokenFields): TokenFields {
  const { command_output_chars, run_warning_tokens, run_stop_tokens, task_limit_tokens } = input ?? {}
  return { command_output_chars, run_warning_tokens, run_stop_tokens, task_limit_tokens }
}

// These are the shipped step defaults in workflow.ResolveTokens. Zero is an explicit choice.
export function inheritedTokenFields(
  key: string,
  settings?: TokenFields & { task_limits?: { tokens?: number | null } | null },
) {
  const defaults: Record<string, [number, number]> = {
    review: [500000, 1000000],
    plan: [500000, 1000000],
    triage: [150000, 300000],
    open_pr: [150000, 300000],
    security: [300000, 600000],
    research: [525000, 1050000],
  }
  const [warning, stop] = Object.hasOwn(defaults, key) ? defaults[key]! : ([1200000, 2900000] as const)
  return {
    command_output_chars: settings?.command_output_chars ?? 30000,
    run_warning_tokens: settings?.run_warning_tokens ?? warning,
    run_stop_tokens: settings?.run_stop_tokens ?? stop,
    task_limit_tokens: settings?.task_limits?.tokens ?? 9000000,
  }
}
