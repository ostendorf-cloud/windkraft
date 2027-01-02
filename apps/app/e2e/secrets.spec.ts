// SPDX-License-Identifier: Elastic-2.0

import type { APIRequestContext, Page } from '@playwright/test'
import { accessibilityFindings, apiOrigin, chooseFromMenu, expect, signIn, test } from './fixtures'

const add = async (request: APIRequestContext, source: string, name = '', task = 0): Promise<string> => {
  const query = new URLSearchParams({ source, name, task: String(task) })
  const answer = await request.post(`${apiOrigin}/__mock/secret?${query}`)
  return ((await answer.json()) as { id: string }).id
}

const row = (page: Page, text: string) =>
  page.getByRole('main').getByRole('listitem').filter({ hasText: text })

const overflow = () => document.documentElement.scrollWidth - document.documentElement.clientWidth

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

test('a caught secret leaves list, heading and badge when a person closes it', async ({ page, request }) => {
  await add(request, 'github_login', '', 1)
  await page.goto('/en-US/inbox')
  await expect(page.getByRole('heading', { name: 'Needs you (3)', level: 1 })).toBeVisible()
  const count = page
    .getByRole('navigation', { name: 'Main navigation' })
    .getByRole('link', { name: /^Inbox/ })
  await expect(count).toContainText('3 items wait for you')
  const secret = row(page, 'GitHub login of workstation')
  await expect(secret).toContainText('Revoke the token on GitHub')
  await expect(secret).toContainText('shop-api')
  await expect(secret.getByRole('link', { name: /Add cursor pagination/ })).toHaveAttribute('href', /task=/)
  // Only a match of a pattern can be no login, so this row has no menu.
  await expect(secret.getByRole('button', { name: /^Actions for / })).toHaveCount(0)

  await secret.getByRole('button', { name: 'Login replaced' }).click()
  await expect(secret).toHaveCount(0)
  await expect(page.getByRole('heading', { name: 'Needs you (2)', level: 1 })).toBeVisible()
  await expect(count).toContainText('2 items wait for you')
})

test('a pattern match without a task can be closed as no real login', async ({ page, request }) => {
  await add(request, 'pattern', 'private key')
  await page.goto('/en-US/inbox')
  const secret = row(page, 'Possible private key on workstation')
  await expect(secret.getByRole('link')).toHaveCount(0)
  await expect(secret.getByRole('button', { name: 'Login replaced' })).toBeVisible()
  await chooseFromMenu(secret, 'Not a real login')
  await expect(secret).toHaveCount(0)
})

test('the overview shows a caught secret and leads to the inbox that closes it', async ({
  page,
  request,
}) => {
  await add(request, 'runner_token')
  await page.goto('/en-US')
  const needsYou = page.getByTestId('overview-needs-you')
  await expect(needsYou).toContainText('Token of the runner workstation')
  await needsYou.getByRole('link', { name: /Token of the runner workstation/ }).click()
  await expect(page).toHaveURL(/\/en-US\/inbox/)
  const secret = row(page, 'Token of the runner workstation')
  await secret.getByRole('button', { name: 'Login replaced' }).click()
  await expect(secret).toHaveCount(0)
})

test.describe('a secret closed in the meantime', () => {
  // The server answers 409 on purpose. The browser logs it.
  test.use({ allowStatuses: [409] })

  test('shows the message and the row goes away', async ({ page, request }) => {
    const id = await add(request, 'github_login')
    await page.goto('/en-US/inbox')
    const secret = row(page, 'GitHub login of workstation')
    await expect(secret).toBeVisible()
    await request.post(`${apiOrigin}/__mock/close-secret/${id}`)
    await secret.getByRole('button', { name: 'Login replaced' }).click()
    await expect(page.getByText('This is not possible in the current state.')).toBeVisible()
    await expect(secret).toHaveCount(0)
  })
})

for (const [locale, title, button, level] of [
  ['en-US', 'Variable', 'Login replaced', 'Notification: urgent'],
  ['de-DE', 'Variable', 'Zugangsdaten ersetzt', 'Benachrichtigung: dringend'],
] as const) {
  for (const scheme of ['light', 'dark'] as const) {
    test(`a long name stays inside the row at 360 pixels, ${locale} ${scheme}`, async ({ page, request }) => {
      await page.setViewportSize({ width: 360, height: 800 })
      await page.emulateMedia({ colorScheme: scheme })
      const name = 'UNBROKEN_NAME_'.repeat(7)
      // With the orchestrator on, the row also says how urgent it is.
      await request.post(`${apiOrigin}/__mock/levels`)
      await add(request, 'variable', name, 1)
      await page.goto(`/${locale}/inbox`)
      const secret = row(page, `${title} ${name}`)
      const close = secret.getByRole('button', { name: button })
      await expect(close).toBeVisible()
      await expect(secret.getByTestId('item-level')).toHaveAttribute('title', level)
      expect(await page.evaluate(overflow)).toBeLessThanOrEqual(0)
      // The buttons stand below the text.
      const text = await secret.getByRole('link').boundingBox()
      expect((await close.boundingBox())!.y).toBeGreaterThanOrEqual(text!.y + text!.height)
      expect(await accessibilityFindings(page)).toEqual([])
    })
  }
}
