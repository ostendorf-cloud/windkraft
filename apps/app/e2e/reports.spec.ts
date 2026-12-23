// SPDX-License-Identifier: Elastic-2.0

import AxeBuilder from '@axe-core/playwright'
import type { Page } from '@playwright/test'
import { apiOrigin, expect, signIn, taskId, test } from './fixtures'

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

const close = (again: number, original: number) =>
  `${apiOrigin}/__mock/duplicate/${taskId(again)}?of=${taskId(original)}`

const texts = [
  {
    locale: 'en-US',
    count: 'Reported 2 times',
    duplicateOf: 'Duplicate of',
    reopen: 'Reopen',
    note: 'Another task found this again:',
  },
  {
    locale: 'de-DE',
    count: '2-mal gemeldet',
    duplicateOf: 'Duplikat von',
    reopen: 'Wieder öffnen',
    note: 'Eine andere Aufgabe hat das erneut gefunden:',
  },
] as const

async function expectAccessible(page: Page) {
  const result = await new AxeBuilder({ page }).analyze()
  expect(result.violations.map((v) => v.id)).toEqual([])
}

for (const text of texts) {
  for (const scheme of ['light', 'dark'] as const) {
    test(`a duplicate and its original link to each other, ${text.locale}, ${scheme}`, async ({
      page,
      request,
    }) => {
      await page.emulateMedia({ colorScheme: scheme })
      await request.post(close(4, 2))

      await page.goto(`/${text.locale}/tasks`)
      await expect(page.getByRole('link', { name: /Fix login redirect/ })).toContainText(text.count)

      await page.goto(`/${text.locale}/tasks/${taskId(2)}`)
      const reported = page.getByRole('list', { name: text.count })
      await expect(reported.getByRole('link', { name: /#4/ })).toBeVisible()
      await expect(page.getByText(text.note)).toBeVisible()
      await expectAccessible(page)

      await reported.getByRole('link', { name: /#4/ }).click()
      const original = page.getByRole('list', { name: text.duplicateOf })
      await expect(original.getByRole('link', { name: /#2 Fix login redirect/ })).toBeVisible()
      await expectAccessible(page)

      await page.getByRole('button', { name: text.reopen }).click()
      await expect(original).toBeHidden()
      await expect(page.getByRole('button', { name: text.reopen })).toBeHidden()
      await page.goto(`/${text.locale}/tasks/${taskId(2)}`)
      await expect(page.getByRole('heading', { name: 'Fix login redirect' })).toBeVisible()
      await expect(page.getByRole('list', { name: text.count })).toBeHidden()
    })
  }
}

test('a long title stays inside its row on a phone', async ({ page, request }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  // Task 3 gets a title without a break.
  await request.post(`${apiOrigin}/__mock/releases`)
  await request.post(close(3, 2))
  await request.post(close(4, 3))

  for (const path of [`/de-DE/tasks/${taskId(2)}`, `/de-DE/tasks/${taskId(3)}`, '/de-DE/tasks']) {
    await page.goto(path)
    await expect(page.getByText(/x{40}/).first()).toBeVisible()
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBe(0)
  }
})
