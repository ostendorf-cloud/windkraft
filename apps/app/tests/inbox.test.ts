// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { describe, expect, it } from 'vitest'
import { inboxNote, nextInboxItem } from '../app/utils/inbox'

type Item = Schemas['InboxItem']

function item(extra: Partial<Item>, task: Partial<Schemas['TaskSummary']> | null = {}): Item {
  return {
    id: 'a',
    kind: 'task',
    audience: 'person',
    level: 'important',
    reason: 'human_step',
    human_kind: 'approval',
    open_proposals: 0,
    proposal: null,
    secret: null,
    project_name: 'shop',
    waiting_since: '2026-12-20T09:00:00Z',
    task: task && ({ step_key: 'plan_approval', ...task } as Schemas['TaskSummary']),
    ...extra,
  }
}

const label = (family: string, value: string) => `${family}:${value}`

describe('inboxNote', () => {
  it('shows a person the text of the one who passed the item on', () => {
    const passed = item({}, { person_reason: 'passed_on', passed_on_reason: 'Grant the access.' })
    expect(inboxNote(passed, label)).toBe('Grant the access.')
  })

  it('says why the item needs a person', () => {
    expect(inboxNote(item({}, { person_reason: 'authority' }), label)).toBe('inbox.personReason:authority')
  })

  it('says since when the orchestrator did not react', () => {
    const silent = item({}, { person_reason: 'no_reaction', no_reaction_since: '2026-12-23T14:05:00Z' })
    expect(inboxNote(silent, label, (since) => `since ${since}`)).toBe('since 2026-12-23T14:05:00Z')
    expect(inboxNote(silent, label)).toBe('inbox.personReason:no_reaction')
  })

  it('says what waits for a person without a reason', () => {
    expect(inboxNote(item({}), label)).toBe('inbox.reason:human_step · human.kind:approval')
  })

  it('says what the orchestrator has to do: the step or the fault', () => {
    const own = { audience: 'orchestrator' as const }
    expect(inboxNote(item(own), label)).toBe('Plan approval')
    expect(inboxNote(item({ ...own, human_kind: 'answers' }, { step_key: 'plan' }), label)).toBe(
      'Plan · human.kind:answers',
    )
    const fault = item({ ...own, reason: 'needs_attention' }, { attention_reason: 'run_failed' })
    expect(inboxNote(fault, label)).toBe('task.attention:run_failed')
  })

  it('shows the reason of a proposal, also without a task', () => {
    const proposal = { reason: 'The limit is too low.' } as Schemas['OrchestratorLogEntry']
    expect(inboxNote(item({ kind: 'proposal', reason: 'proposal', proposal }, null), label)).toBe(
      'The limit is too low.',
    )
  })
})

describe('nextInboxItem', () => {
  const list = [item({ id: 'a' }), item({ id: 'p', kind: 'proposal' }, null), item({ id: 'c' })]

  it('selects by the ID of the item, so a proposal without a task counts', () => {
    expect(nextInboxItem(list, 'a')?.id).toBe('p')
    expect(nextInboxItem(list, 'p')?.id).toBe('c')
    expect(nextInboxItem(list, 'c')?.id).toBe('p')
  })

  it('passes over a caught secret, with or without a task', () => {
    const secret = (id: string, task: null | object = {}) => item({ id, kind: 'secret' }, task)
    const mixed = [item({ id: 'a' }), secret('s'), secret('t', null), item({ id: 'c' })]
    expect(nextInboxItem(mixed, 'a')?.id).toBe('c')
    expect(nextInboxItem(mixed, 'c')?.id).toBe('a')
  })

  it('selects nothing without a selection or without another item', () => {
    expect(nextInboxItem(list, null)).toBeNull()
    expect(nextInboxItem([list[0]!], 'a')).toBeNull()
  })
})
