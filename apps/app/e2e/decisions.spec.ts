// SPDX-License-Identifier: Elastic-2.0

import type { Page, Route } from '@playwright/test'
import { accessibilityFindings, apiOrigin, chooseFromMenu, expect, signIn, test } from './fixtures'
import { decisionId, longDecisionTitle } from './mock-decisions.ts'

const shop = '0192f0a0-0000-7000-8000-000000000010'

test.beforeEach(async ({ page: _page, context, request }) => {
  await signIn(context)
  await request.post(`${apiOrigin}/__mock/decisions`)
})

const rows = (page: Page) => page.getByRole('main').getByRole('link', { name: /^\d{4}/ })

const fitsWidth = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)

test('the page opens from the sidebar, and Load more reads the next page', async ({ page }) => {
  await page.goto('/en-US/projects')
  await page
    .getByRole('navigation', { name: 'Main navigation' })
    .getByRole('link', { name: 'Decisions' })
    .click()
  await expect(rows(page)).toHaveCount(3)
  await page.getByRole('button', { name: 'Load more' }).click()
  await expect(rows(page)).toHaveCount(5)
  await expect(rows(page).first()).toContainText('0001')
  await expect(rows(page).first()).toContainText('Global')
  await expect(rows(page).nth(1)).toContainText('example/shop-api')
})

test('Load more keeps the focus, so the next page is one key away', async ({ page }) => {
  // The list never ends, and each page after the first waits until the test lets it go.
  const waiting: (() => void)[] = []
  const pages: string[] = []
  await page.route(`${apiOrigin}/v1/decisions?*`, async (route) => {
    const url = new URL(route.request().url())
    const response = await route.fetch()
    const body = await response.json()
    if (url.searchParams.has('cursor')) {
      pages.push(url.searchParams.get('cursor')!)
      await new Promise<void>((resolve) => waiting.push(resolve))
      body.items = body.items.map((item: { id: string }) => ({
        ...item,
        id: item.id.replace(/.{4}$/, String(1000 * pages.length + Number(item.id.slice(-2)))),
      }))
    }
    await route.fulfill({ response, json: { ...body, next_cursor: body.next_cursor ?? 'more' } })
  })
  await page.goto('/en-US/decisions')
  const more = page.getByRole('button', { name: 'Load more' })
  await more.press('Enter')
  await expect.poll(() => pages.length).toBe(1)
  await expect(more).toBeFocused()
  await expect(more).toHaveAttribute('aria-disabled', 'true')
  // A second press while the page loads asks for nothing.
  await page.keyboard.press('Enter')
  waiting.shift()!()
  await expect(rows(page)).toHaveCount(5)
  expect(pages).toHaveLength(1)
  await expect(more).toBeFocused()
  await page.keyboard.press('Enter')
  await expect.poll(() => pages.length).toBe(2)
  waiting.shift()!()
  await expect(more).not.toHaveAttribute('aria-disabled', 'true')
  await expect(more).toBeFocused()
})

test('the filters are in the URL and stay after a reload', async ({ page }) => {
  await page.goto('/en-US/decisions')
  await page.getByRole('combobox', { name: 'Scope' }).selectOption('project')
  await page.getByRole('checkbox', { name: 'Superseded' }).click()
  await page.getByRole('checkbox', { name: 'Retired' }).click()
  await expect(page).toHaveURL(/scope=project/)
  await expect(page).toHaveURL(/status=superseded(,|%2C)retired/)
  await page.reload()
  await expect(rows(page)).toHaveCount(2)
  await expect(page.getByRole('checkbox', { name: 'Retired' })).toBeChecked()
  await expect(page.getByRole('combobox', { name: 'Scope' })).toHaveValue('project')

  await page.getByRole('searchbox', { name: 'Search' }).fill('memory')
  await expect(page).toHaveURL(/q=memory/)
  await expect(rows(page)).toHaveCount(1)
  await page.getByRole('searchbox', { name: 'Search' }).fill('nothing like this')
  await expect(page.getByText('Nothing found')).toBeVisible()
  expect(await accessibilityFindings(page)).toEqual([])
  await page.getByRole('button', { name: 'Clear the filters' }).click()
  await expect(page).toHaveURL(/\/decisions$/)
  await expect(page.getByRole('searchbox', { name: 'Search' })).toHaveValue('')
  await expect(rows(page)).toHaveCount(3)
})

test('a project from the projects page shows its concept and the files that were not read', async ({
  page,
}) => {
  await page.goto('/en-US/projects')
  const row = page.getByRole('main').locator('[data-slot=item]').filter({ hasText: 'shop-api' })
  await chooseFromMenu(row, 'Decisions')
  await expect(page).toHaveURL(new RegExp(`/decisions\\?project=${shop}`))
  const concept = page.getByRole('region', { name: 'Concept' })
  await expect(concept).toContainText('Sells mugs.')
  await expect(concept).toContainText('commit 0123456')
  await expect(concept).toContainText('The file does not start with front matter.')
  await expect(concept).toContainText('The status is missing or unknown.')
  await expect(concept).toContainText('The file is larger than 64 KiB.')
  await expect(concept).toContainText('The file did not fit')
  expect(await accessibilityFindings(page)).toEqual([])
})

test('a record shows what replaces it and links to GitHub', async ({ page }) => {
  await page.goto('/en-US/decisions?status=superseded')
  await rows(page).first().click()
  await expect(page.getByRole('heading', { level: 1, name: 'Keep sessions in memory' })).toBeVisible()
  await expect(page.getByRole('term').filter({ hasText: 'Superseded by' })).toBeVisible()
  await expect(page.getByRole('definition').filter({ hasText: '0002' }).last()).toBeVisible()
  await expect(page.getByRole('link', { name: 'Open on GitHub' })).toHaveAttribute(
    'href',
    /^https:\/\/github\.com\/example\/shop-api\/blob\//,
  )
  expect(await accessibilityFindings(page)).toEqual([])
  // A state that needs nobody is an outline badge, also when the record is accepted.
  await page.goto(`/en-US/decisions/${decisionId(2)}`)
  await expect(page.getByText('Accepted', { exact: true })).not.toHaveClass(/(^| )bg-primary( |$)/)
  await page.goBack()
  // The way back stands above the title and keeps the filters.
  const back = page.getByRole('link', { name: 'All decisions' })
  const title = page.getByRole('heading', { level: 1, name: 'Keep sessions in memory' })
  expect((await back.boundingBox())!.y).toBeLessThan((await title.boundingBox())!.y)
  await back.click()
  await expect(page).toHaveURL(/decisions\?status=superseded/)

  await page.goto(`/en-US/decisions/${decisionId(5)}`)
  await expect(page.getByText('example/team-rules 0009')).toBeVisible()
})

test('an accepted record has an outline badge in the list', async ({ page }) => {
  await page.goto('/en-US/decisions')
  const badge = rows(page).first().getByText('Accepted', { exact: true })
  await expect(badge).toBeVisible()
  await expect(badge).not.toHaveClass(/(^| )bg-primary( |$)/)
})

test.describe('load errors', () => {
  test.use({ allowStatuses: [404, 500] })

  test('a failed concept and failed settings show an icon and a retry', async ({ page }) => {
    const fail = (route: Route) => route.fulfill({ status: 500, json: { code: 'internal' } })
    await page.route(`${apiOrigin}/v1/projects/${shop}/concept`, fail)
    await page.goto(`/en-US/decisions?project=${shop}`)
    const concept = page.getByRole('region', { name: 'Concept' }).getByRole('alert')
    await expect(concept.locator('svg.lucide-circle-alert')).toBeVisible()
    await expect(concept.getByRole('button', { name: 'Try again' })).toBeVisible()

    await page.route(`${apiOrigin}/v1/settings`, fail)
    await page.goto('/en-US/settings?tab=work')
    const card = page
      .getByRole('main')
      .getByRole('alert')
      .filter({ has: page.locator('svg.lucide-circle-alert') })
    await expect(card.first()).toBeVisible()
  })
})

test('markup in the text of a record stays text', async ({ page }) => {
  await page.goto(`/en-US/decisions/${decisionId(2)}`)
  await expect(page.getByText('<img src="x" onerror="alert(1)">')).toBeVisible()
  await expect(page.getByRole('link', { name: 'click' })).toHaveCount(0)
})

test('without an index the page says that a run fills it', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/reset`)
  await signIn(page.context())
  await page.goto('/en-US/decisions')
  await expect(page.getByText('No decision records yet')).toBeVisible()
  expect(await accessibilityFindings(page)).toEqual([])
  await page.getByRole('combobox', { name: 'Project' }).selectOption(shop)
  await expect(page.getByText('Not read yet')).toBeVisible()
  await expect(page.getByRole('region', { name: 'Concept' })).toHaveCount(0)
  expect(await accessibilityFindings(page)).toEqual([])
})

test('a read repository without records or concept says both', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/reset`)
  await request.post(`${apiOrigin}/__mock/decisions?empty`)
  await signIn(page.context())
  await page.goto(`/en-US/decisions?project=${shop}`)
  await expect(page.getByText('No decision records', { exact: true })).toBeVisible()
  await expect(page.getByText('This repository has no CONCEPT.md in its root.')).toBeVisible()
  expect(await accessibilityFindings(page)).toEqual([])
})

test.describe('live', () => {
  test.use({ liveEvents: true })

  test('an event of a project reads the records again', async ({ page, request }) => {
    await request.post(`${apiOrigin}/__mock/reset`)
    await signIn(page.context())
    await page.goto('/en-US/decisions')
    await expect(page.getByText('No decision records yet')).toBeVisible()
    await request.post(`${apiOrigin}/__mock/decisions`)
    await request.post(`${apiOrigin}/__mock/emit/project`)
    await expect(rows(page)).toHaveCount(3)
  })
})

test.describe('settings', () => {
  // The person of the mock has no webhook: the settings page asks and is answered with 404.
  test.use({ allowStatuses: [404] })

  test('the settings keep the global project, and another card does not clear it', async ({ page }) => {
    await page.goto('/en-US/settings?tab=work')
    const select = page.getByLabel('Project with the global decisions')
    const saved = page.waitForRequest((request) => request.method() === 'PUT')
    await select.selectOption({ label: 'shop-api' })
    // Only this field: a value read earlier would undo what another admin changed since.
    expect((await saved).postDataJSON()).toEqual({ decisions_project: shop })
    await expect(page.getByText('Settings saved')).toBeVisible()
    // The card of the suggestions replaces the settings without this field.
    const updated = page.waitForResponse(
      (r) => r.request().method() === 'PUT' && r.url().endsWith('/settings'),
    )
    await page.getByLabel('Ideas about Windkraft itself').selectOption({ label: 'shop-api' })
    await updated
    await page.reload()
    await expect(select).toHaveValue(shop)
    await select.selectOption('')
    await expect(page.getByText('Settings saved')).toBeVisible()
    await page.reload()
    await expect(select).toHaveValue('')
  })
})

test.describe('at phone width', () => {
  test.use({ viewport: { width: 360, height: 800 } })

  test('a long title without a break stays inside its row and its page, in German and dark', async ({
    page,
  }) => {
    await page.emulateMedia({ colorScheme: 'dark' })
    await page.goto(`/de-DE/decisions?project=${shop}`)
    const row = rows(page).filter({ hasText: longDecisionTitle })
    await expect(row).toBeVisible()
    expect(await row.evaluate((element) => element.scrollWidth - element.clientWidth)).toBe(0)
    expect(await fitsWidth(page)).toBe(0)
    expect(await accessibilityFindings(page)).toEqual([])
    await row.click()
    await expect(page.getByRole('heading', { level: 1, name: longDecisionTitle })).toBeVisible()
    expect(await fitsWidth(page)).toBe(0)
    expect(await accessibilityFindings(page)).toEqual([])
  })
})
