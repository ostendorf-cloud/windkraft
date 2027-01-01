// SPDX-License-Identifier: Elastic-2.0

import { accessibilityFindings, apiOrigin, expect, signIn, test } from './fixtures'
import { problem } from './mock-problem.ts'
import { longModel, longTitle } from './mock-orchestrator.ts'

test.beforeEach(async ({ page: _page, context }) => {
  await signIn(context)
})

test.describe('the settings', () => {
  // The mock has no webhook, so the settings page logs its 404.
  test.use({ allowStatuses: [404] })

  test('without an action the page says that the orchestrator is off and leads to the settings', async ({
    page,
    request,
  }) => {
    await request.post(`${apiOrigin}/__mock/orchestrator-off`)
    await page.goto('/en-US/orchestrator')
    await expect(page.getByText('The orchestrator is off.')).toBeVisible()
    expect(await accessibilityFindings(page)).toEqual([])
    await expect(page.getByRole('link', { name: 'Open settings' })).toHaveAttribute(
      'href',
      '/en-US/settings?tab=orchestrator#orchestrator',
    )
    await page.getByRole('link', { name: 'Open settings' }).click()

    await page.getByLabel('Mode', { exact: true }).selectOption('external')
    await page.getByRole('button', { name: 'Create token' }).click()
    await expect(page.getByRole('textbox', { name: 'Token' })).toHaveValue(/^wko_/)
    await page.getByRole('button', { name: 'I have copied it' }).click()
    await expect(page.getByRole('button', { name: 'Revoke token' })).toBeVisible()
    await page.getByLabel('Approve plans and send them back').selectOption('ask')
    await expect(page.getByLabel('Approve plans and send them back')).toHaveValue('ask')
    await expect(page.getByText('Ask first, fixed')).toBeVisible()
    const others = page.getByLabel('Start tasks that others put into the backlog')
    await expect(others).toHaveValue('ask')
    await others.selectOption('alone')
    await expect(others).toHaveValue('alone')
    await expect(page.getByRole('dialog')).toHaveCount(0)
    expect(await accessibilityFindings(page)).toEqual([])
  })
})

test('a person accepts a proposal and takes an action back', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/orchestrator`)
  await page.goto('/en-US/inbox')
  await page.getByRole('link', { name: 'Orchestrator 1 proposal waits for you' }).click()
  await expect(page).toHaveURL(/\/en-US\/orchestrator$/)
  const proposals = page.getByRole('region', { name: 'Waiting for you' })
  await expect(proposals).toContainText('runs: 20')
  await expect(proposals).toContainText('<b>Not markup</b>')
  expect(await accessibilityFindings(page)).toEqual([])
  await proposals.getByRole('button', { name: 'Accept proposal' }).click()
  await expect(proposals).toHaveCount(0)

  const log = page.getByRole('region', { name: 'Log' })
  await log.getByRole('button', { name: 'Take back action' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: 'Take back action' }).click()
  await expect(dialog.getByText('This field is required.')).toBeVisible()
  await dialog.getByLabel('What the agent should do differently').fill('Name the docs.')
  await dialog.getByRole('button', { name: 'Take back action' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(log).toContainText('Name the docs.')

  await page.getByLabel('State').selectOption('taken_back')
  await expect(page).toHaveURL(/state=taken_back/)
  await expect(log.getByRole('article')).toHaveCount(1)
})

test.describe('a take-back the server refuses', () => {
  // The server answers 409 on purpose. The browser logs it.
  test.use({ allowStatuses: [409] })

  test('says why in words, not with the code', async ({ page, request }) => {
    await request.post(`${apiOrigin}/__mock/orchestrator`)
    await page.goto('/en-US/orchestrator')
    await page
      .getByRole('region', { name: 'Waiting for you' })
      .getByRole('button', { name: 'Accept proposal' })
      .click()
    await page.route(`${apiOrigin}/v1/orchestrator/log/*/take-back`, (route) =>
      route.request().method() === 'POST'
        ? route.fulfill({
            status: 409,
            contentType: 'application/problem+json',
            headers: {
              'Access-Control-Allow-Origin': new URL(page.url()).origin,
              'Access-Control-Allow-Credentials': 'true',
            },
            body: JSON.stringify({
              ...problem(409, 'invalid_state', 'round_finished').body,
              title: 'The action cannot be taken back',
            }),
          })
        : route.fallback(),
    )
    const log = page.getByRole('region', { name: 'Log' })
    await log.getByRole('button', { name: 'Take back action' }).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByLabel('What the agent should do differently').fill('Name the docs.')
    await dialog.getByRole('button', { name: 'Take back action' }).click()
    await expect(dialog.getByRole('alert')).toContainText(
      'The round ended and its cost is spent, so the action stays.',
    )
    await expect(dialog).not.toContainText('round_finished')
  })
})

test('a long title stays inside the page on a phone, in both languages', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/orchestrator`)
  await page.setViewportSize({ width: 360, height: 740 })
  for (const [locale, heading] of [
    ['en-US', 'Waiting for you'],
    ['de-DE', 'Wartet auf dich'],
  ]) {
    await page.goto(`/${locale}/orchestrator`)
    await expect(page.getByRole('heading', { name: heading })).toBeVisible()
    await expect(page.getByRole('link', { name: `#7 ${longTitle}` }).first()).toBeVisible()
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBe(0)
    expect(await accessibilityFindings(page)).toEqual([])
  }
})

test('a person accepts a round of opinions and takes it back while it runs', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/opinion-proposals`)
  await page.setViewportSize({ width: 360, height: 740 })
  await page.goto('/en-US/orchestrator')
  const proposals = page.getByRole('region', { name: 'Waiting for you' })
  await expect(proposals).toContainText(longModel)
  await expect(proposals).toContainText('provider: codex, thinking: high')
  await expect(proposals).toContainText('Runs at most')
  await expect(proposals).toContainText('6')
  const overflow = () =>
    page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
  expect(await overflow()).toBe(0)
  expect(await accessibilityFindings(page)).toEqual([])

  const log = page.getByRole('region', { name: 'Log' })
  await expect(log).toContainText('The round ended and its cost is spent')
  await expect(log.getByRole('button', { name: 'Take back action' })).toHaveCount(0)
  await proposals.getByRole('button', { name: 'Accept proposal' }).click()
  await expect(proposals).toHaveCount(0)
  await log.getByRole('button', { name: 'Take back action' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog).toContainText('The round is canceled.')
  await dialog.getByRole('button', { name: 'Take back action' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(log).toContainText('Taken back')

  await page.goto('/de-DE/orchestrator')
  await expect(page.getByRole('region', { name: 'Protokoll' })).toContainText('weil die Runde fertig ist')
  await expect(page.getByRole('region', { name: 'Protokoll' })).toContainText('Höchstzahl der Läufe')
  expect(await overflow()).toBe(0)
})

test('the dialog says what taking back a park and a start does', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/backlog-entries`)
  for (const [locale, region, button, cancel, park, start] of [
    [
      'en-US',
      'Log',
      'Take back action',
      'Cancel',
      'The task starts again, and a new run can begin.',
      'The task goes back to the backlog, and a running run stops.',
    ],
    [
      'de-DE',
      'Protokoll',
      'Aktion zurücknehmen',
      'Abbrechen',
      'Die Aufgabe startet wieder, sodass ein neuer Lauf beginnen kann.',
      'Die Aufgabe geht zurück ins Backlog, und ein laufender Lauf wird gestoppt.',
    ],
  ] as const) {
    await page.goto(`/${locale}/orchestrator`)
    const buttons = page.getByRole('region', { name: region }).getByRole('button', { name: button })
    await expect(buttons).toHaveCount(2)
    // The log lists the park first.
    for (const [index, text] of [park, start].entries()) {
      await buttons.nth(index).click()
      const dialog = page.getByRole('dialog')
      await expect(dialog).toContainText(text)
      await dialog.getByRole('button', { name: cancel }).click()
      await expect(dialog).toHaveCount(0)
    }
  }
})

for (const scheme of ['light', 'dark'] as const) {
  test(`the page and its dialog have enough contrast in the ${scheme} theme`, async ({ page, request }) => {
    await request.post(`${apiOrigin}/__mock/orchestrator`)
    await page.emulateMedia({ colorScheme: scheme })
    await page.goto('/en-US/orchestrator')
    await expect(page.getByRole('region', { name: 'Waiting for you' })).toBeVisible()
    await expect(page.locator('html')).toHaveClass(scheme === 'dark' ? /dark/ : /^(?!.*dark)/)
    expect(await accessibilityFindings(page)).toEqual([])
    await page.getByRole('button', { name: 'Decline proposal' }).click()
    const dialog = page.getByRole('dialog')
    await expect(dialog).toBeVisible()
    expect(await accessibilityFindings(page)).toEqual([])
  })
}

test.describe('steering projects and runners', () => {
  // The mock has no webhook, so the settings page logs its 404.
  test.use({ allowStatuses: [404] })

  for (const [locale, scheme, region, kinds, ask, texts] of [
    [
      'en-US',
      'light',
      'Waiting for you',
      [
        'Choose the workflow and priority group of a project',
        'Pause and resume runners and change their slots',
      ],
      'ask',
      ['Steps of a person that go away', 'Approve plan', 'Default', 'Takes work', 'Slots: claude · personal'],
    ],
    [
      'de-DE',
      'dark',
      'Wartet auf dich',
      [
        'Workflow und Prioritätsgruppe eines Projekts wählen',
        'Runner pausieren und fortsetzen und ihre Slots ändern',
      ],
      'ask',
      ['Schritte einer Person, die wegfallen', 'Approve plan', 'Default', 'Nimmt Arbeit an', 'nein'],
    ],
  ] as const) {
    test(`a switch and a runner change say what they change, ${locale} ${scheme}`, async ({
      page,
      request,
    }) => {
      await request.post(`${apiOrigin}/__mock/steering-proposals`)
      await page.setViewportSize({ width: 360, height: 740 })
      await page.emulateMedia({ colorScheme: scheme })
      const overflow = () =>
        page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
      await page.goto(`/${locale}/orchestrator`)
      const proposals = page.getByRole('region', { name: region })
      for (const text of texts) await expect(proposals).toContainText(text)
      // The project and the runner have no task, so their names stand under the title.
      await expect(proposals.getByText(longTitle, { exact: true })).toBeVisible()
      await expect(proposals.getByText(longModel, { exact: true })).toBeVisible()
      expect(await overflow()).toBe(0)
      expect(await accessibilityFindings(page)).toEqual([])

      // The row of the inbox names them too.
      await page.goto(`/${locale}/inbox`)
      await expect(page.getByRole('link', { name: new RegExp(longTitle) })).toBeVisible()
      await expect(page.getByRole('link', { name: new RegExp(longModel) })).toBeVisible()
      expect(await overflow()).toBe(0)

      await page.goto(`/${locale}/settings?tab=orchestrator`)
      for (const kind of kinds) await expect(page.getByLabel(kind)).toHaveValue(ask)
      await page.getByLabel(kinds[0]).selectOption('never')
      await expect(page.getByLabel(kinds[0])).toHaveValue('never')
    })
  }
})
