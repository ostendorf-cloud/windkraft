// SPDX-License-Identifier: Elastic-2.0

import { backoffDelay } from './live-events'

// Brings the bytes of a run to the terminal. A finished run is read from its recording. A live run is
// read from the websocket of the contract, from the offset of the bytes that are already there. A drop
// of the connection opens it again with the current offset. The offset is the only truth: every byte
// is written once, in order.

export type FeedStatus = 'loading' | 'live' | 'reconnecting' | 'finished' | 'empty' | 'error'

/** What went wrong, for the text next to the terminal. */
export type FeedErrorCode = 'recording_expired' | 'run_not_found' | 'refused' | 'network' | 'unknown'

/** The failure of a read, with a code the view has a text for. */
export class FeedError extends Error {
  constructor(readonly code: FeedErrorCode) {
    super(code)
  }
}

export interface RecordingStream {
  /** The body of the response. It is read in chunks and never held whole. */
  stream: ReadableStream<Uint8Array> | null
  /** The bytes the server holds, from `X-Recording-Size`. A client reads until its offset reaches it. */
  size: number
}

/** After this many opens that fail before the first frame, the feed asks the server what is wrong. */
export const failedOpensBeforeAsking = 3

export interface SocketLike {
  binaryType: string
  onopen: (() => void) | null
  onmessage: ((event: { data: unknown }) => void) | null
  onclose: (() => void) | null
  onerror: (() => void) | null
  close: () => void
  /** Sends a text frame. A socket that cannot send is read only. */
  send?: (data: string) => void
}

export interface FeedOptions {
  /** Reads the recording from an offset. Throws a `FeedError` when the server refuses. */
  readRecording: (offset: number) => Promise<RecordingStream>
  /** Opens the websocket of a live run at an offset. */
  openSocket: (offset: number) => SocketLike
  /** Asks for the run. Used after a drop and after repeated failed opens. */
  runState: () => Promise<'running' | 'ended' | 'missing'>
  /** Receives the bytes, in order. */
  write: (bytes: Uint8Array) => void | Promise<void>
  onStatus: (status: FeedStatus, code?: FeedErrorCode) => void
  /** The server refused a frame of input, with its reason: `not_waiting`, `too_large` or `rate_limited`. */
  onInputRefused?: (reason: string) => void
  /** The bytes shown so far and the bytes the server holds. */
  onProgress?: (offset: number, size: number) => void
  baseDelayMs?: number
  maxDelayMs?: number
  setTimer?: (fn: () => void, ms: number) => unknown
  clearTimer?: (handle: unknown) => void
  random?: () => number
}

export interface Feed {
  /** The number of bytes written so far. */
  readonly offset: number
  start: (live: boolean) => Promise<void>
  /** Sends keys of a person to the run over the open connection. It returns false when there is none. */
  sendInput: (data: string) => boolean
  /** Closes the connection of a live run without ending the feed. The page goes to the cache or away. */
  suspend: () => void
  /** Opens the connection again from the offset, after `suspend`. */
  resume: () => void
  stop: () => void
}

export function createFeed(options: FeedOptions): Feed {
  const baseDelay = options.baseDelayMs ?? 1000
  const maxDelay = options.maxDelayMs ?? 15000
  const setTimer = options.setTimer ?? ((fn, ms) => setTimeout(fn, ms))
  const clearTimer = options.clearTimer ?? ((handle) => clearTimeout(handle as number))
  const random = options.random ?? Math.random

  let offset = 0
  let stopped = false
  let socket: SocketLike | null = null
  let retry: unknown = null
  let attempt = 0
  let failedOpens = 0
  let suspended = false
  let live = false
  let ended = false
  let size = 0
  let open = false
  let chain: Promise<void> = Promise.resolve()

  // Bytes go to the terminal one chunk after the other, also when frames arrive quickly.
  function push(bytes: Uint8Array) {
    offset += bytes.byteLength
    chain = chain.then(() => options.write(bytes))
  }

  /**
   * Reads the recording as a stream, chunk by chunk, until the offset reaches the size the server holds.
   * Every chunk is written before the next one is read, so the memory stays small.
   */
  async function readRest() {
    for (;;) {
      if (stopped) return
      const answer = await options.readRecording(offset)
      size = Math.max(size, answer.size)
      options.onProgress?.(offset, size)
      const before = offset
      if (answer.stream) {
        const reader = answer.stream.getReader()
        try {
          for (;;) {
            const { done, value } = await reader.read()
            if (done || stopped) break
            if (value.byteLength === 0) continue
            push(value)
            await chain
            options.onProgress?.(offset, size)
          }
        } finally {
          reader.releaseLock()
        }
      }
      if (offset >= size) return
      // The server held bytes but sent none: stop instead of asking again and again.
      if (offset === before) throw new Error('The recording did not grow')
    }
  }

  async function finishFromRecording() {
    try {
      await readRest()
      await chain
      if (stopped) return
      options.onStatus(offset === 0 ? 'empty' : 'finished')
    } catch (error) {
      if (!stopped) options.onStatus('error', error instanceof FeedError ? error.code : 'unknown')
    }
  }

  function connect() {
    retry = null
    if (stopped) return
    if (suspended) return
    const current = options.openSocket(offset)
    current.binaryType = 'arraybuffer'
    socket = current
    open = false
    let opened = false
    current.onopen = () => {
      opened = true
      open = true
      attempt = 0
      failedOpens = 0
      options.onStatus('live')
    }
    current.onmessage = (event) => {
      if (typeof event.data === 'string') {
        try {
          const frame = JSON.parse(event.data) as { type?: string; reason?: string }
          if (frame.type === 'input_refused') options.onInputRefused?.(String(frame.reason ?? ''))
          if (frame.type === 'end') {
            ended = true
            void chain.then(() => {
              if (!stopped) options.onStatus(offset === 0 ? 'empty' : 'finished')
            })
            current.close()
          }
        } catch {
          // A text frame that is no JSON says nothing the terminal needs.
        }
        return
      }
      if (event.data instanceof ArrayBuffer) push(new Uint8Array(event.data))
    }
    const dropped = () => {
      if (socket === current) {
        socket = null
        open = false
      }
      if (ended || stopped || suspended) return
      if (!opened) failedOpens += 1
      // A refused upgrade tells the browser nothing. After three failed opens the feed asks the server.
      const ask = failedOpens >= failedOpensBeforeAsking
      if (!ask) options.onStatus('reconnecting')
      void options
        .runState()
        .catch(() => 'unreachable' as const)
        .then((state) => {
          if (stopped || suspended) return
          // The question itself failed. After three failed opens that is a network problem, not a refusal.
          if (state === 'unreachable') {
            if (ask) {
              options.onStatus('error', 'network')
              return
            }
            state = 'running'
          }
          // The run ended while the connection was down: the recording has the rest.
          if (state === 'ended') return finishFromRecording()
          if (state === 'missing') {
            options.onStatus('error', 'run_not_found')
            return
          }
          if (ask) {
            options.onStatus('error', 'refused')
            return
          }
          const wait = backoffDelay(attempt, baseDelay, maxDelay, random())
          attempt += 1
          retry = setTimer(connect, wait)
        })
    }
    current.onclose = dropped
    current.onerror = () => {
      // An error is followed by a close. Closing here makes sure it happens.
      current.close()
    }
  }

  return {
    get offset() {
      return offset
    },
    async start(isLive) {
      live = isLive
      options.onStatus('loading')
      if (live) connect()
      else await finishFromRecording()
    },
    sendInput(data) {
      const current = socket
      if (!current || !open || !current.send || stopped || suspended) return false
      current.send(JSON.stringify({ type: 'input', data }))
      return true
    },
    suspend() {
      if (!live || ended || stopped) return
      suspended = true
      if (retry !== null) clearTimer(retry)
      retry = null
      const current = socket
      socket = null
      current?.close()
    },
    resume() {
      if (!live || ended || stopped || !suspended) return
      suspended = false
      attempt = 0
      options.onStatus('reconnecting')
      connect()
    },
    stop() {
      stopped = true
      if (retry !== null) clearTimer(retry)
      retry = null
      socket?.close()
      socket = null
    },
  }
}
