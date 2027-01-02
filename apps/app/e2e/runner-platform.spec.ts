// SPDX-License-Identifier: Elastic-2.0

import type { Page } from '@playwright/test'
import { accessibilityFindings, apiOrigin, expect, signIn, test } from './fixtures'

const name = `build-${'x'.repeat(100)}`

// The first item of a list of the mock is changed on the way: a long name and the platform.
async function withPlatform(page: Page, list: 'runners' | 'hosts', platform: string | null) {
  await page.route(`${apiOrigin}/v1/${list}?*`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    Object.assign(body.items[0], { name, platform })
    body.items.length = 1
    await route.fulfill({ response, json: body })
  })
}

const texts = {
  'en-US': { wsl: 'Runs on WSL', kubernetes: 'Runs on Kubernetes', linux: 'Runs on Linux' },
  'de-DE': { wsl: 'Läuft unter WSL', kubernetes: 'Läuft auf Kubernetes', linux: 'Läuft unter Linux' },
}

// The file each theme shows. WSL has a symbol and no file.
const files = {
  wsl: { light: null, dark: null },
  kubernetes: { light: 'kubernetes-light.svg', dark: 'kubernetes-dark.svg' },
  linux: { light: 'linux.svg', dark: 'linux.svg' },
}

for (const list of ['runners', 'hosts'] as const) {
  for (const [locale, text] of Object.entries(texts)) {
    for (const colorScheme of ['light', 'dark'] as const) {
      for (const platform of ['wsl', 'kubernetes', 'linux'] as const) {
        test(`the platform on ${list}, ${platform}, ${locale}, ${colorScheme}`, async ({ context, page }) => {
          await signIn(context)
          await withPlatform(page, list, platform)
          await page.emulateMedia({ colorScheme })
          await page.setViewportSize({ width: 360, height: 740 })
          await page.goto(`/${locale}/${list}`)

          const heading = page.getByRole('heading', { level: 2, name, exact: true })
          const card = page.getByRole('listitem').filter({ has: heading })
          // A runner keeps it in its details.
          if (list === 'runners') {
            await card.getByRole('button', { name: /^(Actions for|Aktionen für) / }).click()
            await page.getByRole('menuitem', { name: /^(Show details|Details zeigen)$/ }).click()
          }
          const logo = card.getByRole('img', { name: text[platform], exact: true })
          await expect(logo).toBeVisible()
          await expect(logo).toHaveAttribute('title', text[platform])

          const file = files[platform][colorScheme]
          const shown = logo.locator('img:visible')
          if (file) {
            await expect(shown).toHaveCount(1)
            await expect(shown).toHaveAttribute('src', new RegExp(`platforms/${file}$`))
            await expect
              .poll(() => shown.evaluate((img: HTMLImageElement) => img.naturalWidth))
              .toBeGreaterThan(0)
          } else {
            await expect(logo.locator('svg')).toBeVisible()
          }

          // The logo of a host is beside the first line of its name, which wraps.
          if (list === 'hosts') {
            const lineHeight = await heading.evaluate((el) => parseFloat(getComputedStyle(el).lineHeight))
            const title = (await heading.boundingBox())!
            const box = (await logo.boundingBox())!
            expect(title.height).toBeGreaterThan(lineHeight * 1.5)
            expect(box.x + box.width).toBeLessThanOrEqual(title.x)
            expect(Math.abs(box.y + box.height / 2 - (title.y + lineHeight / 2))).toBeLessThanOrEqual(2)
          }

          expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
          expect(await accessibilityFindings(page, 'li:has([data-platform])')).toEqual([])
        })
      }
    }
  }

  test(`no logo on ${list} without a platform`, async ({ context, page }) => {
    await signIn(context)
    await withPlatform(page, list, null)
    await page.goto(`/en-US/${list}`)

    await expect(page.getByRole('heading', { level: 2, name, exact: true })).toBeVisible()
    await expect(page.locator('[data-platform]')).toHaveCount(0)
  })
}
