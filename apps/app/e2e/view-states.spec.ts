// SPDX-License-Identifier: Elastic-2.0

import type { BrowserContext, Locator, Page } from '@playwright/test'
import type { SettingsTab } from '../app/utils/settings-tabs.ts'
import { accessibilityFindings, apiOrigin, chooseFromMenu, expect, signIn, taskId, test } from './fixtures'
import { decisionId } from './mock-decisions.ts'
import { problem } from './mock-problem'

// Everything that reads data has the same states: a skeleton in the shape of the content, one alert with
// a retry, an empty state with the next step, or the content.

test.beforeEach(async ({ page: _page, context }) => {
  await signIn(context)
})

const fail = { status: 500, contentType: 'application/problem+json', body: '{"code":"internal"}' }
const failing = (page: Page, url: RegExp) => page.route(url, (route) => route.fulfill(fail))
/** A read that never answers. On the context: the fixtures wait for the routes of the page. */
const hanging = (context: BrowserContext, url: RegExp) => context.route(url, () => {})

const card = (page: Page, heading: string) =>
  page
    .locator('[data-slot="card"]')
    .filter({ has: page.getByRole('heading', { name: heading, exact: true }) })

/** The alerts of failed reads: a task or a form can have alerts of its own, without a retry. */
const loadErrors = (place: Locator) =>
  place.getByRole('alert').filter({ has: place.page().getByRole('button', { name: 'Try again' }) })

/** The one alert of a failed read in `place`: an icon, a title, a sentence and the retry. */
async function expectLoadError(place: Locator) {
  const alert = loadErrors(place)
  await expect(alert).toHaveCount(1)
  await expect(alert.locator('> svg')).toBeVisible()
  await expect(alert.locator('[data-slot="alert-title"]')).toHaveText(/\S/)
  await expect(alert.locator('p')).toHaveText(/\S/)
  await expect(alert.getByRole('button', { name: 'Try again' })).toBeVisible()
  return alert
}

interface Failure {
  name: string
  address: string
  request: RegExp
  /** Opens a dialog first, when the place is in one. */
  open?: (page: Page) => Promise<void>
  place: (page: Page) => Locator
  /** What shows once the read works again. */
  content: (page: Page) => Locator
}

const task = `/en-US/tasks/${taskId(1)}`
const main = (page: Page) => page.locator('#main')
const settingsCard = (
  tab: SettingsTab | 'account',
  name: string,
  request: RegExp,
  content: (place: Locator) => Locator,
): Failure => ({
  name: `settings, ${name}`,
  address: tab === 'account' ? '/en-US/account?panel=api-keys' : `/en-US/settings?tab=${tab}`,
  request,
  place: (page) => card(page, name),
  content: (page) => content(card(page, name)),
})
const button = (name: string) => (place: Locator) => place.getByRole('button', { name })

const failures: Failure[] = [
  {
    name: 'a list page',
    address: '/en-US/tasks',
    request: /\/v1\/tasks(\?.*)?$/,
    place: main,
    content: (page) => page.locator(`#main a[href*="task"]`).first(),
  },
  {
    name: 'a detail page',
    address: task,
    request: new RegExp(`/v1/tasks/${taskId(1)}$`),
    place: main,
    content: (page) => main(page).getByRole('heading', { level: 1 }),
  },
  {
    name: 'the runners on Overview',
    address: '/en-US?details=runners',
    request: /\/v1\/runners(\?.*)?$/,
    place: (page) => page.getByTestId('overview-details').getByRole('region', { name: 'Runners' }),
    content: (page) => page.getByTestId('overview-host').first(),
  },
  {
    name: 'a card on Usage',
    address: '/en-US/usage',
    request: /\/v1\/usage(\/series)?\?.*group_by=model/,
    place: (page) => page.getByTestId('usage-models'),
    content: (page) => page.getByTestId('usage-model-row').first(),
  },
  {
    name: 'a card on Activity',
    address: '/en-US/activity',
    request: /\/v1\/runs\/endings/,
    place: (page) => page.getByTestId('activity-endings'),
    content: (page) => page.getByTestId('activity-endings-chart'),
  },
  {
    name: 'the comments of a task',
    address: task,
    request: /\/v1\/tasks\/[^/]+\/comments/,
    place: (page) => page.getByRole('region', { name: 'Comments' }),
    content: (page) => page.getByRole('region', { name: 'Comments' }).getByRole('listitem').first(),
  },
  {
    name: 'the usage of a task',
    address: task,
    request: /\/v1\/tasks\/[^/]+\/usage/,
    place: (page) => page.getByTestId('task-usage'),
    content: (page) => page.getByTestId('task-usage').locator('table, [data-slot="empty"]'),
  },
  settingsCard('work', 'Suggestions', /\/v1\/settings$/, (place) => place.getByRole('combobox').first()),
  settingsCard('work', 'Models for opinions', /\/v1\/settings$/, button('Add model')),
  settingsCard('usage', 'Usage review', /\/v1\/settings$/, (place) => place.getByRole('switch').first()),
  settingsCard('work', 'Task limits', /\/v1\/settings$/, (place) => place.getByLabel('Runs')),
  settingsCard('orchestrator', 'Orchestrator', /\/v1\/orchestrator$/, (place) =>
    place.getByRole('combobox').first(),
  ),
  settingsCard('orchestrator', 'Limits, rules and token', /\/v1\/orchestrator\/rules/, button('Add rule')),
  settingsCard('work', 'Scheduler', /\/v1\/scheduler$/, (place) =>
    place.getByRole('heading', { level: 3 }).first(),
  ),
  settingsCard('connections', 'GitHub login of the runner hosts', /\/v1\/runner-login$/, button('Change')),
  settingsCard('usage', 'Budgets', /\/v1\/budgets$/, button('Add a budget')),
  settingsCard('general', 'Notifications', /\/v1\/me\/notifications$/, (place) =>
    place.getByText('Quiet hours').first(),
  ),
  settingsCard('general', 'Notifications', /\/v1\/me\/webhook$/, (place) => place.locator('#webhook-url')),
  settingsCard('connections', 'Sources', /\/v1\/sources/, button('Add a source')),
  settingsCard('account', 'API tokens', /\/v1\/me\/tokens$/, button('New token')),
  settingsCard('work', 'Global decisions', /\/v1\/settings$/, (place) => place.getByRole('combobox')),
  {
    name: 'the concept of a project',
    // With a search: the page hides the card of a project that was never read and has no records.
    address: '/en-US/decisions?project=0192f0a0-0000-7000-8000-000000000010&q=memory',
    request: /\/v1\/projects\/[^/]+\/concept/,
    place: (page) => card(page, 'Concept'),
    content: (page) => card(page, 'Concept').locator('[data-slot="empty"]'),
  },
  {
    name: 'the dialog for metrics',
    address: '/en-US/runners',
    request: /\/v1\/runners\/[^/]+\/metrics/,
    open: async (page) => {
      await page
        .getByRole('button', { name: /actions|more/i })
        .first()
        .click()
      await page.getByRole('menuitem', { name: 'Metrics' }).click()
    },
    place: (page) => page.getByRole('dialog'),
    content: (page) => page.getByTestId('runner-metrics-charts'),
  },
  {
    name: 'the dialog for asking models',
    address: task,
    request: /\/v1\/settings$/,
    open: (page) => page.getByRole('button', { name: 'Ask several models' }).click(),
    place: (page) => page.getByRole('dialog'),
    content: (page) => page.getByRole('dialog').getByRole('button', { name: 'Add model' }),
  },
  {
    name: 'the dialog for host setup',
    address: '/en-US/runners?tab=hosts',
    request: /\/v1\/runners\/[^/]+$/,
    open: (page) =>
      page.getByTestId('host-vm-managed').getByRole('button', { name: 'Set up', exact: true }).click(),
    place: (page) => page.getByRole('dialog'),
    content: (page) => page.getByRole('dialog').getByRole('checkbox').first(),
  },
]

test.describe('a failed read', () => {
  // A person without a webhook gets 404, which the app reads as "none".
  test.use({ allowStatuses: [500, 404] })

  for (const item of failures) {
    test(`${item.name} (${item.request.source}): one alert, and the retry brings the content`, async ({
      page,
    }) => {
      await failing(page, item.request)
      await page.goto(item.address)
      await item.open?.(page)
      const alert = await expectLoadError(item.place(page))
      await page.unroute(item.request)
      await alert.getByRole('button', { name: 'Try again' }).click()
      await expect(item.content(page)).toBeVisible()
      await expect(loadErrors(item.place(page))).toHaveCount(0)
    })
  }

  test('a failed refresh keeps the list and shows the alert above it', async ({ page }) => {
    await page.goto(task)
    const comments = page.getByRole('region', { name: 'Comments' })
    await expect(comments.getByRole('listitem').first()).toBeVisible()
    // The read after the new comment fails.
    await page.route(/\/v1\/tasks\/[^/]+\/comments/, (route) =>
      route.request().method() === 'GET' ? route.fulfill(fail) : route.fallback(),
    )
    await comments.getByRole('textbox').fill('Please check again')
    await comments.getByRole('button', { name: 'Add comment' }).click()
    await expectLoadError(comments)
    await expect(comments.getByRole('listitem').first()).toBeVisible()
  })
})

// The server refuses the command without a release version, and says so.
test.describe('a refused read', () => {
  test.use({ allowStatuses: [409] })

  test('the command of a host shows the reason of the server', async ({ page }) => {
    const reason = 'This server has no release version'
    const refused = problem(409, 'conflict', reason)
    await page.route(/\/v1\/hosts\/[^/]+\/command$/, (route) =>
      route.fulfill({ status: refused.status, json: refused.body }),
    )
    await page.goto('/en-US/runners?tab=hosts')
    await chooseFromMenu(page.getByTestId('host-vm-managed'), 'New command')
    await expect(await expectLoadError(page.getByRole('dialog'))).toContainText(reason)
  })
})

test.describe('a failed search for a dependency', () => {
  test.use({ allowStatuses: [500] })

  test('shows the alert and no empty list', async ({ page }) => {
    await page.goto(task)
    await page.getByRole('button', { name: 'Edit the task' }).click()
    const dialog = page.getByRole('dialog')
    await failing(page, /\/v1\/tasks\?/)
    await dialog.getByRole('combobox', { name: 'Waits for' }).click()
    await expectLoadError(dialog)
    await expect(page.getByRole('listbox')).toHaveCount(0)
  })
})

const noUsage = {
  steps: [],
  total: {
    runs: 0,
    run_seconds: 0,
    requests: 0,
    costed_requests: 0,
    input_tokens: 0,
    output_tokens: 0,
    cache_creation_tokens: 0,
    cache_read_tokens: 0,
    cost_usd: 0,
    cache_share: null,
    split_requests: 0,
    cost_by_kind: null,
    cache_saved_usd: null,
  },
}

test.describe('a failed refresh of an empty answer', () => {
  test.use({ allowStatuses: [500] })

  test('the usage of a task without an ended run stays empty', async ({ page }) => {
    let broken = false
    let failed = 0
    await page.route(/\/v1\/tasks\/[^/]+\/usage/, (route) => {
      if (!broken) return route.fulfill({ json: noUsage })
      failed++
      return route.fulfill(fail)
    })
    await page.goto(task)
    const usage = page.getByTestId('task-usage')
    await expectEmpty(usage, 'after the first one')
    // A new comment reads the task again, with its usage.
    broken = true
    const comments = page.getByRole('region', { name: 'Comments' })
    await comments.getByRole('textbox').fill('Please check again')
    const answered = page.waitForResponse((response) => response.url().endsWith('/usage'))
    await comments.getByRole('button', { name: 'Add comment' }).click()
    await answered
    await expect.poll(() => failed).toBeGreaterThan(0)
    await expect(comments.getByText('Please check again')).toBeVisible()
    await expectEmpty(usage, 'after the first one')
    await expect(loadErrors(usage)).toHaveCount(0)
  })
})

const loading = [
  { address: '/en-US/tasks', request: /\/v1\/tasks(\?.*)?$/, shape: 'rows', place: main },
  {
    address: '/en-US/tasks?view=board',
    request: /\/v1\/projects\/[^/]+\/board/,
    shape: 'board',
    place: main,
  },
  { address: '/en-US/usage', request: /\/v1\/usage(\/series)?\?/, shape: 'charts', place: main },
  { address: '/en-US/runners', request: /\/v1\/runners(\?.*)?$/, shape: 'cards', place: main },
  {
    address: '/en-US/settings?tab=usage',
    request: /\/v1\/budgets$/,
    shape: 'form',
    place: (page: Page) => card(page, 'Budgets'),
  },
  {
    address: `/en-US/decisions/${decisionId(1)}`,
    request: /\/v1\/decisions\/[^/?]+$/,
    shape: 'detail',
    place: main,
  },
]

test.describe('a read without an answer', () => {
  // A person without a webhook gets 404 on Settings.
  test.use({ allowStatuses: [404] })

  for (const item of loading) {
    test(`${item.address} loads as ${item.shape}`, async ({ page, context }) => {
      await hanging(context, item.request)
      await page.goto(item.address)
      const status = item.place(page).locator('[role="status"][data-shape]')
      await expect(status).toHaveCount(1)
      await expect(status).toHaveAttribute('data-shape', item.shape)
      await expect(status).toContainText('Loading')
    })
  }
})

test.describe('no empty range before the answer', () => {
  test.use({ allowStatuses: [500] })

  test('the models on Usage while they load', async ({ page, context }) => {
    await hanging(context, /\/v1\/usage(\/series)?\?.*group_by=model/)
    await page.goto('/en-US/usage')
    const models = page.getByTestId('usage-models')
    await expect(models.locator('[data-shape="chart"]')).toBeVisible()
    await expect(models).not.toContainText('No run ended and no session was reported in this range.')
  })

  test('the models on Usage when they failed', async ({ page }) => {
    await failing(page, /\/v1\/usage(\/series)?\?.*group_by=model/)
    await page.goto('/en-US/usage')
    const models = page.getByTestId('usage-models')
    await expectLoadError(models)
    await expect(models).not.toContainText('No run ended and no session was reported in this range.')
  })
})

/** The empty state in `place`: a dashed box that names the next step. */
async function expectEmpty(place: Locator, text: string) {
  const empty = place.locator('[data-slot="empty"]').filter({ hasText: text })
  await expect(empty).toBeVisible()
  await expect(empty).toHaveCSS('border-style', 'dashed')
}

const answer = (page: Page, url: RegExp, body: unknown) =>
  page.route(url, (route) => route.fulfill({ json: body }))

test.describe('empty settings', () => {
  test.use({ allowStatuses: [404] })

  test('the empty states of tokens and rules', async ({ page, request }) => {
    await request.post(`${apiOrigin}/__mock/empty`)
    await answer(page, /\/v1\/me\/tokens$/, { items: [] })
    await answer(page, /\/v1\/orchestrator\/rules/, { items: [] })
    await page.goto('/en-US/account?panel=api-keys')
    await expectEmpty(card(page, 'API tokens'), 'Create one')
    await expect(card(page, 'API tokens').getByRole('button', { name: 'New token' })).toHaveCount(1)
    await page.goto('/en-US/settings?tab=orchestrator')
    await expectEmpty(card(page, 'Limits, rules and token'), 'Add one to tell the orchestrator')
  })
})

test('the empty states of the comments and the usage of a task', async ({ page }) => {
  await answer(page, /\/v1\/tasks\/[^/]+\/comments/, { items: [], next_cursor: null })
  await answer(page, /\/v1\/tasks\/[^/]+\/usage/, noUsage)
  await page.goto(task)
  await expectEmpty(page.getByRole('region', { name: 'Comments' }), 'Write one')
  await expectEmpty(page.getByTestId('task-usage'), 'after the first one')
})

// The three states in both languages on a phone, and what axe says about them in both color modes.
const states = ['error', 'loading', 'empty']
const settingsReads = /\/v1\/(budgets|me\/tokens)$/
const statePaths = [
  ['settings?tab=usage', '#main'],
  ['account?panel=api-keys', '[role=dialog]'],
] as const

async function reach(page: Page, context: BrowserContext, state: string) {
  if (state === 'error') await failing(page, settingsReads)
  if (state === 'loading') await hanging(context, settingsReads)
  if (state === 'empty') {
    await answer(page, /\/v1\/budgets$/, [])
    await answer(page, /\/v1\/me\/tokens$/, { items: [] })
  }
}

const shown = (root: Locator, state: string) =>
  root.locator(
    state === 'error' ? '[role="alert"]' : state === 'loading' ? '[data-shape]' : '[data-slot="empty"]',
  )

test.describe('on a phone and in both color modes', () => {
  test.use({ allowStatuses: [500, 404] })

  for (const state of states) {
    for (const locale of ['en-US', 'de-DE']) {
      test(`${state} fits 360 px in ${locale}`, async ({ page, context }) => {
        await page.setViewportSize({ width: 360, height: 800 })
        await reach(page, context, state)
        for (const [path, selector] of statePaths) {
          await page.goto(`/${locale}/${path}`)
          await expect(shown(page.locator(selector), state).first()).toBeVisible()
          expect(
            await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth),
          ).toBeLessThanOrEqual(0)
          // Nothing of a title is cut off.
          for (const title of await page.locator(selector).locator('[data-slot="alert-title"]').all()) {
            expect(
              await title.evaluate((e) => [e.scrollWidth - e.clientWidth, e.scrollHeight - e.clientHeight]),
            ).toEqual([0, 0])
          }
        }
      })
    }

    for (const colorScheme of ['light', 'dark'] as const) {
      test(`axe finds nothing in the ${state} state, ${colorScheme}`, async ({ page, context }) => {
        await page.emulateMedia({ colorScheme })
        await reach(page, context, state)
        for (const [path, selector] of statePaths) {
          await page.goto(`/en-US/${path}`)
          await expect(shown(page.locator(selector), state).first()).toBeVisible()
          expect(await accessibilityFindings(page, selector)).toEqual([])
        }
      })
    }
  }
})

test.describe('phone task panel', () => {
  test.use({ viewport: { width: 360, height: 800 }, allowStatuses: [404] })
  for (const [locale, retry, closeLabel] of [
    ['en-US', 'Try again', 'Close the details'],
    ['de-DE', 'Erneut versuchen', 'Details schließen'],
  ] as const) {
    for (const colorScheme of ['light', 'dark'] as const) {
      for (const path of ['tasks?', 'inbox?', 'tasks?view=board&']) {
        test(`a missing task closes by keyboard on ${path}, ${locale}, ${colorScheme}`, async ({ page }) => {
          await page.emulateMedia({ colorScheme })
          const list = `/${locale}/${path}q=login&keep=yes`
          await page.goto(`${list}&task=${taskId(9999)}`)
          await expect(page.getByTestId('side-panel').getByRole('alert')).toBeVisible()
          // The task is not there, so a second try cannot help.
          await expect(page.getByRole('button', { name: retry })).toHaveCount(0)
          const close = page.getByRole('button', { name: closeLabel })
          await expect(close).toBeVisible()
          expect(await accessibilityFindings(page)).toEqual([])
          await close.focus()
          await expect(close).toBeFocused()
          await page.keyboard.press('Enter')
          await expect(page).toHaveURL(list)
          await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
          if (path !== 'inbox?') await expect(page.getByRole('searchbox')).toHaveValue('login')
        })
      }
    }
  }
  for (const [locale, retry, gone, tasks] of [
    ['en-US', 'Try again', 'The item does not exist any more.', 'Tasks'],
    ['de-DE', 'Erneut versuchen', 'Diesen Eintrag gibt es nicht mehr.', 'Aufgaben'],
  ] as const) {
    test(`the page of a missing task leads back to the tasks, ${locale}`, async ({ page }) => {
      await page.goto(`/${locale}/tasks/${taskId(9999)}`)
      const main = page.getByRole('main')
      await expect(main.getByRole('alert')).toContainText(gone)
      await expect(page.getByRole('button', { name: retry })).toHaveCount(0)
      expect(await accessibilityFindings(page)).toEqual([])
      await main.getByRole('link', { name: tasks, exact: true }).press('Enter')
      await expect(page).toHaveURL(new RegExp(`/${locale}/tasks$`))
      await expect(page.getByRole('heading', { name: tasks, level: 1 })).toBeFocused()
    })
  }
  test.describe('a server error', () => {
    test.use({ allowStatuses: [500] })
    for (const path of [`/en-US/tasks?task=${taskId(1)}`, `/en-US/tasks/${taskId(1)}`]) {
      test(`keeps the retry on ${path.includes('?') ? 'the panel' : 'the page'}`, async ({ page }) => {
        const task = `**/v1/tasks/${taskId(1)}`
        const problem = { status: 500, contentType: 'application/problem+json', body: '{"code":"internal"}' }
        await page.route(task, (route) => route.fulfill(problem))
        await page.goto(path)
        const retry = page.getByRole('button', { name: 'Try again' })
        await expect(retry).toBeVisible()
        await page.unroute(task)
        await retry.press('Enter')
        await expect(page.getByRole('heading', { name: 'Add cursor pagination' })).toBeVisible()
        await expect(retry).toHaveCount(0)
      })
    }
  })
  test('retry restores a disconnected detail', async ({ page }) => {
    await page.route(`**/v1/tasks/${taskId(1)}`, (route) => route.abort('aborted'), { times: 1 })
    await page.goto(`/en-US/tasks?task=${taskId(1)}`)
    await page.getByRole('button', { name: 'Try again' }).click()
    await expect(
      page.getByRole('region', { name: 'Task details' }).getByRole('heading').first(),
    ).toBeVisible()
  })
})
