// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { titleMaxLength } from './task-forms.ts'

// The rules of the conversation and its field. Components show the result and send the requests.

export const messageMaxLength = 100_000

/** The field takes a text when it holds something, fits and no send is on its way. */
export function canSend(text: string, busy: boolean): boolean {
  return !busy && text.trim() !== '' && text.length <= messageMaxLength
}

/** Ctrl+Enter or Cmd+Enter sends. */
export function isSendShortcut(event: { key: string; ctrlKey: boolean; metaKey: boolean }): boolean {
  return event.key === 'Enter' && (event.ctrlKey || event.metaKey)
}

/** With the orchestrator off the text becomes a task: its first line, cut, is the title. */
export function taskFromText(text: string): { title: string; description: string } {
  const description = text.trim()
  const first = (description.split('\n', 1)[0] ?? '').trim()
  return { title: [...first].slice(0, titleMaxLength).join(''), description }
}

export type ChatState =
  | { kind: 'off' }
  | { kind: 'sessionWorking'; since: string | null }
  | { kind: 'sessionWaiting' }
  | { kind: 'sessionNone'; since: string | null }
  | { kind: 'limit'; until: string }
  | { kind: 'working' }
  | { kind: 'failed'; turnId: string; detail: string }
  | { kind: 'waiting' }

/** How long after its last question a session outside counts as waiting, as the server counts it. */
export const sessionFreshMs = 2 * 60_000

/** What a session outside does at `now`: the clock of the page ends a wait that stopped asking. */
function sessionState(session: Schemas['Orchestrator']['session'], now: number): ChatState {
  const since = session?.since ?? null
  if (session?.state === 'working') return { kind: 'sessionWorking', since }
  if (session?.state === 'waiting' && (since === null || now - Date.parse(since) < sessionFreshMs))
    return { kind: 'sessionWaiting' }
  return { kind: 'sessionNone', since }
}

/** The one line that says what the orchestrator does now. */
export function chatState(orchestrator: Schemas['Orchestrator'], now = Date.now()): ChatState {
  if (orchestrator.mode === 'off') return { kind: 'off' }
  if (orchestrator.mode === 'external') return sessionState(orchestrator.session, now)
  if (orchestrator.daily_limit_reached_until)
    return { kind: 'limit', until: orchestrator.daily_limit_reached_until }
  if (orchestrator.turn_running) return { kind: 'working' }
  const failure = orchestrator.last_failure
  if (failure) return { kind: 'failed', turnId: failure.turn_id, detail: failure.detail }
  return { kind: 'waiting' }
}

/** The date of a moment in the time zone of the browser, as `YYYY-MM-DD`, which the server counts in too. */
export function localDate(value: string): string {
  const d = new Date(value)
  const two = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`
}

export interface ConversationDay {
  date: string
  /** Oldest first. */
  messages: Schemas['OrchestratorMessage'][]
  counts: Schemas['OrchestratorDay']['counts']
}

/**
 * The pages of the list, newest first, as days from the oldest to the newest. A day can be on two
 * pages: its counts are those of the whole day, and the newer page wins.
 */
export function conversationDays(
  pages: readonly Pick<Schemas['OrchestratorMessageList'], 'items' | 'days'>[],
): ConversationDay[] {
  const days = new Map<string, ConversationDay>()
  const day = (date: string) => {
    let found = days.get(date)
    if (!found) {
      found = { date, messages: [], counts: [] }
      days.set(date, found)
    }
    return found
  }
  const seen = new Set<string>()
  for (const page of pages) {
    for (const message of page.items) {
      if (seen.has(message.id)) continue
      seen.add(message.id)
      day(localDate(message.created_at)).messages.unshift(message)
    }
    for (const counted of page.days) {
      const target = day(counted.date)
      if (target.counts.length === 0) target.counts = counted.counts
    }
  }
  return [...days.values()].sort((a, b) => a.date.localeCompare(b.date))
}

export const dayPhrases = [
  'approved',
  'sentBack',
  'triaged',
  'answered',
  'created',
  'commented',
  'changed',
  'passedOn',
  'canceled',
  'held',
  'runs',
  'settings',
  'other',
] as const
export type DayPhrase = (typeof dayPhrases)[number]

function phraseOf(count: Schemas['OrchestratorDay']['counts'][number]): DayPhrase {
  switch (count.operation) {
    case 'respondToTask':
      if (count.key === 'answers') return 'answered'
      if (count.key === 'triage') return 'triaged'
      if (count.outcome === 'approve') return 'approved'
      if (count.outcome === 'reject') return 'sentBack'
      return 'answered'
    case 'createTask':
      return 'created'
    case 'createComment':
      return 'commented'
    case 'updateTask':
    case 'setTargetRelease':
    case 'setTaskLevel':
    case 'deferTask':
    case 'activateTask':
      return 'changed'
    case 'passOnTask':
      return 'passedOn'
    case 'cancelTask':
      return 'canceled'
    case 'holdTask':
    case 'endTaskHold':
      return 'held'
    case 'retryTask':
    case 'moveTask':
    case 'rebindTask':
    case 'startTaskAnyway':
    case 'stopRun':
      return 'runs'
    case 'updateProject':
    case 'setProjectPriorityGroup':
    case 'replaceRunner':
    case 'replaceWorkflow':
    case 'replaceBudgets':
      return 'settings'
    default:
      return 'other'
  }
}

/** What the line of a day counts: one entry per phrase, in a fixed order. */
export function dayParts(counts: ConversationDay['counts']): { phrase: DayPhrase; count: number }[] {
  const sums = new Map<DayPhrase, number>()
  for (const item of counts) sums.set(phraseOf(item), (sums.get(phraseOf(item)) ?? 0) + item.count)
  return dayPhrases.flatMap((phrase) => {
    const count = sums.get(phrase)
    return count ? [{ phrase, count }] : []
  })
}

/** The small and the strong model the settings suggest. A provider without a known pair gets none. */
export function suggestedRuns(
  defaultRun: Pick<Schemas['RunChoice'], 'provider'> | null | undefined,
): { sort: Schemas['RunChoice']; decide: Schemas['RunChoice'] } | null {
  if (defaultRun?.provider !== 'claude') return null
  return { sort: { provider: 'claude', model: 'haiku' }, decide: { provider: 'claude', model: 'opus' } }
}

type Notes = Schemas['OrchestratorNotes']

export interface NotesChange {
  /** The text line by line against the text before. */
  text: Schemas['WorkflowDiffLine'][]
  /** Open points that are new, or whose text changed. */
  added: string[]
  changed: string[]
}

/** A line diff by the longest common subsequence. The notes hold at most 6,000 bytes. */
export function diffLines(before: string, after: string): Schemas['WorkflowDiffLine'][] {
  const a = before === '' ? [] : before.split('\n')
  const b = after === '' ? [] : after.split('\n')
  const common = Array.from({ length: a.length + 1 }, () => new Array<number>(b.length + 1).fill(0))
  for (let i = a.length - 1; i >= 0; i--)
    for (let j = b.length - 1; j >= 0; j--)
      common[i]![j] =
        a[i] === b[j] ? common[i + 1]![j + 1]! + 1 : Math.max(common[i + 1]![j]!, common[i]![j + 1]!)
  const lines: Schemas['WorkflowDiffLine'][] = []
  let i = 0
  let j = 0
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) {
      lines.push({ kind: 'same', text: a[i]! })
      i++
      j++
    } else if (j < b.length && (i === a.length || common[i]![j + 1]! > common[i + 1]![j]!)) {
      lines.push({ kind: 'added', text: b[j++]! })
    } else {
      lines.push({ kind: 'removed', text: a[i++]! })
    }
  }
  return lines
}

export function notesChange(before: Notes | null, after: Notes): NotesChange {
  const old = new Map((before?.open ?? []).map((point) => [point.id, point.text]))
  return {
    text: diffLines(before?.text ?? '', after.text),
    added: after.open.filter((point) => !old.has(point.id)).map((point) => point.id),
    changed: after.open
      .filter((point) => old.has(point.id) && old.get(point.id) !== point.text)
      .map((point) => point.id),
  }
}

/**
 * One answer of an effect, as a person reads it before they pick: which question of the task it answers
 * (its title, else its ID) and what it says.
 */
export function effectAnswerLine(
  answer: Schemas['OrchestratorEffectAnswer'],
  decideYourself: string,
  noneOfThese: string,
): string {
  const said = [
    ...(answer.selected ?? []),
    answer.none_selected ? noneOfThese : '',
    answer.answer,
    answer.decide_yourself ? decideYourself : '',
  ]
  return `${answer.question_title || answer.question_id}: ${said.filter(Boolean).join(', ')}`
}
