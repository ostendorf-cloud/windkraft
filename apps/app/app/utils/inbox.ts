// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import type { LabelFamily } from '../composables/useEnumLabel'
import { humanizeKey, nextSelection } from './text'

type Item = Schemas['InboxItem']
type Label = (family: LabelFamily, value: string) => string

/**
 * The text of a row of the inbox. The server says in `audience` who acts next. A person reads why the
 * item is theirs, what waits with the orchestrator says what it waits for. A proposal shows the reason
 * of the orchestrator, which is untrusted text.
 */
export function inboxNote(item: Item, label: Label, silent?: (since: string) => string): string {
  if (item.kind === 'proposal') return item.proposal?.reason ?? ''
  const task = item.task
  if (!task) return ''
  const kind = item.human_kind ? label('human.kind', item.human_kind) : null
  if (item.audience === 'orchestrator') {
    if (task.attention_reason) return label('task.attention', task.attention_reason)
    if (!task.step_key) return kind ?? label('inbox.reason', item.reason)
    // The key of an approval step names what waits, such as "Plan approval".
    const step = humanizeKey(task.step_key)
    return kind && item.human_kind !== 'approval' ? `${step} · ${kind}` : step
  }
  if (task.passed_on_reason) return task.passed_on_reason
  if (task.person_reason === 'no_reaction' && task.no_reaction_since && silent)
    return silent(task.no_reaction_since)
  if (task.person_reason) return label('inbox.personReason', task.person_reason)
  return [label('inbox.reason', item.reason), kind].filter(Boolean).join(' · ')
}

/**
 * The item after the selected one, else the one before. An item may have no task, so its ID counts.
 * A caught secret is passed over: it is closed in its row and cannot be selected.
 */
export function nextInboxItem(items: readonly Item[], current: string | null): Item | null {
  const ids = items.filter((item) => item.kind !== 'secret').map((item) => item.id)
  const id = nextSelection(ids, current)
  return items.find((item) => item.id === id) ?? null
}
