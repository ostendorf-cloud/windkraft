// SPDX-License-Identifier: Elastic-2.0

import { accessibilityFindings, apiOrigin, expect, signIn, taskId, test } from './fixtures'

test.beforeEach(async ({ page: _page, context }) => {
  await signIn(context)
})

const overflow = (page: import('@playwright/test').Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)

test('a person holds a waiting item and ends the hold', async ({ page }) => {
  await page.goto(`/en-US/tasks/${taskId(3)}`)
  await page.getByRole('button', { name: 'Hold', exact: true }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: 'Hold', exact: true }).click()
  await expect(dialog.getByText('This field is required.')).toBeVisible()
  await dialog.getByLabel('Reason').fill('Waits for the release.')
  await dialog.getByRole('button', { name: 'Hold', exact: true }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByTestId('task-hold')).toContainText('Waits for the release.')

  await page.goto('/en-US/inbox')
  await expect(page.getByText('Held: Waits for the release.')).toBeVisible()

  await page.goto(`/en-US/tasks/${taskId(3)}`)
  await page.getByRole('button', { name: 'End hold' }).click()
  await expect(page.getByTestId('task-hold')).toBeHidden()
})

for (const [locale, scheme, words] of [
  [
    'en-US',
    'light',
    {
      hold: 'Hold',
      reason: 'Reason',
      row: 'Held: ',
      until: 'Until this task is done',
      line: /^Until #\d+ is done$/,
    },
  ],
  [
    'de-DE',
    'dark',
    {
      hold: 'Zurückstellen',
      reason: 'Grund',
      row: 'Zurückgestellt: ',
      until: 'Bis diese Aufgabe erledigt ist',
      line: /^Bis #\d+ erledigt ist$/,
    },
  ],
] as const) {
  test(`a reason of 500 characters stays inside a phone, ${locale} ${scheme}`, async ({ page }) => {
    const reason = 'x'.repeat(500)
    await page.setViewportSize({ width: 360, height: 740 })
    await page.emulateMedia({ colorScheme: scheme })
    await page.goto(`/${locale}/tasks/${taskId(3)}`)
    await page.getByRole('button', { name: words.hold, exact: true }).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByLabel(words.reason).fill(reason)
    await dialog.getByRole('combobox', { name: words.until }).click()
    await dialog.page().getByRole('option').first().click()
    await dialog.getByRole('button', { name: words.hold, exact: true }).click()
    await expect(dialog).toBeHidden()
    await expect(page.getByTestId('task-hold')).toContainText(reason)
    expect(await overflow(page)).toBe(0)
    await page.goto(`/${locale}/inbox`)
    await expect(page.getByText(words.row + reason)).toBeVisible()
    // The reason is cut after two lines: the awaited task has a line of its own.
    await expect(page.getByText(words.line)).toBeInViewport()
    expect(await overflow(page)).toBe(0)
    expect(await accessibilityFindings(page)).toEqual([])
  })
}

for (const [locale, scheme, words] of [
  [
    'en-US',
    'light',
    {
      hold: 'Hold',
      end: 'End hold',
      reason: 'Reason',
      row: 'Held: ',
      text: 'The orchestrator does not start it while it is held.',
    },
  ],
  [
    'de-DE',
    'dark',
    {
      hold: 'Zurückstellen',
      end: 'Zurückstellung beenden',
      reason: 'Grund',
      row: 'Zurückgestellt: ',
      text: 'Solange sie zurückgestellt ist, startet der Orchestrator sie nicht.',
    },
  ],
] as const) {
  test(`a person holds a task of the backlog on a phone, ${locale} ${scheme}`, async ({ page }) => {
    const reason = 'x'.repeat(500)
    await page.setViewportSize({ width: 360, height: 740 })
    await page.emulateMedia({ colorScheme: scheme })
    await page.goto(`/${locale}/tasks/${taskId(3)}`)
    const parked = await page.request.post(`${apiOrigin}/v1/tasks/${taskId(3)}/defer`)
    expect(parked.status()).toBe(200)
    await page.reload()
    await page.getByRole('button', { name: words.hold, exact: true }).click()
    const dialog = page.getByRole('dialog')
    await expect(dialog).toContainText(words.text)
    await dialog.getByLabel(words.reason).fill(reason)
    await dialog.getByRole('button', { name: words.hold, exact: true }).click()
    await expect(dialog).toBeHidden()
    await expect(page.getByTestId('task-hold')).toContainText(reason)
    expect(await overflow(page)).toBe(0)
    expect(await accessibilityFindings(page)).toEqual([])
    await page.goto(`/${locale}/tasks`)
    await expect(page.getByText(words.row + reason)).toBeVisible()
    expect(await overflow(page)).toBe(0)

    await page.goto(`/${locale}/tasks/${taskId(3)}`)
    await page.getByRole('button', { name: words.end }).click()
    await expect(page.getByTestId('task-hold')).toBeHidden()
  })
}

test('the pages say that the orchestrator does not react', async ({ page, request }) => {
  // It walks through many pages in one test.
  test.slow()
  await request.post(`${apiOrigin}/__mock/silent`)
  const notices = page.getByTestId('orchestrator-not-reacting').filter({ visible: true })
  for (const [locale, title, short] of [
    ['en-US', 'The orchestrator does not react', 'Orchestrator does not react'],
    ['de-DE', 'Der Orchestrator reagiert nicht', 'Orchestrator reagiert nicht'],
  ] as const) {
    await page.setViewportSize({ width: 360, height: 740 })
    for (const path of ['inbox', 'chat', 'orchestrator', 'tasks']) {
      await page.goto(`/${locale}/${path}`)
      await expect(notices).toHaveCount(1)
      await expect(notices).toContainText(title)
      await expect(page.getByTestId('status-orchestrator')).toBeHidden()
      expect(await overflow(page)).toBe(0)
    }
    expect(await accessibilityFindings(page)).toEqual([])
    // An open item covers the list and its notice, so the panel has one too.
    await page.goto(`/${locale}/inbox?task=${taskId(3)}`)
    await expect(page.getByTestId('side-panel').getByTestId('orchestrator-not-reacting')).toBeVisible()
    await page.setViewportSize({ width: 1280, height: 800 })
    await page.goto(`/${locale}/tasks`)
    await expect(page.getByTestId('status-orchestrator')).toBeVisible()
    await expect(page.getByTestId('status-orchestrator')).toHaveText(short)
    await expect(notices).toHaveCount(0)
  }
  await request.post(`${apiOrigin}/__mock/silent?cause=daily_limit`)
  await page.goto('/en-US/orchestrator')
  await expect(page.getByTestId('orchestrator-not-reacting')).toContainText('daily cost limit')
})

test.describe('the settings', () => {
  // The mock has no webhook, so the settings page logs its 404.
  test.use({ allowStatuses: [404] })

  test('a person sets the minutes without a reaction', async ({ page }) => {
    await page.goto('/en-US/settings?tab=orchestrator')
    const field = page.getByLabel('Minutes without a reaction')
    await expect(field).toHaveValue('60')
    await field.fill('15')
    await field.press('Enter')
    await expect(page.getByText('Orchestrator saved')).toBeVisible()
    await page.reload()
    await expect(field).toHaveValue('15')
  })
})
