import { Terminal } from '@xterm/headless'

// The screen of a terminal as data. The parser is the one of xterm.js, without any DOM: it turns the
// bytes of a recording into lines of cells. The view draws the lines as elements, so the page needs
// no inline style element, which the policy of the app forbids.

export interface Span {
  text: string
  /** A CSS colour, or `null` for the default colour of the terminal. */
  fg: string | null
  bg: string | null
  bold: boolean
  dim: boolean
  italic: boolean
  underline: boolean
  strike: boolean
}

/** The colour of a cell. The first sixteen come from the tokens of the app, so that light and dark work. */
export function paletteColor(n: number): string {
  if (n < 16) return `var(--terminal-${n})`
  if (n < 232) {
    const v = n - 16
    const level = (c: number) => (c === 0 ? 0 : 55 + 40 * c)
    return `rgb(${level(Math.floor(v / 36))}, ${level(Math.floor(v / 6) % 6)}, ${level(v % 6)})`
  }
  const grey = 8 + 10 * (n - 232)
  return `rgb(${grey}, ${grey}, ${grey})`
}

export function rgbColor(value: number): string {
  return `rgb(${(value >> 16) & 255}, ${(value >> 8) & 255}, ${value & 255})`
}

interface CellLike {
  getChars(): string
  getWidth(): number
  getFgColor(): number
  getBgColor(): number
  isFgPalette(): boolean
  isBgPalette(): boolean
  isFgRGB(): boolean
  isBgRGB(): boolean
  isBold(): number
  isDim(): number
  isItalic(): number
  isUnderline(): number
  isStrikethrough(): number
  isInverse(): number
  isInvisible(): number
}

function colorOf(cell: CellLike, side: 'fg' | 'bg'): string | null {
  const palette = side === 'fg' ? cell.isFgPalette() : cell.isBgPalette()
  const rgb = side === 'fg' ? cell.isFgRGB() : cell.isBgRGB()
  const value = side === 'fg' ? cell.getFgColor() : cell.getBgColor()
  if (palette) return paletteColor(value)
  if (rgb) return rgbColor(value)
  return null
}

/** The spans of one line of cells. Cells with the same look share a span. */
export function spansOfCells(cells: Iterable<CellLike>): Span[] {
  const spans: Span[] = []
  for (const cell of cells) {
    // The second half of a wide character has no text of its own.
    if (cell.getWidth() === 0) continue
    let fg = colorOf(cell, 'fg')
    let bg = colorOf(cell, 'bg')
    if (cell.isInverse()) {
      const swapped = fg
      fg = bg ?? 'var(--terminal-background)'
      bg = swapped ?? 'var(--terminal-foreground)'
    }
    const text = cell.isInvisible() ? ' ' : cell.getChars() || ' '
    const next: Span = {
      text,
      fg,
      bg,
      bold: !!cell.isBold(),
      dim: !!cell.isDim(),
      italic: !!cell.isItalic(),
      underline: !!cell.isUnderline(),
      strike: !!cell.isStrikethrough(),
    }
    const last = spans.at(-1)
    if (last && sameLook(last, next)) last.text += text
    else spans.push(next)
  }
  // Empty space at the end of a line, in the default look, is not drawn.
  while (spans.length > 0) {
    const last = spans.at(-1)!
    if (last.bg !== null || last.underline || last.strike) break
    const trimmed = last.text.replace(/ +$/, '')
    if (trimmed === '') spans.pop()
    else {
      last.text = trimmed
      break
    }
  }
  return spans
}

function sameLook(a: Span, b: Span): boolean {
  return (
    a.fg === b.fg &&
    a.bg === b.bg &&
    a.bold === b.bold &&
    a.dim === b.dim &&
    a.italic === b.italic &&
    a.underline === b.underline &&
    a.strike === b.strike
  )
}

export class TerminalScreen {
  readonly cols: number
  readonly rows: number
  private readonly term: Terminal

  constructor(cols: number, rows: number, scrollback = 20000) {
    this.cols = cols
    this.rows = rows
    this.term = new Terminal({ cols, rows, scrollback, allowProposedApi: true })
  }

  /** Feeds bytes to the parser. Resolves when they are processed. */
  write(bytes: Uint8Array): Promise<void> {
    return new Promise((resolve) => this.term.write(bytes, resolve))
  }

  /** All lines: the scrollback and the screen. */
  get lineCount(): number {
    return this.term.buffer.active.length
  }

  line(y: number): Span[] {
    const line = this.term.buffer.active.getLine(y)
    if (!line) return []
    const cells: CellLike[] = []
    for (let x = 0; x < this.cols; x += 1) {
      const cell = line.getCell(x)
      if (cell) cells.push(cell as unknown as CellLike)
    }
    return spansOfCells(cells)
  }

  /** The text of the lines, for tests and for the name of the region. */
  text(): string {
    const lines: string[] = []
    for (let y = 0; y < this.lineCount; y += 1)
      lines.push(
        this.line(y)
          .map((span) => span.text)
          .join(''),
      )
    return lines.join('\n').replace(/\n+$/, '')
  }

  dispose() {
    this.term.dispose()
  }
}
