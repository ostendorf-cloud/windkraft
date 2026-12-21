// SPDX-License-Identifier: Elastic-2.0

import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import {
  canSend,
  fieldDisabled,
  isSendShortcut,
  linkOf,
  messageLine,
  messageMaxLength,
  preview,
} from '../app/utils/messages'
import { queryKeysForEvent } from '../app/utils/live-events'

function message(over: Partial<Schemas['Message']>): Schemas['Message'] {
  return {
    id: 'm1',
    body: 'Fix the typo',
    state: 'pending',
    action: null,
    task_id: null,
    task_number: null,
    initiative_id: null,
    initiative_number: null,
    comment: null,
    failure_detail: null,
    created_at: '2026-12-21T10:00:00Z',
    updated_at: '2026-12-21T10:00:00Z',
    ...over,
  }
}

describe('the message field', () => {
  it('is empty: nothing to send', () => {
    expect(canSend('', false)).toBe(false)
    expect(canSend('  \n ', false)).toBe(false)
  })

  it('sends a message that fits, and not while sending', () => {
    expect(canSend('Fix the typo', false)).toBe(true)
    expect(canSend('Fix the typo', true)).toBe(false)
    expect(canSend('x'.repeat(messageMaxLength + 1), false)).toBe(false)
  })

  it('sends with Ctrl or Cmd and Enter only', () => {
    expect(isSendShortcut({ key: 'Enter', ctrlKey: true, metaKey: false })).toBe(true)
    expect(isSendShortcut({ key: 'Enter', ctrlKey: false, metaKey: true })).toBe(true)
    expect(isSendShortcut({ key: 'Enter', ctrlKey: false, metaKey: false })).toBe(false)
    expect(isSendShortcut({ key: 'a', ctrlKey: true, metaKey: false })).toBe(false)
  })

  it('is disabled without an agent profile for chats', () => {
    expect(fieldDisabled({ initiative_agent_profile: null })).toBe(true)
    expect(fieldDisabled({})).toBe(true)
    expect(fieldDisabled({ initiative_agent_profile: 'chat' })).toBe(false)
  })
})

describe('the result line', () => {
  it('says sorting while the message waits or runs', () => {
    expect(messageLine(message({ state: 'pending' }))).toEqual({ kind: 'sorting' })
    expect(messageLine(message({ state: 'running' }))).toEqual({ kind: 'sorting' })
  })

  it('links a task and a chat', () => {
    const task = messageLine(message({ state: 'sorted', action: 'task', task_id: 't1', task_number: 812 }))
    expect(task).toEqual({ kind: 'task', number: 812, id: 't1' })
    expect(linkOf(task)).toBe('/tasks/t1')
    const chat = messageLine(
      message({ state: 'sorted', action: 'chat', initiative_id: 'i1', initiative_number: 14 }),
    )
    expect(linkOf(chat)).toBe('/initiatives/i1')
    const more = messageLine(
      message({ state: 'sorted', action: 'continue', initiative_id: 'i1', initiative_number: 14 }),
    )
    expect(more.kind).toBe('continue')
    expect(linkOf(more)).toBe('/initiatives/i1')
  })

  it('shows the reason of a failure and links nothing', () => {
    const line = messageLine(message({ state: 'failed', failure_detail: 'The agent wrote no result.' }))
    expect(line).toEqual({ kind: 'failed', detail: 'The agent wrote no result.' })
    expect(linkOf(line)).toBeNull()
  })

  it('cuts the preview to the first line', () => {
    expect(preview('one\ntwo')).toBe('one')
    expect(preview('x'.repeat(100), 10)).toBe('xxxxxxxxx…')
  })

  it('is read again on a message event', () => {
    expect(queryKeysForEvent('message')).toEqual(['messages'])
  })
})

describe('the words of the app', () => {
  const visible: string[] = []
  function walk(node: unknown) {
    if (typeof node === 'string') visible.push(node)
    else if (node && typeof node === 'object') Object.values(node).forEach(walk)
  }
  for (const locale of ['en-US', 'de-DE']) {
    it(`${locale} has no initiative or Vorhaben in a text`, () => {
      visible.length = 0
      walk(JSON.parse(readFileSync(new URL(`../i18n/locales/${locale}.json`, import.meta.url), 'utf8')))
      expect(visible.length).toBeGreaterThan(100)
      expect(visible.filter((text) => /initiative|vorhaben/i.test(text))).toEqual([])
    })
  }
})
