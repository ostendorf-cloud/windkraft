// SPDX-License-Identifier: Elastic-2.0

import type { Locator, Page } from '@playwright/test'
import { accessibilityFindings, apiOrigin, expect, signIn, test } from './fixtures'

// The one form of a list row: title, one line below, badges and time at the end (under the text on a phone),
// one button, the rest in a menu.

const session = '0192f0a0-0000-7000-8000-000000000600'

/** The pages with rows. `full` pages have the whole width, so the end stands beside the text there. */
const pages: Record<string, { path: string; full: boolean }> = {
  tasks: { path: '/tasks', full: true },
  inbox: { path: '/inbox', full: true },
  incoming: { path: '/incoming', full: true },
  sessions: { path: '/sessions', full: true },
  session: { path: `/sessions/${session}`, full: true },
  projects: { path: '/projects', full: true },
  workflows: { path: '/workflows', full: true },
  decisions: { path: '/decisions', full: true },
  activityTasks: { path: '/activity/tasks?metric=returned', full: true },
  settings: { path: '/settings?tab=connections', full: false },
  // Its rows stand in narrow columns, where the end wraps under the text by itself.
  overview: { path: '', full: false },
}

// The settings read the webhook of the person, which the mock does not have.
test.use({ allowStatuses: [404] })

test.beforeEach(async ({ context, page, request }) => {
  await signIn(context)
  await request.post(`${apiOrigin}/__mock/releases`)
  await request.post(`${apiOrigin}/__mock/decisions`)
  // The mock has no source and no token until someone adds one: Settings would have no row.
  const source = { kind: 'github', name: 'Shop issues', repository: 'example/shop-api' }
  expect((await page.request.post(`${apiOrigin}/v1/sources`, { data: source })).ok()).toBe(true)
  expect(
    (
      await page.request.post(`${apiOrigin}/v1/me/tokens`, { data: { name: 'claude', expires_in_days: 90 } })
    ).ok(),
  ).toBe(true)
})

async function open(page: Page, path: string, locale = 'en-US') {
  await page.goto(`/${locale}${path}`)
  await expect(rows(page).first(), path).toBeVisible()
  await expect(page.locator('[aria-busy=true]')).toHaveCount(0)
}

const rows = (page: Page) => page.getByRole('main').locator('[data-slot=item]')

const menuButton = (row: Locator) => row.getByRole('button', { name: /^(Actions for|Aktionen für) / })

/** Where the text and the end of each row with an end stand. */
function places(page: Page) {
  return rows(page).evaluateAll((elements) =>
    elements.flatMap((row) => {
      const content = row.querySelector('[data-slot=item-content]')!.getBoundingClientRect()
      const actions = row.querySelector('[data-slot=item-actions]')
      const first = actions?.firstElementChild?.getBoundingClientRect()
      if (!actions || !first) return []
      const end = actions.getBoundingClientRect()
      return [
        {
          beside: end.left >= content.right - 1 && end.top < content.bottom,
          below: end.top >= content.bottom - 1,
          offset: Math.round(first.left - content.left),
        },
      ]
    }),
  )
}

test('the end stands beside the text, on a phone below it', async ({ page }) => {
  // It walks through many pages in one test.
  test.slow()
  for (const [name, { path, full }] of Object.entries(pages)) {
    if (full) {
      await page.setViewportSize({ width: 1280, height: 800 })
      await open(page, path)
      for (const place of await places(page)) expect(place.beside, name).toBe(true)
    }
    await page.setViewportSize({ width: 360, height: 800 })
    await open(page, path)
    for (const place of await places(page)) {
      expect(place, name).toMatchObject({ below: true, offset: 0 })
    }
  }
})

const long = (word: string) => `${word}-${'unbroken'.repeat(12)}`
const longKeys = [
  'title',
  'task_title',
  'name',
  'project_name',
  'repository_url',
  'default_branch',
  'runner_name',
  'source_name',
  'step_name',
  'author',
  'summary',
  'text',
]

/** Gives every title, name and text of the API a long word without a place to break. */
function lengthen(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(lengthen)
  if (value === null || typeof value !== 'object') return value
  return Object.fromEntries(
    Object.entries(value).map(([key, entry]) => [
      key,
      typeof entry === 'string' && longKeys.includes(key) ? long(key) : lengthen(entry),
    ]),
  )
}

for (const locale of ['en-US', 'de-DE']) {
  test(`a long unbroken text stays inside its row on a phone in ${locale}`, async ({ page }) => {
    // It walks through many pages in one test.
    test.slow()
    await page.route(`${apiOrigin}/v1/**`, async (route) => {
      // The event stream never ends: it stays as the fixtures set it up.
      if (route.request().method() !== 'GET' || route.request().url().includes('/v1/events'))
        return route.fallback()
      const response = await route.fetch()
      if (!response.headers()['content-type']?.includes('json')) return route.fulfill({ response })
      return route.fulfill({ response, json: lengthen(await response.json()) })
    })
    await page.setViewportSize({ width: 360, height: 800 })
    for (const [name, { path }] of Object.entries(pages)) {
      await open(page, path, locale)
      const outside = await rows(page).evaluateAll((elements) =>
        elements.flatMap((row) => {
          const box = row.getBoundingClientRect()
          const title = row.querySelector('[data-slot=item-title]')!
          const found = [...row.querySelectorAll('*')].filter((part) => {
            const rect = part.getBoundingClientRect()
            return rect.width > 1 && (rect.left < box.left - 1 || rect.right > box.right + 1)
          })
          const cut = title.scrollWidth > title.clientWidth + 1 || title.scrollHeight > title.clientHeight + 1
          return [
            ...found.map((part) => `${part.tagName} ${part.textContent?.slice(0, 40)}`),
            ...(cut ? [`cut title ${title.textContent?.slice(0, 40)}`] : []),
          ]
        }),
      )
      expect(outside, name).toEqual([])
      const sideways = await page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
      )
      expect(sideways, name).toBeLessThanOrEqual(0)
    }
  })
}

test('the title of a session takes at least half of its row on a phone', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await open(page, pages.sessions!.path)
  for (const row of await rows(page).all()) {
    const title = (await row.locator('[data-slot=item-title]').boundingBox())!
    const box = (await row.boundingBox())!
    expect(title.width).toBeGreaterThanOrEqual(box.width / 2)
  }
})

test('a row has at most one button besides its menu', async ({ page }) => {
  // It walks through many pages in one test.
  test.slow()
  for (const [name, { path }] of Object.entries(pages)) {
    await open(page, path)
    const counts = await rows(page).evaluateAll((elements) =>
      elements.map(
        (row) =>
          row.querySelectorAll(
            '[data-slot=item-actions] :is(a, button):not([role=switch]):not([aria-haspopup=menu])',
          ).length,
      ),
    )
    expect(Math.max(...counts), name).toBeLessThanOrEqual(1)
  }
})

const dialogs = [
  { path: '/projects', row: 'shop-api', item: 'Edit', role: 'dialog' },
  { path: '/runners?tab=hosts', row: '', item: 'Rename', role: 'dialog' },
  { path: '/settings?tab=connections', row: 'Shop issues', item: 'Delete', role: 'alertdialog' },
] as const

for (const { path, row, item, role } of dialogs) {
  test(`the menu on ${path} works with the keyboard and keeps the focus`, async ({ page }) => {
    await page.goto(`/en-US${path}`)
    const name = row ? `Actions for ${row}` : /^Actions for /
    const button = page.getByRole('main').getByRole('button', { name, exact: true }).first()
    const entry = page.getByRole('menuitem', { name: item, exact: true })

    await button.press('Enter')
    await expect(entry).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(entry).toBeHidden()
    await expect(button).toBeFocused()

    await button.press('Enter')
    await entry.press('Enter')
    await expect(page.getByRole(role)).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(page.getByRole(role)).toBeHidden()
    await expect(button).toBeFocused()
  })
}

for (const scheme of ['light', 'dark'] as const) {
  for (const path of ['/incoming', '/projects', '/runners?tab=hosts', '/settings?tab=connections']) {
    test(`an open menu on ${path} has no finding in ${scheme} mode`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme })
      await page.goto(`/en-US${path}`)
      const button = menuButton(page.getByRole('main')).first()
      await expect(button).toBeVisible()
      expect(await accessibilityFindings(page)).toEqual([])
      await button.click()
      // The open menu hides the rest of the page from a screen reader, so the menu is scanned alone.
      await expect(page.getByRole('menu')).toBeVisible()
      expect(await accessibilityFindings(page, '[role="menu"]')).toEqual([])
    })
  }
}
