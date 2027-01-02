// SPDX-License-Identifier: Elastic-2.0

import { expect, signIn, test } from './fixtures'
import type { Page } from '@playwright/test'

const rootClass = (page: Page) => page.evaluate(() => document.documentElement.className)
const cookie = async (page: Page) =>
  (await page.context().cookies()).find((item) => item.name === 'windkraft_locale')?.value
/** The icon of a button by the name lucide gives its svg. */
const icon = (button: ReturnType<Page['getByRole']>) =>
  button
    .locator('svg')
    .first()
    .evaluate((el) => el.getAttribute('class') ?? '')

test.describe('the signed-in app', () => {
  // 404: the settings page asks for a webhook the person does not have yet.
  test.use({ allowStatuses: [404] })

  test.beforeEach(async ({ context }) => {
    await signIn(context)
  })

  for (const width of [1440, 360]) {
    test(`has no language or color mode control in the top bar at ${width}px`, async ({ page }) => {
      await page.setViewportSize({ width, height: 800 })
      await page.goto('/en-US/tasks')
      await expect(page.getByRole('heading', { name: 'Tasks', level: 1 })).toBeVisible()
      await expect(page.getByRole('button', { name: /^Language:/ })).toHaveCount(0)
      await expect(page.getByRole('button', { name: /^Color mode:/ })).toHaveCount(0)
      await expect(page.getByRole('combobox', { name: 'Language' })).toHaveCount(0)
    })
  }

  test('account: the language switches and the choice is marked', async ({ page }) => {
    await page.goto('/en-US/account')
    const card = page.locator('#appearance')
    await card.getByTitle('Language').click()
    await expect(page.getByRole('menuitemradio', { name: 'English' })).toBeChecked()
    await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
    await expect(page).toHaveURL(/\/de-DE\/account/)
    await expect(card.getByTitle('Sprache')).toContainText('Deutsch')
    await page.getByRole('button', { name: /Kontomenü/ }).click()
    await page.getByRole('menuitem', { name: 'Sprache' }).click()
    await expect(page.getByRole('menuitemradio', { name: 'Deutsch' })).toBeChecked()
    expect(await cookie(page)).toBe('de-DE')
  })

  test('account: the color mode switches, is marked and survives a reload', async ({ page }) => {
    await page.goto('/en-US/account')
    const theme = page.locator('#appearance').getByRole('group', { name: 'Theme' })
    await expect(theme.getByRole('button', { name: 'System' })).toHaveAttribute('aria-pressed', 'true')
    await theme.getByRole('button', { name: 'Dark' }).click()
    expect(await rootClass(page)).toContain('dark')
    await page.reload()
    await page.getByRole('button', { name: 'Account menu' }).click()
    await page.getByRole('menuitem', { name: 'Color mode' }).click()
    await expect(page.getByRole('menuitemradio', { name: 'Dark' })).toBeChecked()
    expect(await rootClass(page)).toContain('dark')
    await page.getByRole('menuitemradio', { name: 'Light' }).click()
    await expect(theme.getByRole('button', { name: 'Light' })).toHaveAttribute('aria-pressed', 'true')
    expect(await rootClass(page)).not.toContain('dark')
  })

  test('account: the color mode survives a reload without idle callbacks', async ({ page }) => {
    // A busy browser can put idle callbacks off until after the reload.
    await page.addInitScript(() => {
      window.requestIdleCallback = () => 0
    })
    await page.goto('/en-US/account')
    const theme = page.locator('#appearance').getByRole('group', { name: 'Theme' })
    await expect(theme.getByRole('button', { name: 'System' })).toHaveAttribute('aria-pressed', 'true')
    await theme.getByRole('button', { name: 'Dark' }).click()
    await expect(page.locator('html')).toHaveClass(/\bdark\b/)
    await page.reload()
    await expect(theme.getByRole('button', { name: 'Dark' })).toHaveAttribute('aria-pressed', 'true')
    await expect(page.locator('html')).toHaveClass(/\bdark\b/)
  })

  test('account menu: language and color mode with the current choice marked', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await page.getByRole('button', { name: 'Account menu' }).click()
    await page.getByRole('menuitem', { name: 'Language' }).click()
    await expect(page.getByRole('menuitemradio', { name: 'English' })).toBeChecked()
    await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
    await expect(page).toHaveURL(/\/de-DE\/tasks/)
    expect(await cookie(page)).toBe('de-DE')

    await page.getByRole('button', { name: /Kontomenü/ }).click()
    await page.getByRole('menuitem', { name: 'Darstellung' }).click()
    await expect(page.getByRole('menuitemradio', { name: 'System' })).toBeChecked()
    await page.getByRole('menuitemradio', { name: 'Dunkel' }).click()
    expect(await rootClass(page)).toContain('dark')
    await page.getByRole('button', { name: /Kontomenü/ }).click()
    await page.getByRole('menuitem', { name: 'Darstellung' }).click()
    await expect(page.getByRole('menuitemradio', { name: 'Dunkel' })).toBeChecked()
  })
})

test.describe('the sign-in page', () => {
  test.use({ allowStatuses: [401] })

  test('has no bar, and two small controls at the top right', async ({ page }) => {
    await page.goto('/en-US/login')
    await expect(page.getByRole('heading', { name: 'Sign in', level: 1 })).toBeVisible()
    await expect(page.getByRole('banner')).toHaveCount(0)
    const language = page.getByRole('button', { name: 'Language: English' })
    const mode = page.getByRole('button', { name: /^Color mode:/ })
    const box = await language.boundingBox()
    expect(box!.y).toBeLessThan(40)
    expect(box!.x + box!.width).toBeGreaterThan(1280 - 120)
    expect((await mode.boundingBox())!.x).toBeGreaterThan(box!.x)
  })

  test('the language control shows the current flag and switches the language', async ({ page }) => {
    await page.goto('/en-US/login')
    const language = page.getByRole('button', { name: 'Language: English' })
    // The flag is decoration and the text beside it is the name of the language.
    await expect(language.locator('svg[aria-hidden="true"]')).toHaveCount(1)
    const english = await language.locator('svg').innerHTML()
    await language.click()
    await expect(page.getByRole('menuitemradio', { name: 'English' })).toBeChecked()
    await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
    await expect(page).toHaveURL(/\/de-DE\/login/)
    const german = page.getByRole('button', { name: 'Sprache: Deutsch' })
    await expect(german).toBeVisible()
    expect(await german.locator('svg').innerHTML()).not.toBe(english)
    expect(await cookie(page)).toBe('de-DE')
    await page.reload()
    await expect(page.getByRole('button', { name: 'Sprache: Deutsch' })).toBeVisible()
  })

  test('the color mode control shows the setting with its own icon and cycles', async ({ page }) => {
    await page.goto('/en-US/login')
    const button = () => page.getByRole('button', { name: /^Color mode:/ })
    const icons: string[] = []
    // System is its own state with its own icon, not the light or dark it resolves to.
    await expect(button()).toHaveAccessibleName('Color mode: System. Switch to Light.')
    icons.push(await icon(button()))
    await button().click()
    await expect(button()).toHaveAccessibleName('Color mode: Light. Switch to Dark.')
    expect(await rootClass(page)).not.toContain('dark')
    icons.push(await icon(button()))
    await button().click()
    await expect(button()).toHaveAccessibleName('Color mode: Dark. Switch to System.')
    expect(await rootClass(page)).toContain('dark')
    icons.push(await icon(button()))
    expect(new Set(icons).size).toBe(3)

    // After a reload the control still shows the stored mode, and the first paint is dark already.
    await page.reload()
    await expect(button()).toHaveAccessibleName('Color mode: Dark. Switch to System.')
    expect(await icon(button())).toBe(icons[2])
    await button().click()
    await expect(button()).toHaveAccessibleName('Color mode: System. Switch to Light.')
    expect(await icon(button())).toBe(icons[0])
  })

  test('the color mode shows in German too', async ({ page }) => {
    await page.goto('/de-DE/login')
    await expect(page.getByRole('button', { name: 'Darstellung: System. Zu Hell wechseln.' })).toBeVisible()
  })
})
