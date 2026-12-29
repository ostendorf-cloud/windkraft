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
