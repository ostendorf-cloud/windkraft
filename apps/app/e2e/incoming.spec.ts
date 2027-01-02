// SPDX-License-Identifier: Elastic-2.0

import { chooseFromMenu, accessibilityFindings, expect, signIn, test } from './fixtures'
import { problem } from './mock-problem'

// The server answers 409 and 422 on purpose. The browser logs them.
test.use({ allowStatuses: [409, 422] })

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

test.describe('incoming', () => {
  test('waiting issues show as plain text, and the count is in the navigation', async ({ page }) => {
    await page.goto('/en-US/incoming')
    await expect(page.getByRole('heading', { name: 'Triage inbox (2)' })).toBeVisible()
    await expect(
      page.getByRole('link', { name: /^Triage inbox.*2 issues wait for a decision/ }),
    ).toBeVisible()
    // The title and the text are never HTML.
    await expect(page.getByText('Crash on login <b>now</b>')).toBeVisible()
    await expect(page.getByText('<script>alert(1)</script>', { exact: false })).toBeVisible()
    await expect(page.locator('main b, main script')).toHaveCount(0)
    expect(await accessibilityFindings(page)).toEqual([])
    await page
      .getByRole('main')
      .getByRole('button', { name: /^Actions for / })
      .first()
      .click()
    await expect(page.getByRole('menuitem', { name: /Open the issue/ })).toHaveAttribute(
      'href',
      'https://github.com/example/shop-api/issues/1',
    )
  })

  test('start and ignore decide an item', async ({ page }) => {
    await page.goto('/en-US/incoming')
    await page.getByRole('button', { name: 'Start a task for Add a dark mode' }).click()
    await expect(page.getByText('Task created')).toBeVisible()
    await expect(page.getByText('Add a dark mode')).toBeHidden()
    await chooseFromMenu(
      page.locator('[data-slot=item]').filter({ hasText: 'Crash on login <b>now</b>' }),
      'Ignore',
    )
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
  await expect(page.locator('[data-slot=item-title]').filter({ hasText: word }).first()).toBeVisible()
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
    await page.goto('/en-US/settings?tab=connections')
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

    const source = page.getByRole('listitem').filter({ hasText: 'Shop issues' })
    await chooseFromMenu(source, 'Switch off')
    await expect(page.getByText('Source switched off')).toBeVisible()
    // The mode of the orchestrator on the same page reads "Off" too.
    const sources = page.getByRole('list', { name: 'Sources' })
    await expect(sources.getByText('Off', { exact: true })).toBeVisible()

    await chooseFromMenu(source, 'Delete')
    await page.getByRole('alertdialog').getByRole('button', { name: 'Delete' }).click()
    await expect(page.getByText('Source deleted')).toBeVisible()
    await expect(page.getByText('No source yet.')).toBeVisible()
  })

  test('a Linear source needs a team and a project', async ({ page }) => {
    await page.goto('/en-US/settings?tab=connections')
    await page.getByRole('button', { name: 'Add a source' }).click()
    const dialog = page.getByRole('dialog', { name: 'Add a source' })
    await dialog.getByLabel('Kind').selectOption('linear')
    await dialog.getByLabel('Name').fill('Engineering')
    await dialog.getByRole('button', { name: 'Add', exact: true }).click()
    await expect(dialog.getByText('This field is required.').first()).toBeVisible()
    await expect(dialog.getByLabel('Linear team ID')).toBeFocused()
  })

  // The person cannot read the repository: adding it says so at the field, and switching it on in a toast.
  for (const { locale, add, name, repository, submit, switchOn, message } of [
    {
      locale: 'en-US',
      add: 'Add a source',
      name: 'Name',
      repository: 'Repository',
      submit: 'Add',
      switchOn: 'Switch on',
      message: 'Windkraft could not confirm that you can read this.',
    },
    {
      locale: 'de-DE',
      add: 'Quelle hinzufügen',
      name: 'Name',
      repository: 'Repository',
      submit: 'Hinzufügen',
      switchOn: 'Einschalten',
      message: 'Windkraft konnte nicht bestätigen, dass du darauf zugreifen kannst.',
    },
  ]) {
    test(`a repository the person cannot read is refused (${locale})`, async ({ page }) => {
      await page.goto(`/${locale}/settings?tab=connections`)
      await page.getByRole('button', { name: add }).click()
      const dialog = page.getByRole('dialog')
      await dialog.getByLabel(name).fill('Private issues')
      const field = dialog.getByLabel(repository, { exact: true })
      await field.fill('example/private-api')
      await dialog.getByRole('button', { name: submit, exact: true }).click()
      await expect(dialog.getByText(message)).toBeVisible()
      await expect(field).toBeFocused()
    })

    test(`switching on a source that lost its access says why (${locale})`, async ({ page }) => {
      const source = {
        id: '01a00000-0000-7000-8000-000000000001',
        kind: 'github',
        name: 'Private issues',
        repository: 'example/private-api',
        project_id: '01a00000-0000-7000-8000-000000000002',
        start_labels: [],
        start_authors: [],
        enabled: false,
        reconciled_at: null,
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      }
      await page.route(/\/v1\/sources(\?|\/|$)/, async (route) => {
        if (route.request().method() === 'PATCH') {
          const refusal = problem(422, 'validation_failed', {
            errors: [{ field: 'repository', code: 'not_readable' }],
          })
          await route.fulfill({
            status: refusal.status,
            contentType: 'application/problem+json',
            headers: {
              'access-control-allow-origin': new URL(page.url()).origin,
              'access-control-allow-credentials': 'true',
            },
            json: refusal.body,
          })
        } else if (route.request().method() === 'GET') {
          const response = await route.fetch()
          const body = (await response.json()) as Record<string, unknown>
          await route.fulfill({ response, json: { ...body, items: [source] } })
        } else {
          await route.fallback()
        }
      })
      await page.goto(`/${locale}/settings?tab=connections`)
      await chooseFromMenu(page.getByRole('listitem').filter({ hasText: 'Private issues' }), switchOn)
      await expect(page.locator('[data-sonner-toast]').getByText(message)).toBeVisible()
    })
  }

  // The server refuses another repository for a source with items. The general text of a conflict says to
  // reload, which does not help here.
  for (const { locale, edit, repository, save, message, general } of [
    {
      locale: 'en-US',
      edit: 'Edit Shop issues',
      repository: 'Repository',
      save: 'Save',
      message: 'This source has items, so its repository cannot change.',
      general: 'Reload and try again',
    },
    {
      locale: 'de-DE',
      edit: 'Shop issues bearbeiten',
      repository: 'Repository',
      save: 'Speichern',
      message: 'Diese Quelle hat bereits Einträge. Deshalb kannst du das Repository nicht mehr ändern.',
      general: 'Lade die Seite neu',
    },
  ]) {
    test(`a source with items keeps its repository and says why at the field (${locale})`, async ({
      page,
    }) => {
      const source = {
        id: '01a00000-0000-7000-8000-000000000001',
        kind: 'github',
        name: 'Shop issues',
        repository: 'example/shop-api',
        project_id: '01a00000-0000-7000-8000-000000000002',
        start_labels: [],
        start_authors: [],
        enabled: true,
        reconciled_at: null,
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z',
      }
      await page.route(/\/v1\/sources(\?|\/|$)/, async (route) => {
        if (route.request().method() === 'PATCH') {
          const refusal = problem(
            409,
            'conflict',
            'The source has items, so its repository cannot change. Add a new source instead',
          )
          await route.fulfill({
            status: refusal.status,
            contentType: 'application/problem+json',
            headers: {
              'access-control-allow-origin': new URL(page.url()).origin,
              'access-control-allow-credentials': 'true',
            },
            json: refusal.body,
          })
        } else if (route.request().method() === 'GET') {
          const response = await route.fetch()
          const body = (await response.json()) as Record<string, unknown>
          await route.fulfill({ response, json: { ...body, items: [source] } })
        } else {
          await route.fallback()
        }
      })
      await page.goto(`/${locale}/settings?tab=connections`)
      await page.getByRole('button', { name: edit }).click()
      const dialog = page.getByRole('dialog')
      const field = dialog.getByLabel(repository, { exact: true })
      await field.fill('example/other')
      await dialog.getByRole('button', { name: save, exact: true }).click()
      await expect(dialog.getByText(message, { exact: false })).toBeVisible()
      await expect(field).toBeFocused()
      await expect(dialog.getByText(general, { exact: false })).toHaveCount(0)
    })
  }
})
