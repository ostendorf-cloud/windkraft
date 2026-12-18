// SPDX-License-Identifier: Elastic-2.0

import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'
import {
  contrast,
  dimmed,
  hexToRgb,
  inkFor,
  minimumContrast,
  terminalBackground,
  terminalForeground,
  terminalInk,
  terminalPalette,
} from '../app/utils/terminal-palette'
import { cellColors, paletteRgb } from '../app/utils/terminal-screen'

const css = readFileSync(new URL('../app/assets/css/app.css', import.meta.url), 'utf8')
const token = (name: string) => new RegExp(`--${name}:\\s*(#[0-9a-fA-F]{6});`).exec(css)?.[1]
const background = hexToRgb(terminalBackground)

describe('the tokens of the terminal', () => {
  it('are the values of the palette in code', () => {
    expect(token('terminal-background')).toBe(terminalBackground)
    expect(token('terminal-foreground')).toBe(terminalForeground)
    terminalPalette.forEach((color, n) => expect(token(`terminal-${n}`), `colour ${n}`).toBe(color))
    expect(token('terminal-ink-light')).toBe(terminalInk.light)
    expect(token('terminal-ink-dark')).toBe(terminalInk.dark)
  })

  it('are defined once, so that light and dark have the same terminal', () => {
    expect(css.match(/--terminal-0:/g)).toHaveLength(1)
    const dark = css.slice(css.indexOf('.dark'))
    expect(dark.includes('--terminal-')).toBe(false)
  })
})

describe('contrast of the sixteen colours on the terminal background', () => {
  it('is at least 4.5:1 for the text colour and every colour', () => {
    expect(contrast(hexToRgb(terminalForeground), background)).toBeGreaterThanOrEqual(4.5)
    terminalPalette.forEach((color, n) => {
      expect(contrast(hexToRgb(color), background), `colour ${n}`).toBeGreaterThanOrEqual(4.5)
    })
  })

  it('is at least 3:1 for the dim variants', () => {
    terminalPalette.forEach((color, n) => {
      expect(contrast(dimmed(hexToRgb(color), background), background), `colour ${n}`).toBeGreaterThanOrEqual(
        3,
      )
    })
    expect(contrast(dimmed(hexToRgb(terminalForeground), background), background)).toBeGreaterThanOrEqual(3)
  })
})

describe('foreground on background pairs', () => {
  const ratioOf = (fg: string | null, bg: string, dim = false) => {
    // Resolve what is drawn: the colour the cell asks for, or the ink the app chose instead.
    const resolve = (value: string | null) => {
      if (value === null) return hexToRgb(terminalForeground)
      if (value === 'var(--terminal-ink-light)') return hexToRgb(terminalInk.light)
      if (value === 'var(--terminal-ink-dark)') return hexToRgb(terminalInk.dark)
      return hexToRgb(terminalPalette[Number(/terminal-(\d+)/.exec(value)![1])]!)
    }
    const colors = cellColors(
      fg === null
        ? null
        : { css: fg, rgb: hexToRgb(terminalPalette[Number(/terminal-(\d+)/.exec(fg)![1])]!) },
      { css: `var(--terminal-${bg})`, rgb: hexToRgb(terminalPalette[Number(bg)]!) },
      dim,
    )
    const shown = resolve(colors.fg)
    return contrast(
      dim ? dimmed(shown, hexToRgb(terminalPalette[Number(bg)]!)) : shown,
      hexToRgb(terminalPalette[Number(bg)]!),
    )
  }

  it('reach 4.5:1 for each of the 16 x 16 pairs once the app chose the ink', () => {
    for (let fg = 0; fg < 16; fg += 1) {
      for (let bg = 0; bg < 16; bg += 1) {
        expect(ratioOf(`var(--terminal-${fg})`, String(bg)), `${fg} on ${bg}`).toBeGreaterThanOrEqual(
          minimumContrast,
        )
      }
    }
  })

  it('reach 4.5:1 for the default text on each colour', () => {
    for (let bg = 0; bg < 16; bg += 1) {
      expect(ratioOf(null, String(bg)), `default on ${bg}`).toBeGreaterThanOrEqual(minimumContrast)
    }
  })

  it('reach 4.5:1 for black on white, white on red and the other common pairs', () => {
    const pairs: [number, number][] = [
      [0, 7],
      [0, 15],
      [15, 1],
      [15, 4],
      [7, 2],
      [3, 4],
      [1, 2],
    ]
    for (const [fg, bg] of pairs) {
      expect(ratioOf(`var(--terminal-${fg})`, String(bg)), `${fg} on ${bg}`).toBeGreaterThanOrEqual(4.5)
    }
  })

  it('has an ink that stands out on every colour of 256', () => {
    for (let n = 0; n < 256; n += 1) {
      const rgb = paletteRgb(n)
      const ink = inkFor(rgb)
      const value = hexToRgb(ink === 'var(--terminal-ink-light)' ? terminalInk.light : terminalInk.dark)
      expect(contrast(value, rgb), `colour ${n}`).toBeGreaterThanOrEqual(4.5)
    }
  })
})
