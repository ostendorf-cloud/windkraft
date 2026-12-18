// SPDX-License-Identifier: Elastic-2.0

// The colours of the terminal. A terminal is a dark surface in the light theme too, so there is one
// palette. `app/assets/css/app.css` has the same values as tokens, and the test compares them.

export const terminalBackground = '#0d1117'
export const terminalForeground = '#e6edf3'

/** The sixteen colours of the standard palette. */
export const terminalPalette = [
  '#8b949e',
  '#ff7b72',
  '#56d364',
  '#e3b341',
  '#79a8ff',
  '#d2a8ff',
  '#56d4dd',
  '#c9d1d9',
  '#a0a8b2',
  '#ff9b94',
  '#7ee787',
  '#f2cc60',
  '#a5c8ff',
  '#e2c5ff',
  '#8be9f0',
  '#ffffff',
] as const

/** The two colours for text on a coloured cell, when the colour of the text does not stand out. */
export const terminalInk = { light: '#ffffff', dark: '#000000' } as const

/** The share of the colour that stays when text is dim. */
export const dimAlpha = 0.7

/** The least contrast of text on its background. */
export const minimumContrast = 4.5

export type Rgb = [number, number, number]

export function hexToRgb(hex: string): Rgb {
  return [1, 3, 5].map((i) => Number.parseInt(hex.slice(i, i + 2), 16)) as Rgb
}

function channel(value: number): number {
  const c = value / 255
  return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
}

export function luminance(rgb: Rgb): number {
  return 0.2126 * channel(rgb[0]) + 0.7152 * channel(rgb[1]) + 0.0722 * channel(rgb[2])
}

/** The contrast ratio of WCAG, from 1 to 21. */
export function contrast(a: Rgb, b: Rgb): number {
  const [high, low] = [luminance(a), luminance(b)].sort((x, y) => y - x) as [number, number]
  return (high + 0.05) / (low + 0.05)
}

/** The colour of dim text: the text blended with what is behind it. */
export function dimmed(color: Rgb, behind: Rgb): Rgb {
  return color.map((value, i) => Math.round(dimAlpha * value + (1 - dimAlpha) * behind[i]!)) as Rgb
}

/** White or black, whichever stands out more on the background. Either has at least 4.5:1 on any colour. */
export function inkFor(background: Rgb): string {
  const light = contrast(hexToRgb(terminalInk.light), background)
  const dark = contrast(hexToRgb(terminalInk.dark), background)
  return light >= dark ? 'var(--terminal-ink-light)' : 'var(--terminal-ink-dark)'
}
