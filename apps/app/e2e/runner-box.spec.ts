// SPDX-License-Identifier: Elastic-2.0

import type { Page } from '@playwright/test'
import { apiOrigin, expect, signIn, test } from './fixtures'

const name = `build-${'x'.repeat(100)}`
const reason = `bubblewrap cannot build a box: ${'y'.repeat(200)}`

// The mock runner runs its agents in a box: the answers of the API are changed on the way.
async function withRunner(page: Page, change: object) {
  await page.route(`${apiOrigin}/v1/runners?*`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    Object.assign(body.items[0], { name, version: '0.7.1', boundary: undefined, ...change })
    await route.fulfill({ response, json: body })
  })
}

const texts = {
  'en-US': {
    off: 'Agents run without a box',
    offText: 'can read the logins of the runner',
    unavailable: 'This runner refuses runs',
    earlier: 'This runner is of an earlier release.',
    link: 'Upgrade guide',
  },
  'de-DE': {
    off: 'Agenten laufen ohne Box',
    offText: 'können die Zugangsdaten des Runners lesen',
    unavailable: 'Dieser Runner lehnt Läufe ab',
    earlier: 'Dieser Runner stammt aus einem früheren Release.',
    link: 'Anleitung zum Upgrade',
  },
}

for (const [locale, text] of Object.entries(texts)) {
  for (const colorScheme of ['light', 'dark'] as const) {
    for (const state of ['off', 'unavailable', 'earlier'] as const) {
      test(`the box of a runner, ${state}, ${locale}, ${colorScheme}`, async ({ context, page }) => {
        await signIn(context)
        await withRunner(page, state === 'earlier' ? {} : { boundary: { state, reason } })
        await page.emulateMedia({ colorScheme })
        await page.setViewportSize({ width: 360, height: 740 })
        await page.goto(`/${locale}/runners`)

        const note = page.getByTestId('runner-box')
        if (state === 'earlier') {
          await expect(note).toContainText(text.earlier)
          await expect(note.getByRole('link', { name: text.link })).toHaveAttribute(
            'href',
            /upgrade$|upgrade\.md$/,
          )
        } else {
          await expect(note).toContainText(text[state])
          await expect(note).toContainText(reason)
          if (state === 'off') await expect(note).toContainText(text.offText)
        }
        expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
        const box = await note.boundingBox()
        expect(box!.x + box!.width).toBeLessThanOrEqual(360)
      })
    }
  }
}
