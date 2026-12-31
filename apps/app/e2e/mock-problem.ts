// SPDX-License-Identifier: Elastic-2.0

// An error answer of the mock API in the shape of the server: a fixed title per code, and the reason of a
// refusal in `detail`.
import type { components } from '@windkraft/api-client'

type Schemas = components['schemas']
type Refusal = 'conflict' | 'invalid_state'

export interface ProblemAnswer {
  status: number
  body: Schemas['Problem']
}

/** What an answer holds beside the reason. */
export type ProblemExtra = Pick<Schemas['Problem'], 'errors' | 'tasks'>

const titles: Record<Schemas['ErrorCode'], string> = {
  unauthenticated: 'Sign in to use the API',
  session_required: 'Sign in with the web app to do this',
  token_limit_reached: 'The limit of API tokens is reached',
  login_not_allowed: 'The GitHub login is not allowed',
  origin_not_allowed: 'The origin is not allowed',
  forbidden: 'This token may not use this route',
  not_found: 'The resource does not exist',
  validation_failed: 'The request is not valid',
  program_missing: 'The runner lacks the agent program',
  conflict: 'The request conflicts with the current state',
  invalid_state: 'The action is not valid in the current state',
  commits_may_be_lost: 'Commits that were never pushed could be lost',
  built_in_workflow: 'A built-in workflow is read only: only what runs a step and its time limit can change',
  payload_too_large: 'The request body is too large',
  rate_limited: 'Too many requests',
  internal: 'The server failed to handle the request',
}

/**
 * A `conflict` or `invalid_state` names the sentence of the server for its case. `null` is for the few
 * cases in which the server knows none.
 */
export function problem(status: number, code: Refusal, detail: string | null): ProblemAnswer
export function problem(
  status: number,
  code: Exclude<Schemas['ErrorCode'], Refusal>,
  extra?: ProblemExtra,
): ProblemAnswer
export function problem(
  status: number,
  code: Schemas['ErrorCode'],
  rest?: string | null | ProblemExtra,
): ProblemAnswer {
  const detail = typeof rest === 'string' ? rest : undefined
  const extra = typeof rest === 'object' ? rest : undefined
  // Without a reason a conflict is a change in the meantime.
  const title = code === 'conflict' && !detail ? 'The resource changed in the meantime' : titles[code]
  return {
    status,
    body: { type: 'about:blank', title, status, code, ...(detail ? { detail } : {}), ...extra },
  }
}
