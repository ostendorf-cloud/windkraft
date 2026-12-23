// SPDX-License-Identifier: Elastic-2.0

import AxeBuilder from '@axe-core/playwright'
import { expect, signIn, test } from './fixtures'

// The server answers 409 and 422 on purpose. The browser logs them.
test.use({ allowStatuses: [409, 422] })

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

test.describe('incoming', () => {
  test('waiting issues show as plain text, and the count is in the navigation', async ({ page }) => {
    await page.goto('/en-US/incoming')
    await expect(page.getByRole('heading', { name: 'Incoming (2 waiting)' })).toBeVisible()
    await expect(page.getByRole('navigation').getByLabel('issues wait for a decision')).toHaveText('2')
    // The title and the text are never HTML.
    await expect(page.getByText('Crash on login <b>now</b>')).toBeVisible()
    await expect(page.getByText('<script>alert(1)</script>', { exact: false })).toBeVisible()
    await expect(page.locator('main b, main script')).toHaveCount(0)
    await expect(page.getByRole('link', { name: /Open the issue/ }).first()).toHaveAttribute(
      'href',
      'https://github.com/example/shop-api/issues/1',
    )
    const results = await new AxeBuilder({ page }).analyze()
    expect(results.violations).toEqual([])
  })

  test('start and ignore decide an item', async ({ page }) => {
    await page.goto('/en-US/incoming')
    await page.getByRole('button', { name: 'Start a task for Add a dark mode' }).click()
    await expect(page.getByText('Task created')).toBeVisible()
    await expect(page.getByText('Add a dark mode')).toBeHidden()
    await page.getByRole('button', { name: 'Ignore Crash on login <b>now</b>' }).click()
    await expect(page.getByText('Issue ignored')).toBeVisible()
    await expect(page.getByText('Nothing waits for you')).toBeVisible()
  })

  test('the filter shows started issues with a link to the task', async ({ page }) => {
    await page.goto('/en-US/incoming?state=started')
    await expect(page.getByText('Update the docs')).toBeVisible()
    await expect(page.getByRole('link', { name: 'Open the task' })).toBeVisible()
    await expect(page.getByRole('button', { name: /Start a task for/ })).toHaveCount(0)
  })
})

test('long unbroken issue text stays inside its card at phone width', async ({ page }) => {
  const word = 'unbroken'.repeat(30)
  await page.route(/\/v1\/incoming\?/, async (route) => {
    const response = await route.fetch()
    const body = JSON.parse(await response.text()) as { items: Record<string, unknown>[] }
    for (const item of body.items) {
      Object.assign(item, { title: word, body: word, author: word, source_name: word, labels: [word] })
    }
    await route.fulfill({ response, json: body })
  })
  await page.setViewportSize({ width: 320, height: 800 })
  await page.goto('/en-US/incoming')
  await expect(page.getByRole('heading', { name: word }).first()).toBeVisible()
  // Nothing inside a card may reach past the right edge of the window.
  const widest = await page
    .locator('main li *')
    .evaluateAll((nodes) => Math.max(...nodes.map((node) => node.getBoundingClientRect().right)))
  expect(widest).toBeLessThanOrEqual(320)
})

test.describe('sources', () => {
  // The settings page also asks for the webhook of the notifications, which may not exist yet.
  test.use({ allowStatuses: [404, 409, 422] })

  test('a source is added with its rule, switched off and deleted', async ({ page }) => {
    await page.goto('/en-US/settings')
    await expect(page.getByText('No source yet.')).toBeVisible()
    await page.getByRole('button', { name: 'Add a source' }).click()
    const dialog = page.getByRole('dialog', { name: 'Add a source' })

    await dialog.getByRole('button', { name: 'Add', exact: true }).click()
    await expect(dialog.getByText('This field is required.').first()).toBeVisible()

    await dialog.getByLabel('Name').fill('Shop issues')
    await dialog.getByLabel('Repository').fill('not a repository')
    await dialog.getByRole('button', { name: 'Add', exact: true }).click()
    await expect(dialog.getByText('The format is not valid.')).toBeVisible()

    await dialog.getByLabel('Repository').fill('example/shop-api')
    await dialog.getByLabel('Labels that start a task').fill('windkraft, bug')
    await dialog.getByRole('button', { name: 'Add', exact: true }).click()
    await expect(page.getByText('Source added')).toBeVisible()
    await expect(page.getByText('label: windkraft, bug')).toBeVisible()

    await page.getByRole('button', { name: 'Switch Shop issues on or off' }).click()
    await expect(page.getByText('Source switched off')).toBeVisible()
    // The mode of the orchestrator on the same page reads "Off" too.
    const sources = page.getByRole('list', { name: 'Sources' })
    await expect(sources.getByText('Off', { exact: true })).toBeVisible()

    await page.getByRole('button', { name: 'Delete Shop issues' }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Delete' }).click()
    await expect(page.getByText('Source deleted')).toBeVisible()
    await expect(page.getByText('No source yet.')).toBeVisible()
  })

  test('a Linear source needs a team and a project', async ({ page }) => {
    await page.goto('/en-US/settings')
    await page.getByRole('button', { name: 'Add a source' }).click()
    const dialog = page.getByRole('dialog', { name: 'Add a source' })
    await dialog.getByLabel('Kind').selectOption('linear')
    await dialog.getByLabel('Name').fill('Engineering')
    await dialog.getByRole('button', { name: 'Add', exact: true }).click()
    await expect(dialog.getByText('This field is required.').first()).toBeVisible()
    await expect(dialog.getByLabel('Linear team ID')).toBeFocused()
  })
})
