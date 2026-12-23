// SPDX-License-Identifier: Elastic-2.0

import AxeBuilder from '@axe-core/playwright'
import type { Page } from '@playwright/test'
import { apiOrigin, expect, signIn, taskId, test } from './fixtures'

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

const hold = (n: number, by: number[]) =>
  `${apiOrigin}/__mock/hold/${taskId(n)}?by=${by.map(taskId).join(',')}`

async function choose(page: Page, label: string, text: string, option: RegExp) {
  await page.getByRole('combobox', { name: label }).fill(text)
  await page.getByRole('option', { name: option }).click()
}

async function edit(page: Page, n: number) {
  await page.goto(`/en-US/tasks/${taskId(n)}`)
  await page.getByRole('button', { name: 'Edit the task' }).click()
  return page.getByRole('dialog', { name: 'Edit task' })
}

test('a task is made to wait for another one in the dialog, and the link is removed', async ({ page }) => {
  const dialog = await edit(page, 1)
  await choose(page, 'Waits for', '#2', /#2 Fix login redirect/)
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toBeHidden()

  const links = page.getByRole('list', { name: 'Waits for' })
  await expect(links.getByRole('link', { name: /Fix login redirect/ })).toBeVisible()
  const result = await new AxeBuilder({ page }).analyze()
  expect(result.violations.map((v) => v.id)).toEqual([])

  // The page of the other task names this one.
  await links.getByRole('link', { name: /Fix login redirect/ }).click()
  await expect(page.getByRole('list', { name: 'Blocks' })).toContainText('Add cursor pagination')

  await page.goto(`/en-US/tasks/${taskId(1)}`)
  await page.getByRole('button', { name: 'Remove the dependency on task 2' }).click()
  await expect(page.getByRole('list', { name: 'Waits for' })).toBeHidden()
})

test.describe('a cycle', () => {
  test.use({ allowStatuses: [400] })

  test('is refused at the field with its path', async ({ page, request }) => {
    await request.post(hold(2, [1]))
    const dialog = await edit(page, 1)
    await choose(page, 'Waits for', 'login', /#2 Fix login redirect/)
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog).toContainText('These tasks would wait for each other. #1 → #2 → #1')
  })
})

test('a held task says what it waits for and starts anyway', async ({ page, request }) => {
  await request.post(hold(1, [2]))
  await request.post(hold(4, [1]))
  await page.goto(`/en-US/tasks/${taskId(4)}`)
  await expect(page.getByText('Starts by itself when these tasks are done.')).toBeVisible()
  await expect(page.getByText('Proposed by an agent')).toBeVisible()
  await expect(page.locator('p', { hasText: 'Before that:' })).toContainText('#2')

  await page.getByRole('button', { name: 'Start anyway' }).click()
  await expect(page.getByText('Started anyway', { exact: true })).toBeVisible()
  await expect(page.getByText('Starts by itself when these tasks are done.')).toBeHidden()
})

test('the lists name what a task waits for', async ({ page, request }) => {
  await request.post(hold(4, [1, 2, 3, 5]))
  await page.goto('/en-US/tasks')
  await expect(page.getByRole('link', { name: /Choose the pagination/ })).toContainText(
    'Waits for #1, #2, #3 +1',
  )
})

test('the release view names what a task waits for', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/releases`)
  await request.post(hold(4, [2]))
  await page.goto('/en-US/releases?project=0192f0a0-0000-7000-8000-000000000010&release=next')
  await expect(page.getByRole('link', { name: /Choose the pagination/ })).toContainText('Waits for #2')
})

test('a long title stays inside its row on a phone', async ({ page, request }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  // Task 3 gets a title without a break.
  await request.post(`${apiOrigin}/__mock/releases`)
  await request.post(hold(1, [3]))
  await page.goto(`/de-DE/tasks/${taskId(1)}`)
  await expect(page.getByRole('list', { name: 'Wartet auf' })).toContainText('xxxx')
  const overflow = () =>
    page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
  expect(await overflow()).toBeLessThanOrEqual(0)

  await page.getByRole('button', { name: 'Aufgabe bearbeiten' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByRole('list', { name: 'Ausgewählte Aufgaben' })).toContainText('xxxx')
  expect(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
})
