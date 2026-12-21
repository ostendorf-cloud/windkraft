// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

// The rules of the message field. Components show the result and send the request.

export const messageMaxLength = 4000

/** The field takes a message when it holds text, fits and no send is on its way. */
export function canSend(text: string, busy: boolean): boolean {
  const trimmed = text.trim()
  return !busy && trimmed !== '' && trimmed.length <= messageMaxLength
}

/** Ctrl+Enter or Cmd+Enter sends. */
export function isSendShortcut(event: { key: string; ctrlKey: boolean; metaKey: boolean }): boolean {
  return event.key === 'Enter' && (event.ctrlKey || event.metaKey)
}

/** The field is off while no agent profile is set for chats: nothing would sort a message. */
export function fieldDisabled(settings: { initiative_agent_profile?: string | null } | undefined): boolean {
  return !settings?.initiative_agent_profile
}

export type MessageLine =
  | { kind: 'sorting' }
  | { kind: 'task'; number: number | null; id: string | null }
  | { kind: 'chat'; number: number | null; id: string | null }
  | { kind: 'continue'; number: number | null; id: string | null }
  | { kind: 'failed'; detail: string | null }

/** What the line under the field says about a message. */
export function messageLine(message: Schemas['Message']): MessageLine {
  if (message.state === 'failed') return { kind: 'failed', detail: message.failure_detail }
  if (message.state === 'sorted' && message.action === 'task')
    return { kind: 'task', number: message.task_number, id: message.task_id }
  if (message.state === 'sorted' && message.action === 'chat')
    return { kind: 'chat', number: message.initiative_number, id: message.initiative_id }
  if (message.state === 'sorted' && message.action === 'continue')
    return { kind: 'continue', number: message.initiative_number, id: message.initiative_id }
  return { kind: 'sorting' }
}

/** The route of what the sorting made, without the locale. */
export function linkOf(line: MessageLine): string | null {
  if (line.kind === 'task' && line.id) return `/tasks/${line.id}`
  if ((line.kind === 'chat' || line.kind === 'continue') && line.id) return `/initiatives/${line.id}`
  return null
}

/** One short line of the message for the list: its first line, cut. */
export function preview(body: string, max = 80): string {
  const first = body.trim().split('\n', 1)[0] ?? ''
  return first.length > max ? `${first.slice(0, max - 1)}…` : first
}
