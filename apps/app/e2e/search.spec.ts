// SPDX-License-Identifier: Elastic-2.0

import AxeBuilder from '@axe-core/playwright'
import type { Page } from '@playwright/test'
import { expect, signIn, test } from './fixtures'

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

const field = (page: Page) => page.getByRole('searchbox', { name: 'Search' })
const row = (page: Page, title: string) => page.getByRole('link', { name: new RegExp(title) })

async function expectAccessible(page: Page) {
  const result = await new AxeBuilder({ page }).analyze()
  expect(result.violations.map((v) => v.id)).toEqual([])
}

test('a search finds a finished task, lives in the URL and the back key leaves it', async ({ page }) => {
  await page.goto('/en-US/tasks')
  await expect(row(page, 'Add cursor pagination')).toBeVisible()
  await field(page).pressSequentially('release')
  await expect(page).toHaveURL(/\?q=release$/)
  await expect(row(page, 'Ship the release')).toBeVisible()
  await expect(row(page, 'Add cursor pagination')).toBeHidden()

  await page.reload()
  await expect(field(page)).toHaveValue('release')
  await expect(row(page, 'Ship the release')).toBeVisible()

  await page.goto('/en-US/tasks')
  await field(page).pressSequentially('login')
  await expect(page).toHaveURL(/q=login/)
  await page.goBack()
  await expect(page).not.toHaveURL(/q=/)
  await expect(field(page)).toHaveValue('')
  await expect(row(page, 'Add cursor pagination')).toBeVisible()
  await page.goForward()
  await expect(field(page)).toHaveValue('login')
})

test('the task with the number comes first', async ({ page }) => {
  await page.goto('/en-US/tasks')
  await field(page).fill('#3')
  await expect(page).toHaveURL(/q=(%23|#)3/)
  await expect(page.getByRole('link', { name: /#\d+/ }).first()).toContainText('Plan the export')
})

test('the keyboard alone searches and clears', async ({ page }) => {
  await page.goto('/en-US/tasks')
  await expect(row(page, 'Add cursor pagination')).toBeVisible()
  await field(page).focus()
  await page.keyboard.type('login')
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(/q=login/)
  await expect(row(page, 'Add cursor pagination')).toBeHidden()
  await page.keyboard.press('Escape')
  await expect(page).not.toHaveURL(/q=/)
  await expect(field(page)).toHaveValue('')
  await expect(field(page)).toBeFocused()
  await expect(row(page, 'Add cursor pagination')).toBeVisible()
})

test('matches that the filters hide are counted and can be shown', async ({ page }) => {
  await page.goto('/en-US/tasks?state=open')
  await field(page).fill('release')
  await expect(page.getByRole('heading', { name: 'Tasks', level: 1 })).toBeVisible()
  await expect(page.getByText('No matching task')).toBeVisible()
  await expect(page.getByRole('status').filter({ hasText: 'match' })).toContainText(
    '1 more match is hidden by the filters.',
  )
  await expectAccessible(page)

  await page.getByRole('button', { name: 'Show them' }).click()
  await expect(page).not.toHaveURL(/state=/)
  await expect(page).toHaveURL(/q=release/)
  await expect(row(page, 'Ship the release')).toBeVisible()
  await page.goBack()
  await expect(page).toHaveURL(/state=open/)
  await expect(page.getByRole('button', { name: 'Show them' })).toBeVisible()

  // The note also shows next to the matches that pass the filters.
  await field(page).fill('the')
  await expect(row(page, 'Unblock the build')).toBeVisible()
  await expect(page.getByRole('status').filter({ hasText: 'match' })).toContainText('hidden by the filters.')
  await expectAccessible(page)
})

test('the board shrinks to the matches and links to the others', async ({ page }) => {
  await page.goto('/en-US/board')
  await field(page).fill('login')
  const attention = page.getByRole('region', { name: 'Needs attention' })
  await expect(attention.getByRole('link', { name: /Fix login redirect/ })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Plan' }).getByRole('link')).toHaveCount(0)

  await field(page).fill('release')
  await expect(page.getByText('No matching task')).toBeVisible()
  await expect(page.getByRole('status').filter({ hasText: 'match' })).toContainText(
    '1 more match is outside this board.',
  )
  await expectAccessible(page)
  await page.getByRole('link', { name: 'Show them in the task list' }).click()
  await expect(page).toHaveURL(/\/en-US\/tasks\?q=release/)
  await expect(field(page)).toHaveValue('release')
  await expect(row(page, 'Ship the release')).toBeVisible()
})

test('a long search stays inside a phone, in German', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 })
  for (const path of ['/de-DE/tasks', '/de-DE/board']) {
    await page.goto(`${path}?q=${'x'.repeat(150)}`)
    await expect(page.getByText('Keine passende Aufgabe')).toBeVisible()
    await expect(page.getByRole('searchbox', { name: 'Suche' })).toBeVisible()
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
  }
})

test('the Running filter combines with a search', async ({ page }) => {
  await page.goto('/en-US/tasks?state=running&q=the')
  await expect(row(page, 'Add cursor pagination')).toBeVisible()
  await expect(row(page, 'Unblock the build')).toBeHidden()
  await page.getByRole('button', { name: 'Show them' }).click()
  await expect(page).not.toHaveURL(/state=/)
  await expect(row(page, 'Unblock the build')).toBeVisible()
})
