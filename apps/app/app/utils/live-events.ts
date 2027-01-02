// SPDX-License-Identifier: Elastic-2.0

import { eventNames } from '@windkraft/api-client'

export { eventNames }
export type EventName = (typeof eventNames)[number]

/**
 * The root of every query key the app uses. A key starts with one of these
 * names, so an event invalidates a whole family of queries by prefix.
 */
const keysByEvent: Record<EventName, readonly string[]> = {
  // A check starts and ends with a task event and no run event, and the scheduler counts it.
  // A run or a check that ends changes the work a paused runner has left.
  task: [
    'tasks',
    'task',
    'inbox',
    'board',
    'releases',
    'scheduler',
    'activity-today',
    // Whether an action of the orchestrator can be taken back follows the state of its task.
    'orchestrator-log',
    'orchestrator-messages',
    'runners',
  ],
  comment: ['task'],
  session: ['sessions', 'session'],
  run: [
    'sessions',
    'session',
    'task',
    'tasks',
    'inbox',
    'board',
    'releases',
    'usage',
    // A review shows what its own runs used.
    'usage-reviews',
    'runs',
    'budgets',
    'scheduler',
    'provider-accounts',
    'activity-today',
    'runners',
    // The cost and tokens of a turn are those of its run.
    'orchestrator-turns',
  ],
  // A pause and a resume change what a task waits for.
  runner: ['runners', 'hosts', 'provider-accounts', 'run-blockers', 'task'],
  host: ['hosts'],
  scheduler: ['scheduler'],
  inbox: ['inbox'],
  workflow: ['workflows', 'tasks', 'task', 'board'],
  // Publishing a release changes tasks and says so with one project event.
  project: [
    'projects',
    'board',
    'releases',
    'releases-today',
    'tasks',
    'task',
    'inbox',
    'sessions',
    'session',
    'decisions',
  ],
  incoming: ['incoming'],
  usage_review: ['usage-reviews'],
  orchestrator: [
    'orchestrator',
    'orchestrator-log',
    'orchestrator-messages',
    'orchestrator-turns',
    'orchestrator-rules',
    'inbox',
  ],
  // Not a family of queries: it means "everything". See `needsResync`.
  resync: [],
}

/** The query key roots an event invalidates. An unknown event invalidates nothing. */
export function queryKeysForEvent(name: string): readonly string[] {
  return (keysByEvent as Record<string, readonly string[] | undefined>)[name] ?? []
}

/** The server tells the client that it lost events: everything is read again, as when the stream opens. */
export function needsResync(names: Iterable<string>): boolean {
  for (const name of names) if (name === 'resync') return true
  return false
}

/** The query key roots of several events, each once. */
export function queryKeysForEvents(names: Iterable<string>): string[] {
  const roots = new Set<string>()
  for (const name of names) for (const root of queryKeysForEvent(name)) roots.add(root)
  return [...roots]
}

export interface EventSourceLike {
  addEventListener: (type: string, listener: (event: MessageEvent) => void) => void
  close: () => void
  onopen: ((event: Event) => void) | null
  onerror: ((event: Event) => void) | null
}

export interface EventStreamOptions {
  url: string
  /** Creates the connection. The app passes `new EventSource(url, { withCredentials: true })`. */
  open: (url: string) => EventSourceLike
  /** Called with the names of the events of one batch, each once. */
  onEvents: (names: string[]) => void
  /**
   * Called each time the stream opens, the first time included. The client reads everything
   * again: there is no replay, and a change can come between a first read and the open.
   */
  onConnect: () => void
  /** Called when `troubleAfter` connects in a row failed. */
  onTrouble?: () => void
  /** First wait in milliseconds. It doubles up to `maxDelayMs`. */
  baseDelayMs?: number
  maxDelayMs?: number
  /** A connection counts as stable after this long. Only then the wait starts small again. */
  stableAfterMs?: number
  /** Events of this window are passed on together. */
  batchMs?: number
  /** Failed connects in a row before `onTrouble`. */
  troubleAfter?: number
  setTimer?: (fn: () => void, ms: number) => unknown
  clearTimer?: (handle: unknown) => void
  /** Returns a number from 0 to 1, for jitter. */
  random?: () => number
}

export interface EventStream {
  start: () => void
  stop: () => void
}

/** The wait before attempt number `attempt` (starting at 0): exponential, capped, with jitter. */
export function backoffDelay(attempt: number, base: number, max: number, random: number): number {
  const capped = Math.min(max, base * 2 ** attempt)
  return Math.round(capped / 2 + (capped / 2) * random)
}

/**
 * An event stream that reconnects with backoff. The browser would reconnect by
 * itself, but without a pause that grows and without a signal to the app.
 */
export function createEventStream(options: EventStreamOptions): EventStream {
  const baseDelay = options.baseDelayMs ?? 1000
  const maxDelay = options.maxDelayMs ?? 30000
  const stableAfter = options.stableAfterMs ?? 30000
  const batchMs = options.batchMs ?? 200
  const troubleAfter = options.troubleAfter ?? 3
  const setTimer = options.setTimer ?? ((fn, ms) => setTimeout(fn, ms))
  const clearTimer = options.clearTimer ?? ((handle) => clearTimeout(handle as number))
  const random = options.random ?? Math.random

  let source: EventSourceLike | null = null
  let retryTimer: unknown = null
  let stableTimer: unknown = null
  let batchTimer: unknown = null
  let pending = new Set<string>()
  let attempt = 0
  let failures = 0
  let running = false

  function clear(handle: unknown) {
    if (handle !== null) clearTimer(handle)
  }

  function flush() {
    batchTimer = null
    const names = [...pending]
    pending = new Set()
    if (names.length > 0) options.onEvents(names)
  }

  function connect() {
    retryTimer = null
    const current = options.open(options.url)
    source = current
    for (const name of eventNames) {
      current.addEventListener(name, () => {
        pending.add(name)
        batchTimer ??= setTimer(flush, batchMs)
      })
    }
    current.onopen = () => {
      failures = 0
      // The wait starts small again only when the connection stays up.
      clear(stableTimer)
      stableTimer = setTimer(() => {
        stableTimer = null
        attempt = 0
      }, stableAfter)
      options.onConnect()
    }
    current.onerror = () => {
      current.close()
      if (source === current) source = null
      clear(stableTimer)
      stableTimer = null
      if (!running) return
      failures += 1
      const wait = backoffDelay(attempt, baseDelay, maxDelay, random())
      attempt += 1
      retryTimer = setTimer(connect, wait)
      if (failures === troubleAfter) options.onTrouble?.()
    }
  }

  return {
    start() {
      if (running) return
      running = true
      connect()
    },
    stop() {
      running = false
      clear(retryTimer)
      clear(stableTimer)
      clear(batchTimer)
      retryTimer = stableTimer = batchTimer = null
      pending = new Set()
      source?.close()
      source = null
    },
  }
}
