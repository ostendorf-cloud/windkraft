// SPDX-License-Identifier: Elastic-2.0

// The part of the mock API for sessions, runs, recordings, the live terminal and web push. The terminal
// is a websocket: this file speaks just enough of the protocol for one client of the browser.
import { createHash } from 'node:crypto'
import type { IncomingMessage } from 'node:http'
import type { Duplex } from 'node:stream'
import type { components } from '@windkraft/api-client'
import { problem } from './mock-problem.ts'

type Schemas = components['schemas']

export interface Answer {
  status: number
  body?: unknown
  type?: string
  headers?: Record<string, string>
}

const id = (n: number) => `0192f0a0-0000-7000-8000-${String(n).padStart(12, '0')}`

const encoder = new TextEncoder()
const bytes = (text: string) => Buffer.from(encoder.encode(text))

/** The project of the mock API, and one that is in no list of projects, like an archived one. */
const shop = { id: id(10), name: 'shop-api' }
const retired = { id: id(11), name: 'shop-legacy' }

/** The ids the tests use. */
export const ids = {
  /** The session of task 1, with a failed run and a live run. */
  liveSession: id(600),
  failedRun: id(700),
  liveRun: id(701),
  /** The session of task 2, with a finished run. */
  doneSession: id(601),
  doneRun: id(702),
  /** A session with a recording that is gone, a run without output and a live run that refuses viewers. */
  troubleSession: id(602),
  expiredRun: id(703),
  emptyRun: id(704),
  limitRun: id(705),
  /** A session whose run is known to the page but not to the server when the page asks again. */
  ghostSession: id(605),
  ghostRun: id(708),
  /** A full-screen program on the alternate screen. */
  screenSession: id(603),
  screenRun: id(706),
  /** More lines than the terminal keeps. */
  longSession: id(604),
  longRun: id(707),
  vapidKey: 'BNbxGYNMhEIi9zrneh7mqV4oUanjLUK3m-mYZBc_i7bQ_a2UM2oHLzHKvEAHmGgnYNBsxO3b2KRD5V_nwbFhqEE',
}

/** A skill name of 200 characters without a break. */
export const longSkill = 'x'.repeat(200)

/** The recording of a finished run: colors, a long list and a wide line. */
function finishedOutput(): Buffer {
  const lines = [
    '\x1b[1mwindkraft agent\x1b[0m starting',
    '\x1b[32mgreen line\x1b[0m and \x1b[31mred line\x1b[0m',
  ]
  lines.push('wide: 漢字 and \u{1F600} end')
  for (let n = 1; n <= 400; n += 1) lines.push(`step ${n}: ${'x'.repeat(n % 7)} done`)
  lines.push('\x1b[7mfinished\x1b[0m')
  return bytes(`${lines.join('\r\n')}\r\n`)
}

/**
 * A full-screen redraw on the alternate screen: the screen is cleared, text goes to cursor positions, a
 * region is cleared again, and the last row is a status bar in inverse colors.
 */
export const screenOutput = Buffer.from(
  [
    '\x1b[?1049h\x1b[2J\x1b[H',
    '\x1b[1;1Hfull screen program',
    '\x1b[3;5Hcolumn five on row three',
    '\x1b[4;1Hthis whole row is cleared',
    '\x1b[4;1H\x1b[2K',
    '\x1b[5;10Hnine blanks before this',
    '\x1b[6;1Hold text here\x1b[6;5H\x1b[Knew',
    '\x1b[50;1H\x1b[7m status bar \x1b[0m',
    '\x1b[1;1H',
  ].join(''),
)

/** The rows the screen output leaves on a screen of 200 columns and 50 rows. */
export const screenRows: Record<number, string> = {
  1: 'full screen program',
  3: '    column five on row three',
  4: '',
  5: '         nine blanks before this',
  6: 'old new',
  50: ' status bar',
}

/** More lines than the scrollback holds. */
export const longLines = 10250
function longOutput(): Buffer {
  return bytes(Array.from({ length: longLines }, (_, n) => `line ${n + 1}`).join('\r\n') + '\r\n')
}

function frame(opcode: number, payload: Buffer): Buffer {
  const length = payload.length
  const head =
    length < 126
      ? Buffer.from([0x80 | opcode, length])
      : Buffer.from([0x80 | opcode, 126, (length >> 8) & 255, length & 255])
  return Buffer.concat([head, payload])
}

export function createSessions(seed: { cookieName: string }) {
  let liveOutput = Buffer.alloc(0)
  let runs: Record<string, Schemas['Run']> = {}
  let finished = finishedOutput()
  const long = longOutput()
  let sessionReads = 0
  let sockets: Duplex[] = []
  let pushKey: string | null = ids.vapidKey
  let subscriptions: Schemas['PushSubscriptionCreate'][] = []

  const sessionOfRun: Record<string, string> = {
    [ids.doneRun]: ids.doneSession,
    [ids.expiredRun]: ids.troubleSession,
    [ids.emptyRun]: ids.troubleSession,
    [ids.limitRun]: ids.troubleSession,
    [ids.ghostRun]: ids.ghostSession,
    [ids.screenRun]: ids.screenSession,
    [ids.longRun]: ids.longSession,
  }

  const run = (
    runId: string,
    attempt: number,
    state: Schemas['RunState'],
    size: number,
    extra: Partial<Schemas['Run']> = {},
  ) =>
    ({
      id: runId,
      session_id: sessionOfRun[runId] ?? ids.liveSession,
      attempt,
      state,
      cols: 200,
      rows: 50,
      recording_size: size,
      created_at: '2026-12-17T08:00:00Z',
      started_at: '2026-12-17T08:00:05Z',
      brief_bytes: null,
      plugins: null,
      skills: null,
      ...extra,
    }) satisfies Schemas['Run']

  function reset() {
    for (const socket of sockets) socket.destroy()
    sockets = []
    liveOutput = bytes('live run started\r\n')
    finished = finishedOutput()
    runs = {
      [ids.failedRun]: run(ids.failedRun, 1, 'failed', finished.length, {
        failure: 'exit_code',
        failure_detail: 'The agent stopped with an error.',
        exit_code: 2,
        ended_at: '2026-12-17T08:10:00Z',
        // A run with none of both.
        brief_bytes: 2048,
        plugins: [],
        skills: [],
      }),
      [ids.liveRun]: run(ids.liveRun, 2, 'running', liveOutput.length, {
        workflow_id: id(20),
        workflow_revision: 3,
        release: '0.9.0',
        rules_hash: 'a'.repeat(64),
      }),
      [ids.doneRun]: run(ids.doneRun, 1, 'succeeded', finished.length, {
        outcome: 'changes_requested',
        exit_code: 0,
        skills_repository_url: 'https://github.com/example/skills',
        skills_commit: '3f2a9c1d8e7b6a5f4c3d2e1f0a9b8c7d6e5f4a3b',
        ended_at: '2026-12-17T08:20:00Z',
        brief_bytes: 49152,
        plugins: [
          { id: 'conventions@example', version: '1.4.0' },
          { id: `${'p'.repeat(192)}@example`, version: '' },
        ],
        skills: ['commit', longSkill, 'conventions:go'],
      }),
      [ids.expiredRun]: run(ids.expiredRun, 1, 'succeeded', 1200, { ended_at: '2026-12-01T08:20:00Z' }),
      [ids.emptyRun]: run(ids.emptyRun, 2, 'failed', 0, {
        failure: 'no_result',
        ended_at: '2026-12-17T08:20:00Z',
      }),
      [ids.limitRun]: run(ids.limitRun, 3, 'running', 0),
      [ids.ghostRun]: run(ids.ghostRun, 1, 'running', 0),
      [ids.screenRun]: run(ids.screenRun, 1, 'succeeded', screenOutput.length, {
        ended_at: '2026-12-17T08:20:00Z',
      }),
      [ids.longRun]: run(ids.longRun, 1, 'succeeded', long.length, { ended_at: '2026-12-17T08:20:00Z' }),
    }
    sessionReads = 0
    pushKey = ids.vapidKey
    subscriptions = []
  }
  reset()

  const sessionOf = (sessionId: string): Schemas['Session'] | null => {
    const common = {
      runner_id: id(30),
      runner_name: 'workstation',
      account: 'personal',
      agent_type: 'claude',
      model: 'sonnet',
      thinking: '',
    } as const
    if (sessionId === ids.liveSession) {
      return {
        id: ids.liveSession,
        task_id: id(101),
        task_number: 1,
        task_title: 'Add cursor pagination',
        message_id: null,
        orchestrator_turn_id: null,
        usage_review_id: null,
        opinion_round_id: null,
        projects: [shop],
        step_key: 'implement',
        step_name: 'Implement',
        ...common,
        thinking: 'high',
        runs: [runs[ids.failedRun]!, runs[ids.liveRun]!],
        ended: false,
        created_at: '2026-12-17T08:00:00Z',
        updated_at: '2026-12-17T09:00:00Z',
      } satisfies Schemas['Session']
    }
    if (sessionId === ids.doneSession) {
      return {
        id: ids.doneSession,
        task_id: id(102),
        task_number: 2,
        task_title: 'Fix login redirect',
        message_id: null,
        orchestrator_turn_id: null,
        usage_review_id: null,
        opinion_round_id: null,
        projects: [retired],
        step_key: 'plan',
        step_name: 'Plan',
        ...common,
        runs: [runs[ids.doneRun]!],
        ended: true,
        created_at: '2026-12-17T07:00:00Z',
        updated_at: '2026-12-17T07:30:00Z',
      } satisfies Schemas['Session']
    }
    const others: Record<string, { number: number; title: string; runs: string[]; ended: boolean }> = {
      [ids.troubleSession]: {
        number: 3,
        title: 'Update the changelog',
        runs: [ids.expiredRun, ids.emptyRun, ids.limitRun],
        ended: false,
      },
      [ids.ghostSession]: { number: 3, title: 'A run that goes away', runs: [ids.ghostRun], ended: false },
      [ids.screenSession]: { number: 4, title: 'Full screen program', runs: [ids.screenRun], ended: true },
      [ids.longSession]: { number: 5, title: 'Very long output', runs: [ids.longRun], ended: true },
    }
    const other = others[sessionId]
    if (other) {
      return {
        id: sessionId,
        task_id: id(100 + other.number),
        task_number: other.number,
        task_title: other.title,
        message_id: null,
        orchestrator_turn_id: null,
        usage_review_id: null,
        opinion_round_id: null,
        projects: [shop],
        step_key: 'implement',
        step_name: 'Implement',
        ...common,
        runs: other.runs.map((runId) => runs[runId]!),
        ended: other.ended,
        created_at: '2026-12-17T06:00:00Z',
        updated_at: '2026-12-17T06:30:00Z',
      } satisfies Schemas['Session']
    }
    return null
  }
  const all = () => [ids.liveSession, ids.doneSession].map((sessionId) => sessionOf(sessionId)!)

  function route(method: string, path: string, url: URL, input: Record<string, unknown>): Answer | null {
    if (path === '/v1/sessions' && method === 'GET') {
      let items = all()
      if (url.searchParams.get('running') === 'true')
        items = items.filter((s) => s.runs.some((r) => r.state === 'running'))
      const task = url.searchParams.get('task_id')
      if (task) items = items.filter((s) => s.task_id === task)
      const runner = url.searchParams.get('runner_id')
      if (runner) items = items.filter((s) => s.runner_id === runner)
      const project = url.searchParams.get('project_id')
      if (project) items = items.filter((s) => s.projects.some((p) => p.id === project))
      return { status: 200, body: { items, next_cursor: null } satisfies Schemas['SessionList'] }
    }
    const session = /^\/v1\/sessions\/([^/]+)$/.exec(path)
    if (session) {
      const sessionId = session[1] ?? ''
      if (sessionId === ids.ghostSession) {
        // The first read has the run. Every later one finds it gone.
        sessionReads += 1
        if (sessionReads > 1) return problem(404, 'not_found')
      }
      const found = sessionOf(sessionId)
      return found ? { status: 200, body: found } : problem(404, 'not_found')
    }
    const stop = /^\/v1\/runs\/([^/]+)\/stop$/.exec(path)
    if (stop && method === 'POST') {
      const found = runs[stop[1] ?? '']
      if (!found) return problem(404, 'not_found')
      if (found.state !== 'running') return problem(409, 'invalid_state', 'The run is not running')
      found.state = 'stopped'
      found.ended_at = new Date().toISOString()
      for (const socket of sockets) socket.write(frame(0x1, Buffer.from('{"type":"end"}')))
      return { status: 200, body: found }
    }
    const recording = /^\/v1\/runs\/([^/]+)\/recording$/.exec(path)
    if (recording && method === 'GET') {
      const runId = recording[1] ?? ''
      const contents: Record<string, Buffer> = {
        [ids.liveRun]: liveOutput,
        [ids.screenRun]: screenOutput,
        [ids.longRun]: long,
        [ids.emptyRun]: Buffer.alloc(0),
      }
      if (!runs[runId] || runId === ids.expiredRun) return problem(404, 'not_found')
      const content = contents[runId] ?? finished
      const offset = Number(url.searchParams.get('offset') ?? 0)
      return {
        status: 200,
        type: 'application/octet-stream',
        // Like the real server: everything from the offset in one response.
        body: content.subarray(offset),
        headers: { 'X-Recording-Size': String(content.length) },
      }
    }

    // Web push
    if (path === '/v1/push/config' && method === 'GET') {
      return pushKey
        ? { status: 200, body: { public_key: pushKey } satisfies Schemas['PushConfig'] }
        : problem(404, 'not_found')
    }
    if (path === '/v1/push/subscriptions' && method === 'POST') {
      // The same endpoint twice is one subscription: the second call changes it.
      const created = input as unknown as Schemas['PushSubscriptionCreate']
      subscriptions = subscriptions.filter((item) => item.endpoint !== created.endpoint)
      subscriptions.push(created)
      return {
        status: 201,
        body: {
          id: id(800 + subscriptions.length),
          created_at: new Date().toISOString(),
        } satisfies Schemas['PushSubscription'],
      }
    }
    if (/^\/v1\/push\/subscriptions\/[^/]+$/.test(path) && method === 'DELETE') {
      subscriptions = []
      return { status: 204 }
    }
    return null
  }

  /** The paths for the tests. */
  function control(method: string, path: string, rest: string): Answer | null {
    if (method !== 'POST' && method !== 'GET') return null
    if (path === '/__mock/live/append') {
      const text = decodeURIComponent(rest)
      liveOutput = Buffer.concat([liveOutput, bytes(text)])
      runs[ids.liveRun]!.recording_size = liveOutput.length
      for (const socket of sockets) socket.write(frame(0x2, bytes(text)))
      return { status: 204 }
    }
    if (path === '/__mock/live/end') {
      runs[ids.liveRun]!.state = 'succeeded'
      runs[ids.liveRun]!.ended_at = new Date().toISOString()
      for (const socket of sockets) socket.write(frame(0x1, Buffer.from('{"type":"end"}')))
      return { status: 204 }
    }
    if (path === '/__mock/live/drop') {
      for (const socket of sockets) socket.destroy()
      sockets = []
      return { status: 204 }
    }
    if (path === '/__mock/live/sockets') return { status: 200, body: { open: sockets.length } }
    if (path === '/__mock/push/none') {
      pushKey = null
      return { status: 204 }
    }
    if (path === '/__mock/push/subscriptions') return { status: 200, body: subscriptions }
    return null
  }

  /** A websocket upgrade of the terminal. */
  function upgrade(request: IncomingMessage, socket: Duplex) {
    const url = new URL(request.url ?? '/', 'http://127.0.0.1')
    const match = /^\/v1\/runs\/([^/]+)\/terminal$/.exec(url.pathname)
    const signedIn = (request.headers.cookie ?? '').split(/;\s*/).includes(`${seed.cookieName}=1`)
    const key = request.headers['sec-websocket-key']
    if (!match || !signedIn || typeof key !== 'string') {
      socket.end('HTTP/1.1 401 Unauthorized\r\n\r\n')
      return
    }
    const runIdOf = match[1] ?? ''
    // The viewer limit is a 429, a run the server does not know a 404.
    if (runIdOf === ids.limitRun) {
      socket.end('HTTP/1.1 429 Too Many Requests\r\nContent-Length: 0\r\n\r\n')
      return
    }
    if (!runs[runIdOf] || runIdOf === ids.ghostRun) {
      socket.end('HTTP/1.1 404 Not Found\r\nContent-Length: 0\r\n\r\n')
      return
    }
    const accept = createHash('sha1').update(`${key}258EAFA5-E914-47DA-95CA-C5AB0DC85B11`).digest('base64')
    socket.write(
      `HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: ${accept}\r\n\r\n`,
    )
    const runId = match[1] ?? ''
    const offset = Number(url.searchParams.get('offset') ?? 0)
    const current = runs[runId]
    if (runId === ids.liveRun && current) {
      // The recording from the offset, then every new chunk. The tests add chunks and end the run.
      if (offset < liveOutput.length) socket.write(frame(0x2, liveOutput.subarray(offset)))
      if (current.state !== 'running') {
        socket.write(frame(0x1, Buffer.from('{"type":"end"}')))
        return
      }
      sockets.push(socket)
      socket.on('close', () => {
        sockets = sockets.filter((item) => item !== socket)
      })
      socket.on('error', () => undefined)
      // A close frame of the client ends the connection.
      socket.on('data', (chunk: Buffer) => {
        if (((chunk[0] ?? 0) & 0x0f) === 0x8) socket.end(frame(0x8, Buffer.alloc(0)))
      })
      return
    }
    socket.write(frame(0x1, Buffer.from('{"type":"end"}')))
  }

  return { reset, route, control, upgrade }
}
