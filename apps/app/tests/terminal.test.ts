import { describe, expect, it, vi } from 'vitest'
import { TerminalScreen, paletteColor, rgbColor } from '../app/utils/terminal-screen'
import { createFeed, type FeedStatus, type SocketLike } from '../app/utils/terminal-feed'

const bytes = (text: string) => new TextEncoder().encode(text)

describe('TerminalScreen', () => {
  it('turns the bytes of a recording into lines', async () => {
    const screen = new TerminalScreen(20, 5)
    await screen.write(bytes('first\r\nsecond\r\n'))
    expect(screen.text()).toBe('first\nsecond')
    screen.dispose()
  })

  it('colours a span with the tokens for the first sixteen colours', async () => {
    const screen = new TerminalScreen(20, 5)
    await screen.write(bytes('plain \x1b[31mred\x1b[0m \x1b[1;92mbright\x1b[0m'))
    const spans = screen.line(0)
    expect(spans.map((span) => span.text)).toEqual(['plain ', 'red', ' ', 'bright'])
    expect(spans[1]?.fg).toBe('var(--terminal-1)')
    expect(spans[3]).toMatchObject({ fg: 'var(--terminal-10)', bold: true })
    expect(spans[0]?.fg).toBeNull()
    screen.dispose()
  })

  it('reads 256 colours and true colours', async () => {
    const screen = new TerminalScreen(20, 5)
    await screen.write(bytes('\x1b[38;5;196ma\x1b[38;2;10;20;30mb\x1b[48;5;232mc'))
    const spans = screen.line(0)
    expect(spans[0]?.fg).toBe('rgb(255, 0, 0)')
    expect(spans[1]?.fg).toBe('rgb(10, 20, 30)')
    expect(spans[2]?.bg).toBe('rgb(8, 8, 8)')
    screen.dispose()
  })

  it('swaps the colours of an inverse span and keeps the attributes', async () => {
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

  it('has the colours of the palette', () => {
    expect(paletteColor(3)).toBe('var(--terminal-3)')
    expect(paletteColor(16)).toBe('rgb(0, 0, 0)')
    expect(paletteColor(231)).toBe('rgb(255, 255, 255)')
    expect(paletteColor(244)).toBe('rgb(128, 128, 128)')
    expect(rgbColor(0x0a141e)).toBe('rgb(10, 20, 30)')
  })
})

class FakeSocket implements SocketLike {
  binaryType = ''
  onopen: (() => void) | null = null
  onmessage: ((event: { data: unknown }) => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  closed = false
  constructor(readonly offset: number) {}
  close() {
    this.closed = true
    this.onclose?.()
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

function setup(options: { running?: boolean; recording?: Uint8Array } = {}) {
  const written: string[] = []
  const statuses: FeedStatus[] = []
  const sockets: FakeSocket[] = []
  const timers: { fn: () => void; ms: number; cleared: boolean }[] = []
  const recording = options.recording ?? bytes('')
  const readRecording = vi.fn(async (offset: number) => ({
    bytes: recording.slice(offset),
    size: recording.byteLength,
  }))
  const feed = createFeed({
    readRecording,
    openSocket: (offset) => {
      const socket = new FakeSocket(offset)
      sockets.push(socket)
      return socket
    },
    isRunning: async () => options.running ?? true,
    write: (data) => {
      written.push(new TextDecoder().decode(data))
    },
    onStatus: (status) => statuses.push(status),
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
  return { feed, written, statuses, sockets, timers, readRecording, flush }
}

describe('createFeed', () => {
  it('reads a finished run from its recording until the offset reaches the size', async () => {
    const t = setup({ recording: bytes('hello world') })
    await t.feed.start(false)
    expect(t.written.join('')).toBe('hello world')
    expect(t.feed.offset).toBe(11)
    expect(t.statuses).toEqual(['loading', 'finished'])
  })

  it('reads in several steps when the server answers part of the recording', async () => {
    const t = setup({ recording: bytes('abcdef') })
    let calls = 0
    t.readRecording.mockImplementation(async (offset: number) => {
      calls += 1
      return { bytes: bytes('abcdef').slice(offset, offset + 2), size: 6 }
    })
    await t.feed.start(false)
    expect(t.written.join('')).toBe('abcdef')
    expect(calls).toBe(3)
  })

  it('stops when the server holds bytes but sends none', async () => {
    const t = setup()
    t.readRecording.mockResolvedValue({ bytes: new Uint8Array(0), size: 10 })
    await t.feed.start(false)
    expect(t.statuses.at(-1)).toBe('error')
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
    expect(t.statuses).toEqual(['loading', 'live', 'finished'])
    expect(socket.closed).toBe(true)
    expect(t.sockets).toHaveLength(1)
  })

  it('opens the connection again with the current offset after a drop', async () => {
    const t = setup({ running: true })
    void t.feed.start(true)
    t.sockets[0]!.open()
    t.sockets[0]!.frame('abc')
    t.sockets[0]!.onclose?.()
    await t.flush()
    expect(t.statuses.at(-1)).toBe('reconnecting')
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
    const t = setup({ running: true })
    void t.feed.start(true)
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
    const t = setup({ running: false, recording: bytes('abcdef') })
    void t.feed.start(true)
    t.sockets[0]!.open()
    t.sockets[0]!.frame('abc')
    t.sockets[0]!.onclose?.()
    await t.flush()
    await t.flush()
    expect(t.written.join('')).toBe('abcdef')
    expect(t.statuses.at(-1)).toBe('finished')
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
})
