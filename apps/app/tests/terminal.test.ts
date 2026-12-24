// SPDX-License-Identifier: Elastic-2.0

import { describe, expect, it, vi } from 'vitest'
import { TerminalScreen, paletteColor, rgbColor } from '../app/utils/terminal-screen'
import {
  createFeed,
  FeedError,
  type FeedErrorCode,
  type FeedStatus,
  type RecordingStream,
  type SocketLike,
} from '../app/utils/terminal-feed'

const bytes = (text: string) => new TextEncoder().encode(text)

describe('TerminalScreen', () => {
  it('turns the bytes of a recording into lines', async () => {
    const screen = new TerminalScreen(20, 5)
    await screen.write(bytes('first\r\nsecond\r\n'))
    expect(screen.text()).toBe('first\nsecond')
    screen.dispose()
  })

  it('colors a span with the tokens for the first sixteen colors', async () => {
    const screen = new TerminalScreen(20, 5)
    await screen.write(bytes('plain \x1b[31mred\x1b[0m \x1b[1;92mbright\x1b[0m'))
    const spans = screen.line(0)
    expect(spans.map((span) => span.text)).toEqual(['plain ', 'red', ' ', 'bright'])
    expect(spans[1]?.fg).toBe('var(--terminal-1)')
    expect(spans[3]).toMatchObject({ fg: 'var(--terminal-10)', bold: true })
    expect(spans[0]?.fg).toBeNull()
    screen.dispose()
  })

  it('reads 256 colors and true colors', async () => {
    const screen = new TerminalScreen(20, 5)
    await screen.write(bytes('\x1b[38;5;196ma\x1b[38;2;10;20;30mb\x1b[48;5;232mc'))
    const spans = screen.line(0)
    expect(spans[0]?.fg).toBe('rgb(255, 0, 0)')
    expect(spans[1]?.fg).toBe('rgb(10, 20, 30)')
    expect(spans[2]?.bg).toBe('rgb(8, 8, 8)')
    screen.dispose()
  })

  it('swaps the colors of an inverse span and keeps the attributes', async () => {
    const screen = new TerminalScreen(20, 5)
    await screen.write(bytes('\x1b[7mx\x1b[0m\x1b[3;4;9my'))
    const [inverse, styled] = screen.line(0)
    expect(inverse).toMatchObject({ fg: 'var(--terminal-background)', bg: 'var(--terminal-foreground)' })
    expect(styled).toMatchObject({ italic: true, underline: true, strike: true })
    screen.dispose()
  })

  it('keeps the scrollback beyond the screen', async () => {
    const screen = new TerminalScreen(10, 3, 100)
    await screen.write(bytes(Array.from({ length: 20 }, (_, n) => `line ${n}`).join('\r\n')))
    expect(screen.lineCount).toBeGreaterThanOrEqual(20)
    expect(
      screen
        .line(0)
        .map((span) => span.text)
        .join(''),
    ).toBe('line 0')
    expect(
      screen
        .line(19)
        .map((span) => span.text)
        .join(''),
    ).toBe('line 19')
    screen.dispose()
  })

  it('does not draw empty space at the end of a line', async () => {
    const screen = new TerminalScreen(20, 3)
    await screen.write(bytes('text   '))
    expect(
      screen
        .line(0)
        .map((span) => span.text)
        .join(''),
    ).toBe('text')
    screen.dispose()
  })

  it('has the colors of the palette', () => {
    expect(paletteColor(3)).toBe('var(--terminal-3)')
    expect(paletteColor(16)).toBe('rgb(0, 0, 0)')
    expect(paletteColor(231)).toBe('rgb(255, 255, 255)')
    expect(paletteColor(244)).toBe('rgb(128, 128, 128)')
    expect(rgbColor(0x0a141e)).toBe('rgb(10, 20, 30)')
  })
})

describe('TerminalScreen, colors of a colored cell', () => {
  const spanOf = async (input: string) => {
    const screen = new TerminalScreen(20, 5)
    await screen.write(bytes(input))
    const [span] = screen.line(0)
    screen.dispose()
    return span
  }

  it('keeps a pair that reads well', async () => {
    expect(await spanOf('\x1b[32;48;5;236mx')).toMatchObject({
      fg: 'var(--terminal-2)',
      bg: 'rgb(48, 48, 48)',
    })
  })

  it('draws a pair that is too close in white or black instead', async () => {
    // Black (gray in this palette) on white: both are light, so the text turns dark.
    expect(await spanOf('\x1b[30;47mx')).toMatchObject({
      fg: 'var(--terminal-ink-dark)',
      bg: 'var(--terminal-7)',
    })
    // The default text on a bright cell.
    expect(await spanOf('\x1b[107mx')).toMatchObject({ fg: 'var(--terminal-ink-dark)' })
    // Yellow on white.
    expect(await spanOf('\x1b[33;47mx')).toMatchObject({ fg: 'var(--terminal-ink-dark)' })
  })

  it('does the same for 256 colors and true colors', async () => {
    expect((await spanOf('\x1b[48;5;231mx'))?.fg).toBe('var(--terminal-ink-dark)')
    expect((await spanOf('\x1b[48;2;255;255;0mx'))?.fg).toBe('var(--terminal-ink-dark)')
    expect((await spanOf('\x1b[48;2;0;0;128mx'))?.fg).toBeNull()
  })

  it('looks at dim text with the color it really has', async () => {
    expect((await spanOf('\x1b[2;38;2;120;120;120;48;2;60;60;60mx'))?.fg).not.toBeNull()
  })
})

describe('TerminalScreen, wide characters, slices and lost lines', () => {
  it('marks a wide character, which takes two columns', async () => {
    const screen = new TerminalScreen(20, 3)
    await screen.write(bytes('a漢b'))
    const spans = screen.line(0)
    expect(spans.map((span) => [span.text, span.wide])).toEqual([
      ['a', false],
      ['漢', true],
      ['b', false],
    ])
    screen.dispose()
  })

  it('feeds a large block in slices and gives control back between them', async () => {
    const screen = new TerminalScreen(20, 3)
    const pauses: number[] = []
    await screen.writeSliced(bytes('x'.repeat(250)), async () => void pauses.push(1), 100)
    expect(pauses).toHaveLength(2)
    expect(screen.text().replaceAll('\n', '')).toBe('x'.repeat(250))
    screen.dispose()
  })

  it('counts the lines that dropped out of the scrollback', async () => {
    const screen = new TerminalScreen(10, 3, 10)
    await screen.write(bytes(Array.from({ length: 20 }, (_, n) => `line ${n}`).join('\r\n')))
    expect(screen.linesLost).toBe(7)
    expect(screen.lineCount).toBe(13)
    screen.dispose()
    const small = new TerminalScreen(10, 3, 10)
    await small.write(bytes('one\r\ntwo'))
    expect(small.linesLost).toBe(0)
    small.dispose()
  })

  it('shows a full-screen redraw on the alternate screen', async () => {
    const screen = new TerminalScreen(40, 8)
    await screen.write(
      bytes(
        '\x1b[?1049h\x1b[2J\x1b[1;1Htitle\x1b[3;5Hat five\x1b[4;1Hgone\x1b[4;1H\x1b[2K\x1b[6;1Hold\x1b[6;3H\x1b[Kx',
      ),
    )
    const rows = Array.from({ length: 8 }, (_, y) =>
      screen
        .line(y)
        .map((span) => span.text)
        .join(''),
    )
    expect(rows).toEqual(['title', '', '    at five', '', '', 'olx', '', ''])
    screen.dispose()
  })
})

class FakeSocket implements SocketLike {
  binaryType = ''
  onopen: (() => void) | null = null
  onmessage: ((event: { data: unknown }) => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  closed = false
  constructor(
    readonly offset: number,
    private readonly lateClose = false,
  ) {}
  close() {
    this.closed = true
    // A browser sends the close event later. With `lateClose` the test calls `onclose` itself.
    if (!this.lateClose) this.onclose?.()
  }
  open() {
    this.onopen?.()
  }
  frame(data: string) {
    const buffer = bytes(data).buffer as ArrayBuffer
    this.onmessage?.({ data: buffer })
  }
  text(value: string) {
    this.onmessage?.({ data: value })
  }
}

function streamOf(...chunks: Uint8Array[]): ReadableStream<Uint8Array> {
  return new ReadableStream({
    start(controller) {
      for (const chunk of chunks) controller.enqueue(chunk)
      controller.close()
    },
  })
}

function setup(
  options: {
    state?: 'running' | 'ended' | 'missing'
    recording?: Uint8Array
    chunk?: number
    lateClose?: boolean
  } = {},
) {
  const written: string[] = []
  const statuses: [FeedStatus, FeedErrorCode | undefined][] = []
  const progress: number[] = []
  const sockets: FakeSocket[] = []
  const timers: { fn: () => void; ms: number; cleared: boolean }[] = []
  const recording = options.recording ?? bytes('')
  const readRecording = vi.fn(async (offset: number): Promise<RecordingStream> => {
    const rest = recording.slice(offset)
    const step = options.chunk ?? Math.max(rest.length, 1)
    const chunks: Uint8Array[] = []
    for (let at = 0; at < rest.length; at += step) chunks.push(rest.slice(at, at + step))
    return { stream: streamOf(...chunks), size: recording.byteLength }
  })
  const runState = vi.fn(async () => options.state ?? 'running')
  const feed = createFeed({
    readRecording,
    openSocket: (offset) => {
      const socket = new FakeSocket(offset, options.lateClose)
      sockets.push(socket)
      return socket
    },
    runState,
    write: (data) => {
      written.push(new TextDecoder().decode(data))
    },
    onStatus: (status, code) => statuses.push([status, code]),
    onProgress: (offset) => progress.push(offset),
    setTimer: (fn, ms) => {
      const timer = { fn, ms, cleared: false }
      timers.push(timer)
      return timer
    },
    clearTimer: (handle) => {
      ;(handle as { cleared: boolean }).cleared = true
    },
    random: () => 0,
  })
  const flush = () => new Promise((resolve) => setTimeout(resolve, 0))
  const names = () => statuses.map(([status]) => status)
  return { feed, written, statuses, names, progress, sockets, timers, readRecording, runState, flush }
}

describe('createFeed', () => {
  it('reads a finished run from its recording stream until the offset reaches the size', async () => {
    const t = setup({ recording: bytes('hello world') })
    await t.feed.start(false)
    expect(t.written.join('')).toBe('hello world')
    expect(t.feed.offset).toBe(11)
    expect(t.names()).toEqual(['loading', 'finished'])
  })

  it('writes every chunk of the stream in order, with the progress between them', async () => {
    const t = setup({ recording: bytes('abcdefgh'), chunk: 3 })
    await t.feed.start(false)
    expect(t.written).toEqual(['abc', 'def', 'gh'])
    expect(t.progress).toEqual([0, 3, 6, 8])
  })

  it('asks again from the offset when the answer ended before the size', async () => {
    const t = setup({ recording: bytes('abcdef') })
    let calls = 0
    t.readRecording.mockImplementation(async (offset: number) => {
      calls += 1
      return { stream: streamOf(bytes('abcdef').slice(offset, offset + 2)), size: 6 }
    })
    await t.feed.start(false)
    expect(t.written.join('')).toBe('abcdef')
    expect(calls).toBe(3)
  })

  it('stops when the server holds bytes but sends none', async () => {
    const t = setup()
    t.readRecording.mockResolvedValue({ stream: streamOf(), size: 10 })
    await t.feed.start(false)
    expect(t.names().at(-1)).toBe('error')
  })

  it('says so when the run wrote nothing', async () => {
    const t = setup({ recording: bytes('') })
    await t.feed.start(false)
    expect(t.names().at(-1)).toBe('empty')
  })

  it('reports an expired recording with its code', async () => {
    const t = setup()
    t.readRecording.mockRejectedValue(new FeedError('recording_expired'))
    await t.feed.start(false)
    expect(t.statuses.at(-1)).toEqual(['error', 'recording_expired'])
  })

  it('appends the frames of a live run and stops at the end frame', async () => {
    const t = setup()
    void t.feed.start(true)
    const socket = t.sockets[0]!
    expect(socket.offset).toBe(0)
    socket.open()
    socket.frame('one ')
    socket.frame('two')
    socket.text('{"type":"end"}')
    await t.flush()
    expect(t.written.join('')).toBe('one two')
    expect(t.feed.offset).toBe(7)
    expect(t.names()).toEqual(['loading', 'live', 'finished'])
    expect(socket.closed).toBe(true)
    expect(t.sockets).toHaveLength(1)
  })

  it('opens the connection again with the current offset after a drop', async () => {
    const t = setup({ state: 'running' })
    void t.feed.start(true)
    t.sockets[0]!.open()
    t.sockets[0]!.frame('abc')
    t.sockets[0]!.onclose?.()
    await t.flush()
    expect(t.names().at(-1)).toBe('reconnecting')
    t.timers.at(-1)!.fn()
    expect(t.sockets).toHaveLength(2)
    expect(t.sockets[1]!.offset).toBe(3)
    t.sockets[1]!.open()
    t.sockets[1]!.frame('def')
    t.sockets[1]!.text('{"type":"end"}')
    await t.flush()
    expect(t.written.join('')).toBe('abcdef')
  })

  it('waits longer after every failed attempt and starts small again after an open connection', async () => {
    const t = setup({ state: 'running' })
    void t.feed.start(true)
    t.sockets[0]!.open()
    t.sockets[0]!.onclose?.()
    await t.flush()
    t.timers.at(-1)!.fn()
    t.sockets[1]!.onclose?.()
    await t.flush()
    expect(t.timers.map((timer) => timer.ms)).toEqual([500, 1000])
    t.timers.at(-1)!.fn()
    t.sockets[2]!.open()
    t.sockets[2]!.onclose?.()
    await t.flush()
    expect(t.timers.at(-1)!.ms).toBe(500)
  })

  it('reads the rest from the recording when the run ended during the drop', async () => {
    const t = setup({ state: 'ended', recording: bytes('abcdef') })
    void t.feed.start(true)
    t.sockets[0]!.open()
    t.sockets[0]!.frame('abc')
    t.sockets[0]!.onclose?.()
    await t.flush()
    await t.flush()
    expect(t.written.join('')).toBe('abcdef')
    expect(t.names().at(-1)).toBe('finished')
    expect(t.sockets).toHaveLength(1)
  })

  it('writes every byte once, in order, when frames come quickly', async () => {
    const t = setup()
    const order: string[] = []
    void t.feed.start(true)
    const socket = t.sockets[0]!
    socket.open()
    for (const part of ['a', 'b', 'c', 'd']) {
      socket.frame(part)
      order.push(part)
    }
    socket.text('{"type":"end"}')
    await t.flush()
    expect(t.written).toEqual(order)
  })

  it('does nothing more after stop', async () => {
    const t = setup()
    void t.feed.start(true)
    t.sockets[0]!.onclose?.()
    await t.flush()
    t.feed.stop()
    expect(t.timers.at(-1)!.cleared).toBe(true)
    expect(t.sockets).toHaveLength(1)
  })

  describe('a refused upgrade', () => {
    const refuse = async (t: ReturnType<typeof setup>, times: number) => {
      for (let n = 0; n < times; n += 1) {
        t.sockets[n]!.onclose?.()
        await t.flush()
        if (n < times - 1) t.timers.at(-1)!.fn()
      }
    }

    it('asks the server after three failed opens and shows an error instead of reconnecting forever', async () => {
      const t = setup({ state: 'running' })
      void t.feed.start(true)
      await refuse(t, 3)
      expect(t.statuses.at(-1)).toEqual(['error', 'refused'])
      expect(t.timers).toHaveLength(2)
      expect(t.sockets).toHaveLength(3)
    })

    it('reports a network error when the question itself fails after three failed opens', async () => {
      const t = setup()
      t.runState.mockRejectedValue(new Error('offline'))
      void t.feed.start(true)
      await refuse(t, 3)
      expect(t.statuses.at(-1)).toEqual(['error', 'network'])
    })

    it('names a run the server does not know', async () => {
      const t = setup({ state: 'missing' })
      void t.feed.start(true)
      await refuse(t, 1)
      expect(t.statuses.at(-1)).toEqual(['error', 'run_not_found'])
    })

    it('reads the recording when the run turns out to have ended', async () => {
      const t = setup({ state: 'ended', recording: bytes('all of it') })
      void t.feed.start(true)
      await refuse(t, 1)
      await t.flush()
      expect(t.written.join('')).toBe('all of it')
      expect(t.names().at(-1)).toBe('finished')
    })
  })

  describe('suspend and resume', () => {
    it('closes the connection when the page goes away and opens it from the offset when it returns', async () => {
      const t = setup({ state: 'running' })
      void t.feed.start(true)
      t.sockets[0]!.open()
      t.sockets[0]!.frame('abc')
      t.feed.suspend()
      await t.flush()
      expect(t.sockets[0]!.closed).toBe(true)
      expect(t.sockets).toHaveLength(1)
      expect(t.runState).not.toHaveBeenCalled()
      t.feed.resume()
      expect(t.sockets).toHaveLength(2)
      expect(t.sockets[1]!.offset).toBe(3)
    })

    /** A live feed that wrote `abc` and was suspended and resumed. The old close event is still to come. */
    const resumed = () => {
      const t = setup({ state: 'running', lateClose: true })
      void t.feed.start(true)
      t.sockets[0]!.open()
      t.sockets[0]!.frame('abc')
      t.feed.suspend()
      t.feed.resume()
      t.sockets[1]!.open()
      return t
    }
    const runTimers = (t: ReturnType<typeof setup>) => {
      for (const timer of t.timers.filter((item) => !item.cleared)) timer.fn()
    }

    it('ignores the close of the old socket that arrives after the resume', async () => {
      const t = resumed()
      t.sockets[1]!.frame('x')
      t.sockets[0]!.onclose?.()
      await t.flush()
      runTimers(t)
      t.sockets[2]?.frame('x')
      await t.flush()
      expect(t.sockets).toHaveLength(2)
      expect(t.written.join('')).toBe('abcx')
    })

    it('ignores a frame of the old socket that arrives after the resume', async () => {
      const t = resumed()
      t.sockets[0]!.frame('x')
      t.sockets[1]!.frame('x')
      await t.flush()
      expect(t.written.join('')).toBe('abcx')
    })

    it('ignores the answer about the run that was asked before the suspend', async () => {
      const t = setup()
      let answer = (_state: 'running') => {}
      t.runState.mockImplementation(() => new Promise((resolve) => (answer = resolve)))
      void t.feed.start(true)
      t.sockets[0]!.open()
      t.sockets[0]!.onclose?.()
      t.feed.suspend()
      t.feed.resume()
      answer('running')
      await t.flush()
      runTimers(t)
      expect(t.sockets).toHaveLength(2)
    })

    it('opens no socket beside the recording of an ended run', async () => {
      const t = setup({ state: 'ended' })
      let release = () => {}
      const held = new Promise<void>((resolve) => (release = resolve))
      t.readRecording.mockImplementation(async (offset) => {
        await held
        return { stream: streamOf(bytes('abcdef').slice(offset)), size: 6 }
      })
      void t.feed.start(true)
      t.sockets[0]!.open()
      t.sockets[0]!.frame('abc')
      t.sockets[0]!.onclose?.()
      await t.flush()
      t.feed.suspend()
      t.feed.resume()
      t.sockets[1]?.frame('def')
      release()
      await t.flush()
      expect(t.sockets).toHaveLength(1)
      expect(t.written.join('')).toBe('abcdef')
    })

    it('does nothing for a run that ended', async () => {
      const t = setup()
      void t.feed.start(true)
      t.sockets[0]!.open()
      t.sockets[0]!.text('{"type":"end"}')
      t.feed.suspend()
      t.feed.resume()
      expect(t.sockets).toHaveLength(1)
    })
  })
})
