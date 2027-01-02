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
  await page.goto('/en-US/tasks?view=board')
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
  for (const view of ['list', 'board']) {
    await page.goto(`/de-DE/tasks?view=${view}&q=${'x'.repeat(150)}`)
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
    await page.goto(`/en-US/tasks?view=board&project=${missing}&release=1.2.3&q=login&keep=yes`)
    await expect(page.getByRole('combobox', { name: 'Project' })).toHaveValue(shop)
    await expect(page).toHaveURL(`/en-US/tasks?view=board&project=${shop}&q=login&keep=yes`)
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
  const link = `/en-US/tasks?view=board&project=${shop}&release=1.2.3`
  await page.goto(link)
  const options = page.getByRole('combobox', { name: 'Project' }).locator('option')
  // The selection keeps its entry, by ID until its page has arrived.
  await expect(options).toHaveText(['Earlier', shop])
  await expect(page).toHaveURL(link)
  gate.resolve(true)
  await expect(options).toHaveText(['Earlier', 'shop-api'])
  await expect(page.getByRole('combobox', { name: 'Project' })).toHaveValue(shop)
  await expect(page).toHaveURL(link)
})

test.describe(() => {
  test.use({ allowStatuses: [404] })
  test('a stale Board link without projects stays empty', async ({ page }) => {
    await page.route(projects, (route) => route.fulfill({ json: { items: [], next_cursor: null } }))
    const link = `/en-US/tasks?view=board&project=${missing}`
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
    const link =
      view === 'board'
        ? `/en-US/tasks?view=board&project=${shop}&release=1.2.3`
        : `/en-US/${view}?project=${shop}`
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
    const link = `/en-US/tasks?view=board&project=${shop}&release=next&keep=yes`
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
    await expect(page).toHaveURL(`/en-US/tasks?view=board&project=${other.id}&keep=yes`)
    await expect
      .poll(() =>
        boards.find((url) => url.pathname === `/v1/projects/${other.id}/board`)?.searchParams.has('release'),
      )
      .toBe(false)
  })
})

test.describe(() => {
  test.use({ allowStatuses: [503] })

  /** Holds the next read of the project list and starts it the way the event stream does. */
  async function refreshProjects(page: Page) {
    const open = Promise.withResolvers<boolean>()
    const answer = Promise.withResolvers<number>()
    await page.route(
      '**/v1/events',
      async (route) => {
        await open.promise
        await route.fulfill({ contentType: 'text/event-stream', body: ': connected\n\n' })
      },
      { times: 1 },
    )
    return {
      async start() {
        await page.route(/\/v1\/projects\?/, async (route) => {
          const status = await answer.promise
          if (status === 200) await route.continue()
          else await route.fulfill({ status, json: { code: 'unavailable' } })
        })
        const asked = page.waitForRequest(/\/v1\/projects\?/)
        open.resolve(true)
        await asked
      },
      async finish(status: number) {
        const answered = page.waitForResponse(/\/v1\/projects\?/)
        answer.resolve(status)
        expect((await answered).status()).toBe(status)
      },
    }
  }

  for (const status of [200, 503]) {
    for (const view of ['board', 'releases']) {
      test(`${view} keeps an archived project while the list is read again with ${status}`, async ({
        page,
        request,
      }) => {
        await request.post(`${apiOrigin}/__mock/archive-project`)
        const refresh = await refreshProjects(page)
        await page.goto(`/en-US/${view}?project=${shop}${view === 'board' ? '&release=1.2.3' : ''}`)
        const project = page.getByRole('combobox', { name: 'Project' })
        const shown = async () => {
          await expect(project.locator('option:checked')).toHaveText('shop-api', { timeout: 1000 })
          if (view !== 'board') return
          await expect(page.getByRole('combobox', { name: 'Release' })).toHaveValue('1.2.3', {
            timeout: 1000,
          })
          await expect(page.getByRole('region', { name: 'New' })).toBeVisible({ timeout: 1000 })
        }
        await expect(project.locator('option:checked')).toHaveText('shop-api')
        if (view === 'board') await expect(page.getByRole('region', { name: 'New' })).toBeVisible()
        await refresh.start()
        await shown()
        await refresh.finish(status)
        // Let the answer reach the page before the last look.
        await page.evaluate(() => new Promise((done) => setTimeout(done, 300)))
        await shown()
      })
    }
  }

  test('a failed later page keeps the selected project in the select', async ({ page, request }) => {
    const other = await (await request.post(`${apiOrigin}/__mock/project-first?name=other`)).json()
    await page.route(/\/v1\/projects\?/, async (route) => {
      if (new URL(route.request().url()).searchParams.has('cursor'))
        return route.fulfill({ status: 503, json: { code: 'unavailable' } })
      const list = await (await route.fetch()).json()
      const items = list.items.filter((item: { id: string }) => item.id === other.id)
      await route.fulfill({ json: { ...list, items, next_cursor: 'later' } })
    })
    const failed = page.waitForResponse((r) => r.url().includes('cursor=later') && r.status() === 503)
    await page.goto(`/en-US/tasks?project=${shop}`)
    await failed
    const select = page.getByRole('combobox', { name: 'Project' })
    await expect(select).toHaveValue(shop)
    await expect(select.locator('option:checked')).toHaveText(shop)
  })
})
