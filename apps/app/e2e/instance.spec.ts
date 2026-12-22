// SPDX-License-Identifier: Elastic-2.0

import AxeBuilder from '@axe-core/playwright'
import type { APIRequestContext, Page } from '@playwright/test'
import { apiOrigin, expect, signIn, test } from './fixtures'

const phone = { width: 360, height: 740 }
const longLabel = 'W'.repeat(20)

async function label(request: APIRequestContext, text: string, color = 'orange') {
  await request.post(`${apiOrigin}/__mock/instance?label=${encodeURIComponent(text)}&color=${color}`)
}

/** The badge lies inside its row and the page does not scroll sideways. */
async function expectBadgeFits(page: Page) {
  const badge = page.getByTestId('instance-badge')
  await expect(badge).toBeVisible()
  const overflow = await badge.evaluate((element) => {
    const row = element.parentElement!
    return [
      Math.max(0, element.getBoundingClientRect().right - row.getBoundingClientRect().right),
      row.scrollWidth - row.clientWidth,
      document.documentElement.scrollWidth - document.documentElement.clientWidth,
    ]
  })
  expect(overflow).toEqual([0, 0, 0])
}

async function expectAccessible(page: Page) {
  const result = await new AxeBuilder({ page }).analyze()
  expect(result.violations.map((v) => v.id)).toEqual([])
}

test.describe('without a session', () => {
  test.use({ allowStatuses: [401] })

  test('the sign-in page shows the label in its color and in the tab', async ({ page, request }) => {
    await label(request, 'stage')
    await page.goto('/en-US/login')
    const badge = page.getByTestId('instance-badge')
    await expect(badge).toHaveText('stage')
    await expect(badge).toHaveCSS('background-color', 'rgb(249, 115, 22)')
    await expect(page).toHaveTitle('stage · Sign in - windkraft')
    await expectAccessible(page)
  })

  test('an older server that answers 401 leaves the sign-in page where it is', async ({ page, request }) => {
    await request.post(`${apiOrigin}/__mock/instance?status=401`)
    const answer = page.waitForResponse((response) => response.url().endsWith('/v1/instance'))
    await page.goto('/en-US/login?return_to=%2Fen-US%2Ftasks')
    expect((await answer).status()).toBe(401)
    await expect(page.getByRole('button', { name: 'Sign in with GitHub' })).toBeVisible()
    await expect(page).toHaveURL(/\/en-US\/login\?return_to=(%2F|\/)en-US(%2F|\/)tasks$/)
    await expect(page).toHaveTitle('Sign in - windkraft')
    await expect(page.getByTestId('instance-badge')).toHaveCount(0)
  })
})

test.describe('with a session', () => {
  test.beforeEach(async ({ context }) => signIn(context))

  test('the sidebar and the tab name the instance', async ({ page, request }) => {
    await label(request, 'dev', 'blue')
    await page.goto('/en-US/inbox')
    const sidebar = page.getByRole('complementary', { name: 'Sidebar' })
    await expect(sidebar.getByTestId('instance-badge')).toHaveText('dev')
    await expect(page).toHaveTitle('dev · Inbox - windkraft')
  })

  for (const colorScheme of ['light', 'dark'] as const) {
    test(`a label of 20 characters stays inside its row on a phone, ${colorScheme}`, async ({
      page,
      request,
    }) => {
      await page.emulateMedia({ colorScheme })
      await page.setViewportSize(phone)
      await label(request, longLabel)
      await page.goto('/en-US/inbox')
      await expectBadgeFits(page)
      await page.getByRole('button', { name: 'Open or close the navigation' }).click()
      await expect(page.getByRole('dialog').getByTestId('instance-badge')).toBeVisible()
    })
  }

  test('without a label there is no badge and the tab is unchanged', async ({ page }) => {
    const answer = page.waitForResponse((response) => response.url().endsWith('/v1/instance'))
    await page.goto('/en-US/inbox')
    await answer
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
    await expect(page.getByTestId('instance-badge')).toHaveCount(0)
    await expect(page).toHaveTitle('Inbox - windkraft')
  })
})

test.describe('without a session on a phone', () => {
  test.use({ allowStatuses: [401] })

  test('a label of 20 characters fits on the sign-in page', async ({ page, request }) => {
    await page.setViewportSize(phone)
    await label(request, longLabel)
    await page.goto('/en-US/login')
    await expectBadgeFits(page)
  })
})
