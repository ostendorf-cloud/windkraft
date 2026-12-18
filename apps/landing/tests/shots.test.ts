// SPDX-License-Identifier: Elastic-2.0

import { existsSync } from 'node:fs'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'
import { locales } from '../shared/settings'
import { shotDirectory, shotName, shotScales, shotsFor, themes } from '../shared/shots'

describe('shotName', () => {
  it('names a picture by locale, theme and width', () => {
    expect(shotName('de-DE', 'dark', 2)).toBe('task-de-DE-dark-2560.webp')
  })
})

describe('shotsFor', () => {
  it('returns the light and the dark picture of the locale with both sizes', () => {
    const shots = shotsFor('de-DE')
    expect(shots.light.src).toBe('/screenshots/task-de-DE-light-1280.webp')
    expect(shots.dark.srcset).toBe(
      '/screenshots/task-de-DE-dark-1280.webp 1280w, /screenshots/task-de-DE-dark-2560.webp 2560w',
    )
  })
})

describe('the committed pictures', () => {
  it('exist for every locale, theme and size, so no build ships a broken picture', () => {
    const directory = fileURLToPath(new URL(`../public/${shotDirectory}`, import.meta.url))
    const missing = locales.flatMap((locale) =>
      themes.flatMap((theme) =>
        shotScales
          .map((scale) => shotName(locale, theme, scale))
          .filter((name) => !existsSync(join(directory, name))),
      ),
    )
    expect(missing, 'run task landing:screenshots').toEqual([])
  })
})
