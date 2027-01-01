// SPDX-License-Identifier: Elastic-2.0

import type { Page } from '@playwright/test'
import { accessibilityFindings, apiOrigin, expect, signIn, test } from './fixtures'

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

const field = (page: Page) => page.getByRole('searchbox', { name: 'Search' })
const row = (page: Page, title: string) => page.getByRole('link', { name: new RegExp(title) })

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
  expect(await accessibilityFindings(page)).toEqual([])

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
  expect(await accessibilityFindings(page)).toEqual([])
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
  expect(await accessibilityFindings(page)).toEqual([])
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

const shop = '0192f0a0-0000-7000-8000-000000000010'
const missing = '0192f0a0-0000-7000-8000-000000000099'
const projects = /\/v1\/projects\?/

test.describe(() => {
  test.use({ allowStatuses: [404] })
  test('a stale Board link selects the first project without its old release', async ({ page }) => {
    const boards: string[] = []
    page.on('request', (request) => {
      if (new URL(request.url()).pathname.endsWith('/board') && request.resourceType() === 'fetch')
        boards.push(request.url())
    })
    await page.goto(`/en-US/board?project=${missing}&release=1.2.3&q=login&keep=yes`)
    await expect(page.getByRole('combobox', { name: 'Project' })).toHaveValue(shop)
    await expect(page).toHaveURL(`/en-US/board?project=${shop}&q=login&keep=yes`)
    await expect(row(page, 'Fix login redirect')).toBeVisible()
    await page.reload()
    await expect(row(page, 'Fix login redirect')).toBeVisible()
    expect(boards.length).toBeGreaterThan(0)
    for (const url of boards) {
      expect(new URL(url).pathname).toBe(`/v1/projects/${shop}/board`)
      expect(new URL(url).searchParams.has('release')).toBe(false)
    }
  })
})

test('a later Board project keeps its release', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/project-first?name=Earlier`)
  const gate = Promise.withResolvers<boolean>()
  await page.route(projects, async (route) => {
    const response = await route.fetch()
    const { items } = await response.json()
    if (new URL(route.request().url()).searchParams.has('cursor')) {
      await gate.promise
      await route.fulfill({ response, json: { items: items.slice(1), next_cursor: null } })
    } else
      await route.fulfill({
        response,
        json: { items: items.slice(0, 1), next_cursor: 'later' },
      })
  })
  const link = `/en-US/board?project=${shop}&release=1.2.3`
  await page.goto(link)
  await expect(page.getByRole('combobox', { name: 'Project' }).locator('option')).toHaveText(['Earlier'])
  await expect(page).toHaveURL(link)
  gate.resolve(true)
  await expect(page.getByRole('combobox', { name: 'Project' })).toHaveValue(shop)
  await expect(page).toHaveURL(link)
})

test.describe(() => {
  test.use({ allowStatuses: [404] })
  test('a stale Board link without projects stays empty', async ({ page }) => {
    await page.route(projects, (route) => route.fulfill({ json: { items: [], next_cursor: null } }))
    const link = `/en-US/board?project=${missing}`
    await page.goto(link)
    await expect(page.getByText('No board to show')).toBeVisible()
    await expect(page).toHaveURL(link)
  })
})

for (const [raw, effective] of [
  ['abc', ''],
  ['v1.2.0', '1.2.0'],
  ['next', 'next'],
] as const) {
  test(`Tasks release link ${raw} matches the request`, async ({ page }) => {
    const requests = page.waitForRequest((r) => new URL(r.url()).pathname === '/v1/tasks')
    await page.goto(`/en-US/tasks?project=${shop}&release=${raw}&keep=yes`)
    const select = page.getByRole('combobox', { name: 'Release' })
    await expect(select).toHaveValue(effective)
    await expect(select.locator(`option[value="${effective}"]`)).toHaveCount(1)
    if (raw !== effective) await expect(select.locator(`option[value="${raw}"]`)).toHaveCount(0)
    expect(new URL((await requests).url()).searchParams.get('release')).toBe(effective || null)
    await page.getByRole('combobox', { name: 'Project' }).selectOption('')
    await expect(page).toHaveURL('/en-US/tasks?keep=yes')
  })
}

test('Tasks ignores a release without a project', async ({ page }) => {
  const request = page.waitForRequest((r) => new URL(r.url()).pathname === '/v1/tasks')
  await page.goto('/en-US/tasks?release=next')
  expect(new URL((await request).url()).searchParams.has('release')).toBe(false)
  await expect(page.getByRole('combobox', { name: 'Release' })).toHaveCount(0)
})

for (const [view, path, key] of [
  ['tasks', '/tasks', 'project_id'],
  ['board', `/projects/${shop}/board`, 'release'],
  ['usage', '/usage/series', 'project'],
  ['activity', '/runs/activity', 'project'],
] as const) {
  test(`archived link on ${view} survives reload`, async ({ page, request }) => {
    await request.post(`${apiOrigin}/__mock/archive-project`)
    const link = `/en-US/${view}?project=${shop}${view === 'board' ? '&release=1.2.3' : ''}`
    for (const reload of [false, true]) {
      const requests: URL[] = []
      page.on('request', (r) => requests.push(new URL(r.url())))
      if (reload) await page.reload()
      else await page.goto(link)
      const select = page.getByRole('combobox', { name: 'Project' })
      await expect(select).toHaveValue(shop)
      await expect(select.locator('option:checked')).toHaveText('shop-api')
      await expect
        .poll(() =>
          requests.some(
            (url) =>
              url.pathname === '/v1' + path &&
              url.searchParams.get(key) === (view === 'board' ? '1.2.3' : shop),
          ),
        )
        .toBe(true)
      await expect(page).toHaveURL(link)
    }
  })
}

test.describe(() => {
  test.use({ allowStatuses: [503] })
  test('Board waits for an archived project and retries a transient failure', async ({ page, request }) => {
    await request.post(`${apiOrigin}/__mock/archive-project`)
    const other = await (await request.post(`${apiOrigin}/__mock/project-first?name=other`)).json()
    const boards: URL[] = []
    page.on('request', (r) => {
      if (r.resourceType() === 'fetch' && new URL(r.url()).pathname.endsWith('/board'))
        boards.push(new URL(r.url()))
    })
    const gate = Promise.withResolvers<boolean>()
    await page.route(
      `**/v1/projects/${shop}`,
      async (route) => {
        await gate.promise
        await route.fulfill({ status: 503, json: { code: 'unavailable' } })
      },
      { times: 1 },
    )
    const link = `/en-US/board?project=${shop}&release=next&keep=yes`
    const lookup = page.waitForRequest(`**/v1/projects/${shop}`)
    await page.goto(link)
    await lookup
    expect(boards).toEqual([])
    gate.resolve(true)
    await expect(page.getByRole('button', { name: /retry|try again/i })).toBeVisible()
    await expect(page).toHaveURL(link)
    expect(boards).toEqual([])
    await page.getByRole('button', { name: /retry|try again/i }).click()
    await expect.poll(() => boards[0]?.searchParams.get('release')).toBe('next')
    await expect(page.getByRole('combobox', { name: 'Project' })).toHaveValue(shop)
    await page.route(`**/v1/projects/${other.id}/board*`, (route) =>
      route.fulfill({ json: { project_id: other.id, columns: [] } }),
    )
    await page.getByRole('combobox', { name: 'Project' }).selectOption(other.id)
    await expect(page).toHaveURL(`/en-US/board?project=${other.id}&keep=yes`)
    await expect
      .poll(() =>
        boards.find((url) => url.pathname === `/v1/projects/${other.id}/board`)?.searchParams.has('release'),
      )
      .toBe(false)
  })
})
