// SPDX-License-Identifier: Elastic-2.0

import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import type { Schemas } from '@windkraft/api-client'
import {
  canSend,
  chatState,
  conversationDays,
  dayParts,
  diffLines,
  effectAnswerLine,
  isSendShortcut,
  localDate,
  messageMaxLength,
  notesChange,
  suggestedRuns,
  taskFromText,
} from '../app/utils/chat'
import { queryKeysForEvent } from '../app/utils/live-events'

describe('the field', () => {
  it('sends a text that fits, and not while sending', () => {
    expect(canSend('  \n ', false)).toBe(false)
    expect(canSend('Fix the typo', false)).toBe(true)
    expect(canSend('Fix the typo', true)).toBe(false)
    expect(canSend('x'.repeat(messageMaxLength + 1), false)).toBe(false)
  })

  it('sends with Ctrl or Cmd and Enter only', () => {
    expect(isSendShortcut({ key: 'Enter', ctrlKey: true, metaKey: false })).toBe(true)
    expect(isSendShortcut({ key: 'Enter', ctrlKey: false, metaKey: true })).toBe(true)
    expect(isSendShortcut({ key: 'Enter', ctrlKey: false, metaKey: false })).toBe(false)
  })

  it('makes a task of the text: the first line is the title, the whole text the description', () => {
    expect(taskFromText(' Fix the typo \nIt is on the login page. ')).toEqual({
      title: 'Fix the typo',
      description: 'Fix the typo \nIt is on the login page.',
    })
    const long = '🙂'.repeat(250)
    const made = taskFromText(long)
    expect([...made.title]).toHaveLength(200)
    expect(made.description).toBe(long)
  })
})

function orchestrator(over: Partial<Schemas['Orchestrator']>): Schemas['Orchestrator'] {
  return {
    mode: 'built-in',
    authority: [],
    token: null,
    open_proposals: 0,
    not_reacting: null,
    no_reaction_minutes: 60,
    sort_run: null,
    decide_run: null,
    daily_limit_usd: null,
    daily_limit_reached_until: null,
    turn_running: false,
    last_failure: null,
    failed_events: [],
    session: null,
    ...over,
  }
}

describe('the state line', () => {
  it('says what a session outside does, and ends a wait by the clock of the page', () => {
    const since = '2026-12-20T09:00:00Z'
    const at = Date.parse(since)
    const external = (state: 'working' | 'waiting' | 'none', s: string | null) =>
      orchestrator({ mode: 'external', session: { state, since: s } })
    expect(chatState(external('working', since), at + 3_600_000)).toEqual({ kind: 'sessionWorking', since })
    expect(chatState(external('waiting', since), at + 119_000)).toEqual({ kind: 'sessionWaiting' })
    expect(chatState(external('waiting', since), at + 120_000)).toEqual({ kind: 'sessionNone', since })
    expect(chatState(external('none', null), at)).toEqual({ kind: 'sessionNone', since: null })
  })

  const failure = { turn_id: 't', detail: 'broken', at: '2026-12-20T09:00:00Z' }

  it('says one thing, the most blocking first', () => {
    expect(chatState(orchestrator({ mode: 'off', turn_running: true })).kind).toBe('off')
    expect(chatState(orchestrator({ mode: 'external' })).kind).toBe('sessionNone')
    expect(chatState(orchestrator({ daily_limit_reached_until: 'x', turn_running: true }))).toEqual({
      kind: 'limit',
      until: 'x',
    })
    expect(chatState(orchestrator({ turn_running: true, last_failure: failure })).kind).toBe('working')
    expect(chatState(orchestrator({ last_failure: failure }))).toEqual({
      kind: 'failed',
      turnId: 't',
      detail: 'broken',
    })
    expect(chatState(orchestrator({})).kind).toBe('waiting')
  })
})

function message(id: string, created_at: string): Schemas['OrchestratorMessage'] {
  return {
    id,
    author: 'person',
    user: null,
    turn_id: null,
    body: id,
    length: 1,
    truncated: false,
    corrects_id: null,
    created_at,
    actions: [],
    questions: [],
  }
}

describe('the conversation', () => {
  it('runs from the oldest day to the newest, with the counts of each day once', () => {
    const counts = [{ key: 'plan' as const, operation: 'respondToTask', outcome: 'approve', count: 1 }]
    const newer = '2026-12-20T12:00:00Z'
    const older = '2026-12-18T12:00:00Z'
    const days = conversationDays([
      { items: [message('c', newer), message('b', newer)], days: [{ date: localDate(newer), counts }] },
      { items: [message('b', newer), message('a', older)], days: [{ date: localDate(newer), counts: [] }] },
    ])
    expect(days.map((day) => [day.date, day.messages.map((m) => m.id)])).toEqual([
      [localDate(older), ['a']],
      [localDate(newer), ['b', 'c']],
    ])
    expect(days[1]!.counts).toEqual(counts)
  })

  it('counts a day by what was done', () => {
    expect(
      dayParts([
        { key: 'plan', operation: 'respondToTask', outcome: 'approve', count: 6 },
        { key: 'answers', operation: 'respondToTask', outcome: 'answer', count: 2 },
        { key: 'plan', operation: 'respondToTask', outcome: 'reject', count: 1 },
        { key: 'tasks', operation: 'somethingNew', outcome: '', count: 3 },
      ]),
    ).toEqual([
      { phrase: 'approved', count: 6 },
      { phrase: 'sentBack', count: 1 },
      { phrase: 'answered', count: 2 },
      { phrase: 'other', count: 3 },
    ])
  })

  it('counts the steering of projects and runners as settings', () => {
    expect(
      dayParts([
        { key: 'projects', operation: 'updateProject', outcome: '', count: 1 },
        { key: 'projects', operation: 'setProjectPriorityGroup', outcome: '', count: 2 },
        { key: 'runners', operation: 'replaceRunner', outcome: '', count: 3 },
      ]),
    ).toEqual([{ phrase: 'settings', count: 6 }])
  })

  it('counts a level of an item as a change of a task', () => {
    expect(dayParts([{ key: 'pass_on', operation: 'setTaskLevel', outcome: '', count: 4 }])).toEqual([
      { phrase: 'changed', count: 4 },
    ])
  })

  it('counts a park and a start as changes of tasks', () => {
    expect(
      dayParts([
        { key: 'tasks', operation: 'deferTask', outcome: '', count: 2 },
        { key: 'runs', operation: 'activateTask', outcome: '', count: 1 },
      ]),
    ).toEqual([{ phrase: 'changed', count: 3 }])
  })

  it('names the question each answer of an effect is for, and says decide yourself in words', () => {
    const line = (answer: object) =>
      effectAnswerLine(
        { question_id: 'q1', question_title: '', ...answer },
        'Decide yourself',
        'None of these',
      )
    expect(line({ question_title: 'Ship it?', selected: ['Yes'], answer: 'today' })).toBe(
      'Ship it?: Yes, today',
    )
    expect(line({ decide_yourself: true })).toBe('q1: Decide yourself')
    expect(line({ none_selected: true, answer: 'later' })).toBe('q1: None of these, later')
  })

  it('is read again on the events that change it, and no message event is left', () => {
    expect(queryKeysForEvent('orchestrator')).toEqual(
      expect.arrayContaining(['orchestrator-messages', 'orchestrator-turns', 'orchestrator-rules']),
    )
    expect(queryKeysForEvent('task')).toContain('orchestrator-messages')
    expect(queryKeysForEvent('message')).toEqual([])
  })
})

describe('the models', () => {
  it('are suggested for a provider with a known pair only', () => {
    expect(suggestedRuns({ provider: 'claude' })).toEqual({
      sort: { provider: 'claude', model: 'haiku' },
      decide: { provider: 'claude', model: 'opus' },
    })
    expect(suggestedRuns({ provider: 'codex' })).toBeNull()
    expect(suggestedRuns(null)).toBeNull()
  })
})

describe('the notes', () => {
  it('compares the text line by line', () => {
    expect(diffLines('a\nb\nc', 'a\nc\nd')).toEqual([
      { kind: 'same', text: 'a' },
      { kind: 'removed', text: 'b' },
      { kind: 'same', text: 'c' },
      { kind: 'added', text: 'd' },
    ])
    expect(diffLines('', 'a')).toEqual([{ kind: 'added', text: 'a' }])
  })

  it('names the open points that are new or changed', () => {
    const before = { text: '', open: [{ id: '1', text: 'x' }], closed: [] }
    const after = {
      text: '',
      open: [
        { id: '1', text: 'y' },
        { id: '2', text: 'z' },
      ],
      closed: [],
    }
    expect(notesChange(before, after)).toMatchObject({ added: ['2'], changed: ['1'] })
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
