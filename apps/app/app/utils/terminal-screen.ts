// SPDX-License-Identifier: Elastic-2.0

import { Terminal } from '@xterm/headless'
import {
  contrast,
  dimmed,
  hexToRgb,
  inkFor,
  minimumContrast,
  terminalBackground,
  terminalForeground,
  terminalPalette,
  type Rgb,
} from './terminal-palette'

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
  /** A character of two columns. It is drawn in a box of two columns. */
  wide: boolean
}

/** The value of a colour of the 256 colour palette. */
export function paletteRgb(n: number): Rgb {
  if (n < 16) return hexToRgb(terminalPalette[n]!)
  if (n < 232) {
    const v = n - 16
    const level = (c: number) => (c === 0 ? 0 : 55 + 40 * c)
    return [level(Math.floor(v / 36)), level(Math.floor(v / 6) % 6), level(v % 6)]
  }
  const grey = 8 + 10 * (n - 232)
  return [grey, grey, grey]
}

const css = (rgb: Rgb) => `rgb(${rgb[0]}, ${rgb[1]}, ${rgb[2]})`

/** The colour of a cell. The first sixteen come from the tokens of the app. */
export function paletteColor(n: number): string {
  return n < 16 ? `var(--terminal-${n})` : css(paletteRgb(n))
}

export function rgbColor(value: number): string {
  return css(rgbOf(value))
}

function rgbOf(value: number): Rgb {
  return [(value >> 16) & 255, (value >> 8) & 255, value & 255]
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

interface Color {
  css: string
  rgb: Rgb
}

function colorOf(cell: CellLike, side: 'fg' | 'bg'): Color | null {
  const palette = side === 'fg' ? cell.isFgPalette() : cell.isBgPalette()
  const rgb = side === 'fg' ? cell.isFgRGB() : cell.isBgRGB()
  const value = side === 'fg' ? cell.getFgColor() : cell.getBgColor()
  if (palette) return { css: paletteColor(value), rgb: paletteRgb(value) }
  if (rgb) return { css: rgbColor(value), rgb: rgbOf(value) }
  return null
}

const defaultForeground: Color = { css: 'var(--terminal-foreground)', rgb: hexToRgb(terminalForeground) }
const defaultBackground: Color = { css: 'var(--terminal-background)', rgb: hexToRgb(terminalBackground) }

/**
 * The colours of a cell as CSS. Text on a coloured cell background that would be below 4.5:1 is drawn in
 * white or black instead, whichever stands out more, so that a pair like white on yellow stays readable.
 */
export function cellColors(
  foreground: Color | null,
  background: Color | null,
  dim: boolean,
): { fg: string | null; bg: string | null } {
  if (background === null) return { fg: foreground?.css ?? null, bg: null }
  const text = foreground ?? defaultForeground
  const shown = dim ? dimmed(text.rgb, background.rgb) : text.rgb
  if (contrast(shown, background.rgb) >= minimumContrast)
    return { fg: foreground?.css ?? null, bg: background.css }
  return { fg: inkFor(background.rgb), bg: background.css }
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
      fg = bg ?? defaultBackground
      bg = swapped ?? defaultForeground
    }
    const colors = cellColors(fg, bg, !!cell.isDim())
    const text = cell.isInvisible() ? ' ' : cell.getChars() || ' '
    const next: Span = {
      text,
      fg: colors.fg,
      bg: colors.bg,
      bold: !!cell.isBold(),
      dim: !!cell.isDim(),
      italic: !!cell.isItalic(),
      underline: !!cell.isUnderline(),
      strike: !!cell.isStrikethrough(),
      wide: cell.getWidth() === 2,
    }
    const last = spans.at(-1)
    if (last && !next.wide && !last.wide && sameLook(last, next)) last.text += text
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

/** The lines the terminal keeps above the screen. Older lines drop out. */
export const scrollbackLines = 10000

/** The bytes handed to the parser at once. The view gets control back between two slices. */
export const sliceBytes = 64 * 1024

export class TerminalScreen {
  readonly cols: number
  readonly rows: number
  private readonly term: Terminal
  private readonly scrollback: number
  private lost = 0
  private previousBase = 0

  constructor(cols: number, rows: number, scrollback = scrollbackLines) {
    this.cols = cols
    this.rows = rows
    this.scrollback = scrollback
    this.term = new Terminal({ cols, rows, scrollback, allowProposedApi: true })
    // A line feed at the bottom of a full buffer pushes the oldest line out.
    this.term.onLineFeed(() => {
      const buffer = this.term.buffer.active
      if (
        buffer.type === 'normal' &&
        this.previousBase >= this.scrollback &&
        buffer.cursorY === this.rows - 1
      ) {
        this.lost += 1
      }
      this.previousBase = buffer.baseY
    })
  }

  /** Feeds bytes to the parser. Resolves when they are processed. */
  write(bytes: Uint8Array): Promise<void> {
    return new Promise((resolve) => this.term.write(bytes, resolve))
  }

  /**
   * Feeds many bytes in slices. `pause` runs between two slices, so that the browser can draw and answer
   * input while a large recording is parsed.
   */
  async writeSliced(bytes: Uint8Array, pause: () => Promise<void>, size = sliceBytes): Promise<void> {
    for (let at = 0; at < bytes.byteLength; at += size) {
      await this.write(bytes.subarray(at, at + size))
      if (at + size < bytes.byteLength) await pause()
    }
  }

  /** The number of lines that dropped out above the scrollback. */
  get linesLost(): number {
    return this.lost
  }

  /** All lines: the scrollback and the screen. */
  get lineCount(): number {
    return this.term.buffer.active.length
  }

  /**
   * The lines that have content: down to the last line with text or the line of the cursor. A program that
   * owns the whole screen (the alternate screen) has all its rows. The empty rows of a screen that is
   * not filled yet are not scrolled to.
   */
  get contentLines(): number {
    const buffer = this.term.buffer.active
    if (buffer.type === 'alternate') return buffer.length
    let last = buffer.baseY + buffer.cursorY + 1
    for (let y = buffer.length - 1; y >= last; y -= 1) {
      if (buffer.getLine(y)?.translateToString(true).trim()) {
        last = y + 1
        break
      }
    }
    return last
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
