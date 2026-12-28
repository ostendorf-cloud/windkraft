// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it, vi } from 'vitest'
import {
  backoffDelay,
  createEventStream,
  eventNames,
  queryKeysForEvent,
  queryKeysForEvents,
  type EventSourceLike,
} from '../app/utils/live-events'

class FakeSource implements EventSourceLike {
  onopen: ((event: Event) => void) | null = null
  onerror: ((event: Event) => void) | null = null
  closed = false
  listeners = new Map<string, (event: MessageEvent) => void>()
  addEventListener(type: string, listener: (event: MessageEvent) => void) {
    this.listeners.set(type, listener)
  }
  close() {
    this.closed = true
  }
  open() {
    this.onopen?.(new Event('open'))
  }
  fail() {
    this.onerror?.(new Event('error'))
  }
  emit(name: string) {
    this.listeners.get(name)?.(new MessageEvent(name, { data: '{}' }))
  }
}

interface Timer {
  fn: () => void
  ms: number
  cleared: boolean
}

function setup() {
  const sources: FakeSource[] = []
  const timers: Timer[] = []
  const onEvents = vi.fn()
  const onConnect = vi.fn()
  const onTrouble = vi.fn()
  const stream = createEventStream({
    url: 'https://api.example.com/v1/events',
    open: () => {
      const source = new FakeSource()
      sources.push(source)
      return source
    },
    onEvents,
    onConnect,
    onTrouble,
    setTimer: (fn, ms) => {
      const timer = { fn, ms, cleared: false }
      timers.push(timer)
      return timer
    },
    clearTimer: (handle) => {
      ;(handle as Timer).cleared = true
    },
    random: () => 0,
  })
  /** The timers that are still waiting, with the given wait. */
  const waiting = (ms: number) => timers.filter((timer) => timer.ms === ms && !timer.cleared)
  return { stream, sources, timers, waiting, onEvents, onConnect, onTrouble }
}

describe('queryKeysForEvent', () => {
  it('reads the decisions again when the index of a repository changes', () => {
    expect(queryKeysForEvent('project')).toContain('decisions')
  })

  it('reads the runners again when work ends, and the open task when a runner changes', () => {
    expect(queryKeysForEvent('run')).toContain('runners')
    expect(queryKeysForEvent('task')).toContain('runners')
    expect(queryKeysForEvent('runner')).toContain('task')
  })

  it('reads the scheduler again for a task: a check starts and ends without a run event', () => {
    expect(queryKeysForEvent('task')).toContain('scheduler')
  })

  it('refreshes an early quota reset in settings, providers and run blockers', () => {
    expect(queryKeysForEvent('scheduler')).toContain('scheduler')
    expect(queryKeysForEvent('runner')).toEqual(expect.arrayContaining(['provider-accounts', 'run-blockers']))
  })

  it('names the query roots of every event', () => {
    // `resync` means everything and names no family.
    for (const name of eventNames.filter((item) => item !== 'resync')) {
      expect(queryKeysForEvent(name).length).toBeGreaterThan(0)
    }
    expect(queryKeysForEvent('task')).toContain('tasks')
    expect(queryKeysForEvent('orchestrator')).toContain('inbox')
    expect(queryKeysForEvent('runner')).toEqual([
      'runners',
      'hosts',
      'provider-accounts',
      'run-blockers',
      'task',
    ])
  })

  it('lets a run change the inbox and the board too', () => {
    expect(queryKeysForEvent('run')).toEqual(expect.arrayContaining(['inbox', 'board', 'sessions', 'tasks']))
    // A run that ended changes the usage, the budgets and the scheduler that the overview shows.
    expect(queryKeysForEvent('run')).toEqual(expect.arrayContaining(['usage', 'budgets', 'scheduler']))
  })

  it('ignores an unknown event', () => {
    expect(queryKeysForEvent('from_the_future')).toEqual([])
  })

  it('names each root once for several events', () => {
    const roots = queryKeysForEvents(['task', 'inbox', 'run'])
    expect(new Set(roots).size).toBe(roots.length)
    expect(roots).toContain('inbox')
  })
})

describe('backoffDelay', () => {
  it('grows and stops at the maximum', () => {
    expect(backoffDelay(0, 1000, 30000, 1)).toBe(1000)
    expect(backoffDelay(3, 1000, 30000, 1)).toBe(8000)
    expect(backoffDelay(10, 1000, 30000, 1)).toBe(30000)
    expect(backoffDelay(10, 1000, 30000, 0)).toBe(15000)
  })
})

describe('createEventStream', () => {
  it('collects the events of a short window and passes them on once', () => {
    const { stream, sources, waiting, onEvents } = setup()
    stream.start()
    sources[0]?.open()
    sources[0]?.emit('task')
    sources[0]?.emit('task')
    sources[0]?.emit('runner')
    expect(onEvents).not.toHaveBeenCalled()
    expect(waiting(200)).toHaveLength(1)
    waiting(200)[0]?.fn()
    expect(onEvents).toHaveBeenCalledTimes(1)
    expect(onEvents.mock.calls[0]?.[0].sort()).toEqual(['runner', 'task'])
  })

  it('reads everything again when the first connection opens', () => {
    const { stream, sources, onConnect } = setup()
    stream.start()
    expect(onConnect).not.toHaveBeenCalled()
    sources[0]?.open()
    expect(onConnect).toHaveBeenCalledTimes(1)
  })

  it('reconnects with a growing wait and reads everything again afterwards', () => {
    const { stream, sources, timers, onConnect } = setup()
    stream.start()
    sources[0]?.open()

    sources[0]?.fail()
    expect(sources[0]?.closed).toBe(true)
    const retries = () => timers.filter((t) => t.ms !== 30000 && t.ms !== 200).map((t) => t.ms)
    expect(retries()).toEqual([500])

    timers.find((t) => t.ms === 500)?.fn()
    expect(sources).toHaveLength(2)
    sources[1]?.fail()
    expect(retries()).toEqual([500, 1000])

    timers.find((t) => t.ms === 1000)?.fn()
    sources[2]?.open()
    expect(onConnect).toHaveBeenCalledTimes(2)
  })

  it('keeps the long wait when a connection drops right after it opened', () => {
    const { stream, sources, timers } = setup()
    stream.start()
    sources[0]?.open()
    sources[0]?.fail()
    timers.find((t) => t.ms === 500)?.fn()
    sources[1]?.open()
    sources[1]?.fail()
    // The second drop comes before the connection was stable: the wait doubles.
    expect(timers.filter((t) => t.ms === 1000)).toHaveLength(1)
  })

  it('starts with a small wait again after a connection stayed up', () => {
    const { stream, sources, timers, waiting } = setup()
    stream.start()
    sources[0]?.open()
    sources[0]?.fail()
    timers.find((t) => t.ms === 500)?.fn()
    sources[1]?.open()
    waiting(30000)[0]?.fn()
    sources[1]?.fail()
    expect(timers.filter((t) => t.ms === 500)).toHaveLength(2)
  })

  it('reads everything again when the first open follows a failure', () => {
    const { stream, sources, timers, onConnect } = setup()
    stream.start()
    sources[0]?.fail()
    timers.find((t) => t.ms === 500)?.fn()
    sources[1]?.open()
    expect(onConnect).toHaveBeenCalledTimes(1)
  })

  it('reports trouble after three failed connects in a row, once', () => {
    const { stream, sources, timers, onTrouble } = setup()
    stream.start()
    for (let index = 0; index < 4; index += 1) {
      sources[index]?.fail()
      timers
        .filter((t) => !t.cleared && t.ms !== 30000 && t.ms !== 200)
        .at(-1)
        ?.fn()
      if (index === 1) expect(onTrouble).not.toHaveBeenCalled()
    }
    expect(onTrouble).toHaveBeenCalledTimes(1)
  })

  it('does not report trouble when a connection opens in between', () => {
    const { stream, sources, timers, onTrouble } = setup()
    stream.start()
    sources[0]?.fail()
    timers.find((t) => t.ms === 500)?.fn()
    sources[1]?.fail()
    timers.find((t) => t.ms === 1000)?.fn()
    sources[2]?.open()
    sources[2]?.fail()
    expect(onTrouble).not.toHaveBeenCalled()
  })

  it('stops for good', () => {
    const { stream, sources, timers } = setup()
    stream.start()
    sources[0]?.emit('task')
    sources[0]?.fail()
    stream.stop()
    expect(timers.every((timer) => timer.cleared)).toBe(true)
    expect(sources).toHaveLength(1)
  })
})

describe('the sessions name their projects', () => {
  it('reads them again on the event project', () => {
    expect(queryKeysForEvent('project')).toEqual(expect.arrayContaining(['sessions', 'session']))
  })
})

describe('a saved workflow', () => {
  it('reloads an open task, which may follow the newest revision', () => {
    expect(queryKeysForEvent('workflow')).toEqual(
      expect.arrayContaining(['workflows', 'tasks', 'task', 'board']),
    )
  })
})
