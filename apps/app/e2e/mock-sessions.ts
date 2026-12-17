// The part of the mock API for sessions, runs, recordings, the live terminal and web push. The terminal
// is a websocket: this file speaks just enough of the protocol for one client of the browser.
import { createHash } from 'node:crypto'
import type { IncomingMessage } from 'node:http'
import type { Duplex } from 'node:stream'
import type { components } from '@windkraft/api-client'

type Schemas = components['schemas']

export interface Answer {
  status: number
  body?: unknown
  type?: string
  headers?: Record<string, string>
}

const id = (n: number) => `0192f0a0-0000-7000-8000-${String(n).padStart(12, '0')}`

const problem = (status: number, code: Schemas['ErrorCode']): Answer => ({
  status,
  body: { type: 'about:blank', title: code, status, code } satisfies Schemas['Problem'],
})

const encoder = new TextEncoder()
const bytes = (text: string) => Buffer.from(encoder.encode(text))

/** The ids the tests use. */
export const ids = {
  /** The session of task 1, with a failed run and a live run. */
  liveSession: id(600),
  failedRun: id(700),
  liveRun: id(701),
  /** The session of task 2, with a finished run. */
  doneSession: id(601),
  doneRun: id(702),
  vapidKey: 'BNbxGYNMhEIi9zrneh7mqV4oUanjLUK3m-mYZBc_i7bQ_a2UM2oHLzHKvEAHmGgnYNBsxO3b2KRD5V_nwbFhqEE',
}

/** The recording of a finished run: colours, a long list and a wide line. */
function finishedOutput(): Buffer {
  const lines = [
    '\x1b[1mwindkraft agent\x1b[0m starting',
    '\x1b[32mgreen line\x1b[0m and \x1b[31mred line\x1b[0m',
  ]
  for (let n = 1; n <= 400; n += 1) lines.push(`step ${n}: ${'x'.repeat(n % 7)} done`)
  lines.push('\x1b[7mfinished\x1b[0m')
  return bytes(`${lines.join('\r\n')}\r\n`)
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
  let sockets: Duplex[] = []
  let pushKey: string | null = ids.vapidKey
  let subscriptions: Schemas['PushSubscriptionCreate'][] = []

  const run = (
    runId: string,
    attempt: number,
    state: Schemas['RunState'],
    size: number,
    extra: Partial<Schemas['Run']> = {},
  ) =>
    ({
      id: runId,
      session_id: runId === ids.doneRun ? ids.doneSession : ids.liveSession,
      attempt,
      state,
      cols: 80,
      rows: 24,
      recording_size: size,
      created_at: '2026-12-17T08:00:00Z',
      started_at: '2026-12-17T08:00:05Z',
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
      }),
      [ids.liveRun]: run(ids.liveRun, 2, 'running', liveOutput.length),
      [ids.doneRun]: run(ids.doneRun, 1, 'succeeded', finished.length, {
        outcome: 'changes_requested',
        exit_code: 0,
        ended_at: '2026-12-17T08:20:00Z',
      }),
    }
    pushKey = ids.vapidKey
    subscriptions = []
  }
  reset()

  const sessionOf = (sessionId: string): Schemas['Session'] | null => {
    const common = {
      runner_id: id(30),
      agent_profile: 'claude-sonnet',
      agent_type: 'claude',
      model: 'sonnet',
    } as const
    if (sessionId === ids.liveSession) {
      return {
        id: ids.liveSession,
        task_id: id(101),
        task_number: 1,
        task_title: 'Add cursor pagination',
        step_key: 'implement',
        step_name: 'Implement',
        ...common,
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
        step_key: 'plan',
        step_name: 'Plan',
        ...common,
        runs: [runs[ids.doneRun]!],
        ended: true,
        created_at: '2026-12-17T07:00:00Z',
        updated_at: '2026-12-17T07:30:00Z',
      } satisfies Schemas['Session']
    }
    return null
  }
  const all = () => [sessionOf(ids.liveSession)!, sessionOf(ids.doneSession)!]

  function route(method: string, path: string, url: URL, input: Record<string, unknown>): Answer | null {
    if (path === '/api/v1/sessions' && method === 'GET') {
      let items = all()
      if (url.searchParams.get('running') === 'true')
        items = items.filter((s) => s.runs.some((r) => r.state === 'running'))
      const task = url.searchParams.get('task_id')
      if (task) items = items.filter((s) => s.task_id === task)
      const runner = url.searchParams.get('runner_id')
      if (runner) items = items.filter((s) => s.runner_id === runner)
      return { status: 200, body: { items, next_cursor: null } satisfies Schemas['SessionList'] }
    }
    const session = /^\/api\/v1\/sessions\/([^/]+)$/.exec(path)
    if (session) {
      const found = sessionOf(session[1] ?? '')
      return found ? { status: 200, body: found } : problem(404, 'not_found')
    }
    const stop = /^\/api\/v1\/runs\/([^/]+)\/stop$/.exec(path)
    if (stop && method === 'POST') {
      const found = runs[stop[1] ?? '']
      if (!found) return problem(404, 'not_found')
      if (found.state !== 'running') return problem(409, 'invalid_state')
      found.state = 'stopped'
      found.ended_at = new Date().toISOString()
      for (const socket of sockets) socket.write(frame(0x1, Buffer.from('{"type":"end"}')))
      return { status: 200, body: found }
    }
    const recording = /^\/api\/v1\/runs\/([^/]+)\/recording$/.exec(path)
    if (recording && method === 'GET') {
      const runId = recording[1] ?? ''
      const content = runId === ids.liveRun ? liveOutput : runs[runId] ? finished : null
      if (!content) return problem(404, 'not_found')
      const offset = Number(url.searchParams.get('offset') ?? 0)
      return {
        status: 200,
        type: 'application/octet-stream',
        // The mock answers at most 4 KiB per call, so that the client has to read in several steps.
        body: content.subarray(offset, offset + 4096),
        headers: { 'X-Recording-Size': String(content.length) },
      }
    }

    // Web push
    if (path === '/api/v1/push/config' && method === 'GET') {
      return pushKey
        ? { status: 200, body: { public_key: pushKey } satisfies Schemas['PushConfig'] }
        : problem(404, 'not_found')
    }
    if (path === '/api/v1/push/subscriptions' && method === 'POST') {
      subscriptions.push(input as unknown as Schemas['PushSubscriptionCreate'])
      return {
        status: 201,
        body: {
          id: id(800 + subscriptions.length),
          created_at: new Date().toISOString(),
        } satisfies Schemas['PushSubscription'],
      }
    }
    if (/^\/api\/v1\/push\/subscriptions\/[^/]+$/.test(path) && method === 'DELETE') {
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
    const match = /^\/api\/v1\/runs\/([^/]+)\/terminal$/.exec(url.pathname)
    const signedIn = (request.headers.cookie ?? '').split(/;\s*/).includes(`${seed.cookieName}=1`)
    const key = request.headers['sec-websocket-key']
    if (!match || !signedIn || typeof key !== 'string') {
      socket.end('HTTP/1.1 401 Unauthorized\r\n\r\n')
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
