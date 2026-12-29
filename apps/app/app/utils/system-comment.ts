// SPDX-License-Identifier: Elastic-2.0

/**
 * What the app shows for a system comment. The server gives each one a stable `code`. The app has a text
 * for the codes it knows, in the language of the person. Where the body of the server carries a detail
 * (the failure of a run, the number of a new task, the reason of an attention), the detail shows below
 * the text. A code the app does not know, or no code at all, shows the body as it is.
 */

/** The codes whose body is a detail, not a sentence of its own. */
export const codesWithDetail: readonly string[] = [
  'run_repeated',
  'run_interrupted',
  'task_created',
  'suggestion_task',
  'suggestion_note',
  'branch_named',
  'dependency_added',
  'dependency_ignored',
  'started_anyway',
  'secret_caught',
  'work_kept_on_runner',
  'likely_duplicate',
  'reported_again',
  'report_added',
  'report_ignored',
  'closed_as_duplicate',
  'duplicate_not_closed',
  'reopened',
  'task_not_created',
  'passed_on',
  'retried',
  'moved',
  'restored_as',
  'restored_from',
  'pre_review_return',
  'conflict_return',
  'unchanged_return',
  'hold_task_canceled',
]

const attentionPrefix = 'needs_attention.'

export interface SystemCommentView {
  /** The message key of the sentence, or `null` when the body is all there is. */
  key: string | null
  /** The detail below the sentence, or `null`. */
  detail: string | null
}

export function systemCommentView(
  comment: { kind: string; code?: string | null; body: string },
  hasMessage: (key: string) => boolean,
  orchestrator?: string,
): SystemCommentView {
  const code = comment.code
  const own: SystemCommentView = { key: null, detail: null }
  if (comment.kind !== 'system' || !code) return own
  // The server names the orchestrator where it names a person who retried or moved.
  const named = (code === 'retried' || code === 'moved') && comment.body === 'the orchestrator'
  const body = named ? (orchestrator ?? comment.body) : comment.body
  const detail = body.trim() === '' ? null : body
  if (code.startsWith(attentionPrefix)) {
    const key = `task.attention.${code.slice(attentionPrefix.length)}`
    return hasMessage(key) ? { key, detail } : own
  }
  const key = `task.systemComment.${code}`
  if (!hasMessage(key)) return own
  return { key, detail: codesWithDetail.includes(code) ? detail : null }
}
