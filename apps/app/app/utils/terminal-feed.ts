import { backoffDelay } from './live-events'

// Brings the bytes of a run to the terminal. A finished run is read from its recording. A live run is
// read from the websocket of the contract, from the offset of the bytes that are already there. A drop
// of the connection opens it again with the current offset. The offset is the only truth: every byte
// is written once, in order.

export type FeedStatus = 'loading' | 'live' | 'reconnecting' | 'finished' | 'error'

export interface RecordingChunk {
  bytes: Uint8Array
  /** The bytes the server holds, from `X-Recording-Size`. A client reads until its offset reaches it. */
  size: number
}

export interface SocketLike {
  binaryType: string
  onopen: (() => void) | null
  onmessage: ((event: { data: unknown }) => void) | null
  onclose: (() => void) | null
  onerror: (() => void) | null
  close: () => void
}

export interface FeedOptions {
  /** Reads the recording from an offset. */
  readRecording: (offset: number) => Promise<RecordingChunk>
  /** Opens the websocket of a live run at an offset. */
  openSocket: (offset: number) => SocketLike
  /** Tells whether the run still runs. Asked after a drop. */
  isRunning: () => Promise<boolean>
  /** Receives the bytes, in order. */
  write: (bytes: Uint8Array) => void | Promise<void>
  onStatus: (status: FeedStatus) => void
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
  let chain: Promise<void> = Promise.resolve()

  // Bytes go to the terminal one chunk after the other, also when frames arrive quickly.
  function push(bytes: Uint8Array) {
    offset += bytes.byteLength
    chain = chain.then(() => options.write(bytes))
  }

  /** Reads the recording until the offset reaches the size the server holds. */
  async function readRest() {
    for (;;) {
      if (stopped) return
      const chunk = await options.readRecording(offset)
      if (chunk.bytes.byteLength > 0) push(chunk.bytes)
      if (offset >= chunk.size) return
      // The server held bytes but sent none: stop instead of asking again and again.
      if (chunk.bytes.byteLength === 0) throw new Error('The recording did not grow')
    }
  }

  async function finishFromRecording() {
    try {
      await readRest()
      await chain
      if (!stopped) options.onStatus('finished')
    } catch {
      if (!stopped) options.onStatus('error')
    }
  }

  function connect() {
    retry = null
    if (stopped) return
    const current = options.openSocket(offset)
    current.binaryType = 'arraybuffer'
    socket = current
    let ended = false
    current.onopen = () => {
      attempt = 0
      options.onStatus('live')
    }
    current.onmessage = (event) => {
      if (typeof event.data === 'string') {
        try {
          if ((JSON.parse(event.data) as { type?: string }).type === 'end') {
            ended = true
            void chain.then(() => {
              if (!stopped) options.onStatus('finished')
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
      if (socket === current) socket = null
      if (ended || stopped) return
      options.onStatus('reconnecting')
      void options
        .isRunning()
        .catch(() => true)
        .then((running) => {
          if (stopped) return
          // The run ended while the connection was down: the recording has the rest.
          if (!running) return finishFromRecording()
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
    async start(live) {
      options.onStatus('loading')
      if (live) connect()
      else await finishFromRecording()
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
