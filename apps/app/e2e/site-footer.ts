// SPDX-License-Identifier: Elastic-2.0

import { expect, type Page, type Route } from '@playwright/test'

// Loads a page and holds back its scripts. What the page shows now is what the prerendered HTML
// and the script in the head make of it, before the application runs. The returned function lets
// the application run.
export async function holdScripts(page: Page, url: string) {
  const held: Route[] = []
  // Only the scripts of the build wait. A stylesheet that waits would hold back the scripts after it.
  let released = false
  await page.route('**/_nuxt/*.js', (route) => {
    if (released) void route.continue()
    else held.push(route)
  })
  await page.goto(url, { waitUntil: 'commit' })
  await page.locator('footer').waitFor({ state: 'attached' })
  return async () => {
    released = true
    for (const route of held) await route.continue()
    await page.waitForLoadState('networkidle')
  }
}

export async function expectSiteFooter(page: Page, label: string) {
  const footer = page.locator('footer')
  await expect(footer).toBeVisible()
  const version = process.env.VERSION?.trim()
  const text = footer.locator('span.sr-only + span[aria-hidden="true"]')
  if (version) {
    await expect(footer.getByText(`${label} ${version}`, { exact: true })).toHaveCount(1)
    await expect(text).toBeVisible()
    await expect(text).toHaveText(/^\d+\.\d+\.\d+$/.test(version) ? `v${version}` : version)
  } else {
    await expect(text).toHaveCount(0)
    await expect(footer).not.toContainText(label)
  }
  const configured = process.env.E2E_LEGAL_LINKS === '1'
  for (const path of ['imprint', 'privacy']) {
    const link = footer.locator(`a[href="https://example.test/${path}"]`)
    if (configured) await expect(link).toBeVisible()
    else await expect(link).toHaveCount(0)
  }
}
