// SPDX-License-Identifier: Elastic-2.0

import type { BrowserContext } from '@playwright/test'
import { expect, signIn, taskId, test } from './fixtures.ts'
import { reviewId } from './mock-reviews.ts'

// The API gives out the address of a task without a language. The app adds the language of the reader.
const path = `/tasks/${taskId(1)}`
const choose = (context: BrowserContext, value: string) =>
  context.addCookies([{ name: 'windkraft_locale', value, url: process.env.E2E_APP_ORIGIN! }])

test.use({ allowStatuses: [401] })

for (const [browser, stored, want] of [
  ['en-US', null, 'en-US'],
  ['de-DE', null, 'de-DE'],
  ['fr-FR', null, 'en-US'],
  ['en-US', 'de-DE', 'de-DE'],
] as const) {
  test.describe(`a task link without a language, browser ${browser}, stored choice ${stored ?? 'none'}`, () => {
    test.use({ locale: browser })

    test(`leads to the task in ${want}`, async ({ page, context }) => {
      await signIn(context)
      if (stored) await choose(context, stored)
      await page.goto(path)
      await expect(page).toHaveURL(new RegExp(`/${want}${path}$`))
      await expect(page.getByRole('heading', { name: 'Add cursor pagination', level: 1 })).toBeVisible()
    })

    test(`leads to the task in ${want} after the sign-in`, async ({ page, context }) => {
      if (stored) await choose(context, stored)
      await page.goto(path)
      await expect(page).toHaveURL(new RegExp(`/${want}/login\\?return_to=`))
      await page
        .getByRole('button', { name: want === 'de-DE' ? 'Mit GitHub anmelden' : 'Sign in with GitHub' })
        .click()
      await expect(page).toHaveURL(new RegExp(`/${want}${path}$`))
    })
  })
}

// A task made from a finding links its usage review the same way.
test.describe('a usage review link without a language', () => {
  test.use({ locale: 'de-DE' })

  test('leads to the review in de-DE', async ({ page, context }) => {
    await signIn(context)
    await page.goto(`/usage/reviews/${reviewId}`)
    await expect(page).toHaveURL(new RegExp(`/de-DE/usage/reviews/${reviewId}$`))
    await expect(page.getByTestId('review-totals')).toBeVisible()
  })
})
