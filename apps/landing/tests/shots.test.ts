// SPDX-License-Identifier: Elastic-2.0

import { existsSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { locales } from '../shared/settings'
import { shotDirectory, shotName, shotScales, shotsFor, themes, views } from '../shared/shots'

describe('shotName', () => {
  it('names a picture by view, locale, theme and width', () => {
    expect(shotName('task', 'de-DE', 'dark', 2)).toBe('task-de-DE-dark-2560.webp')
    expect(shotName('hold-ups', 'en-US', 'light', 1)).toBe('hold-ups-en-US-light-1280.webp')
  })
})

describe('shotsFor', () => {
  it('returns the light and the dark picture of a view and locale with both sizes', () => {
    const shots = shotsFor('usage', 'de-DE')
    expect(shots.light.src).toBe('/screenshots/usage-de-DE-light-1280.webp')
    expect(shots.dark.srcset).toBe(
      '/screenshots/usage-de-DE-dark-1280.webp 1280w, /screenshots/usage-de-DE-dark-2560.webp 2560w',
    )
  })
})

describe('the committed pictures', () => {
  const directory = fileURLToPath(new URL(`../public/${shotDirectory}`, import.meta.url))
  const all = views.flatMap((view) =>
    locales.flatMap((locale) =>
      themes.flatMap((theme) =>
        shotScales.map((scale) => ({ name: shotName(view, locale, theme, scale), scale })),
      ),
    ),
  )

  it('exist for every view, locale, theme and size, so no build ships a broken picture', () => {
    expect(all).toHaveLength(40)
    const missing = all.map(({ name }) => name).filter((name) => !existsSync(join(directory, name)))
    expect(missing, 'run task landing:screenshots').toEqual([])
  })

  it('stay small: 60 KB at 1280 pixels and 140 KB at 2560 pixels', () => {
    const large = all
      .map(({ name, scale }) => ({ name, bytes: statSync(join(directory, name)).size, scale }))
      .filter(({ bytes, scale }) => bytes > (scale === 1 ? 60 : 140) * 1024)
    expect(large, 'show less in the picture').toEqual([])
  })
})
