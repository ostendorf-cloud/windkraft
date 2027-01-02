// SPDX-License-Identifier: Elastic-2.0

import { settingsInventory } from '../app/utils/settings-tabs.ts'
import type { BrowserContext, Locator, Page } from '@playwright/test'
import {
  accessibilityFindings,
  apiOrigin,
  expect,
  expectPending,
  holdRequests,
  serverError,
  signIn,
  test,
} from './fixtures'

// The settings ask for the webhook of the person, which the mock does not have.
test.use({ allowStatuses: [404] })

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

interface TabCase {
  value: string
  names: Record<'en-US' | 'de-DE', string>
  cards: string[]
}

const tabs: TabCase[] = [
  {
    value: 'general',
    names: { 'en-US': 'General', 'de-DE': 'Allgemein' },
    cards: ['Notifications'],
  },
  {
    value: 'work',
    names: { 'en-US': 'Work', 'de-DE': 'Arbeit' },
    cards: ['Scheduler', 'Task limits', 'Suggestions', 'Global decisions', 'Models for opinions'],
  },
  {
    value: 'orchestrator',
    names: { 'en-US': 'Orchestrator', 'de-DE': 'Orchestrator' },
    cards: ['Orchestrator', 'Authority', 'Limits, rules and token'],
  },
  {
    value: 'usage',
    names: { 'en-US': 'Usage', 'de-DE': 'Verbrauch' },
    cards: ['Budgets', 'Usage review', 'Computers that report usage'],
  },
  {
    value: 'connections',
    names: { 'en-US': 'Connections', 'de-DE': 'Verbindungen' },
    cards: ['GitHub login of the runner hosts', 'Sources'],
  },
]

const navigation = (page: Page) =>
  page.getByRole('navigation', { name: /Settings groups|Bereiche der Einstellungen/ })
const tab = (page: Page, name: string) => navigation(page).getByRole('link', { name, exact: true })
const cardHeadings = (page: Page) => page.getByRole('main').getByRole('heading', { level: 2 })
const heading = (page: Page, name: string) => page.getByRole('heading', { name, level: 2, exact: true })

/** Waits until the cards of the open tab have their data: axe skips a disabled button. */
async function loaded(page: Page) {
  await expect(page.getByRole('main').getByRole('heading', { level: 2 }).first()).toBeVisible()
  await expect(page.getByRole('main').locator('[data-slot="skeleton"]')).toHaveCount(0)
}

/**
 * Says whether the top of an element can be seen. `toBeInViewport` does not notice what lies on top of it,
 * such as the sticky line at the top of the app.
 */
const uncovered = (element: Locator) =>
  element.evaluate((el) => {
    const box = el.getBoundingClientRect()
    return el.contains(document.elementFromPoint(box.x + 1, box.y + 1))
  })

/** Holds the answers of one path until the returned function is called. */
async function hold(context: BrowserContext, path: string) {
  let release = () => {}
  const held = new Promise<void>((resolve) => (release = resolve))
  await context.route(`${apiOrigin}${path}`, async (route) => {
    await held
    await route.continue()
  })
  return async () => {
    const answered = context.waitForEvent('requestfinished', (r) => r.url() === `${apiOrigin}${path}`)
    release()
    await answered
  }
}

const top = async (page: Page, id: string) => (await page.locator(`#${id}`).boundingBox())!.y

for (const [group, ids] of Object.entries(settingsInventory)) {
  test(`legacy addresses open the ${group} group`, async ({ page }) => {
    const name = tabs.find((entry) => entry.value === group)!.names['en-US']
    await page.goto(`/en-US/settings?tab=${group}`)
    await expect(tab(page, name)).toHaveAttribute('aria-current', 'page')
    for (const id of ids) {
      await page.goto(`/en-US/settings#${id}`)
      await expect(tab(page, name)).toHaveAttribute('aria-current', 'page')
      await expect(page.locator(`#${id}`)).toBeInViewport()
    }
  })
}

test('each tab shows exactly its cards', async ({ page }) => {
  await page.goto('/en-US/settings')
  await expect(navigation(page).getByRole('link')).toHaveText(tabs.map((t) => t.names['en-US']))
  await expect(navigation(page)).toBeVisible()
  for (const { names, cards } of tabs) {
    await tab(page, names['en-US']).click()
    await expect(cardHeadings(page)).toHaveText(cards)
  }
})

test('the tab is in the address', async ({ page }) => {
  await page.goto('/en-US/settings')
  await expect(tab(page, 'General')).toHaveAttribute('aria-current', 'page')

  await tab(page, 'Usage').click()
  await expect(page).toHaveURL(/\/settings\?tab=usage$/)
  await page.reload()
  await expect(tab(page, 'Usage')).toHaveAttribute('aria-current', 'page')

  await page.getByRole('navigation').getByRole('link', { name: 'Projects' }).click()
  await expect(page.getByRole('heading', { name: 'Projects', level: 1 })).toBeVisible()
  await page.goBack()
  await expect(page).toHaveURL(/\/settings\?tab=usage$/)
  await expect(tab(page, 'Usage')).toHaveAttribute('aria-current', 'page')

  await tab(page, 'General').click()
  await expect(page).toHaveURL(/\/en-US\/settings\?tab=general$/)

  await page.goto('/en-US/settings?tab=nope')
  await expect(tab(page, 'General')).toHaveAttribute('aria-current', 'page')

  await page.goto('/en-US/settings#budgets')
  await expect(tab(page, 'Usage')).toHaveAttribute('aria-current', 'page')
  await tab(page, 'Work').click()
  await expect(page).toHaveURL(/\/settings\?tab=work$/)
  await expect(tab(page, 'Work')).toHaveAttribute('aria-current', 'page')
})

test('a link to a card opens its tab and shows it', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 500 })
  await page.goto('/en-US/settings#sources')
  await expect(tab(page, 'Connections')).toHaveAttribute('aria-current', 'page')
  await expect(heading(page, 'Sources')).toBeInViewport()

  // Only the hash changes on the open page.
  await page.evaluate(() => (location.hash = '#opinions'))
  await expect(tab(page, 'Work')).toHaveAttribute('aria-current', 'page')
  await expect(heading(page, 'Models for opinions')).toBeInViewport()
})

for (const [anchor, path, name, title] of [
  ['orchestrator-authority', '/v1/orchestrator', 'Orchestrator', 'Authority'],
  ['usage-review', '/v1/settings', 'Usage', 'Usage review'],
] as const) {
  test(`#${anchor} is shown when the answers come late`, async ({ page, context }) => {
    await page.setViewportSize({ width: 1280, height: 400 })
    const release = await hold(context, path)
    await page.goto(`/en-US/settings#${anchor}`)
    await expect(tab(page, name)).toHaveAttribute('aria-current', 'page')
    await release()
    await loaded(page)
    const titleHeading = page.getByRole('heading', { name: title, exact: true })
    await expect(titleHeading).toBeInViewport()
    await expect.poll(() => uncovered(titleHeading)).toBe(true)
    await expect.poll(() => top(page, anchor)).toBeLessThan(100)
  })
}

for (const [anchor, title] of [
  ['budgets', 'Budgets'],
  ['orchestrator-authority', 'Authority'],
] as const) {
  test(`the title of #${anchor} is below the header of a phone`, async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 740 })
    await page.goto(`/en-US/settings#${anchor}`)
    await loaded(page)
    const titleHeading = page.getByRole('heading', { name: title, exact: true })
    await expect(titleHeading).toBeInViewport()
    await expect.poll(() => uncovered(titleHeading)).toBe(true)
  })
}

test('a late answer does not move the page after the person scrolled', async ({ page, context }) => {
  await page.setViewportSize({ width: 1280, height: 300 })
  const release = await hold(context, '/v1/settings')
  await page.goto('/en-US/settings#usage-review')
  await expect(heading(page, 'Usage review')).toBeInViewport()
  await page.mouse.move(600, 150)
  await page.mouse.wheel(0, -5000)
  await expect.poll(() => page.evaluate(() => window.scrollY)).toBe(0)
  await release()
  await loaded(page)
  // The budgets above the card are there now, and the page stayed at its top.
  await expect(page.getByRole('button', { name: 'Add a budget' })).toBeAttached()
  await expect.poll(() => top(page, 'usage-review')).toBeGreaterThan(300)
  expect(await page.evaluate(() => window.scrollY)).toBe(0)
})

test('typed input stays while another tab is open', async ({ page }) => {
  await page.goto('/en-US/settings?tab=work')
  await page.getByLabel('Runs').fill('17')
  const saved = page.waitForResponse(
    (response) => response.request().method() === 'PUT' && response.url().endsWith('/settings'),
  )
  await tab(page, 'Usage').click()
  await expect(page.getByLabel('Runs')).toBeHidden()
  await tab(page, 'Work').click()
  await expect(page).toHaveURL(/settings\?tab=work$/)
  expect((await saved).ok()).toBe(true)
  await expect(page.getByLabel('Runs')).toHaveValue('17')
  await page.reload()
  await expect(page.getByLabel('Runs')).toHaveValue('17')
})

test('opening Settings with the keyboard focuses the heading without outlining it', async ({ page }) => {
  await page.goto('/en-US/projects')
  await page.getByRole('button', { name: 'Account menu' }).press('Enter')
  await page.getByRole('menuitem', { name: 'Settings' }).press('Enter')
  const heading = page.getByRole('heading', { level: 1, name: 'Settings' })
  await expect(heading).toBeFocused()
  await expect(heading).toHaveCSS('outline-style', 'none')
})

test('the tabs work with the keyboard', async ({ page }) => {
  await page.goto('/en-US/settings')
  await loaded(page)
  await tab(page, 'General').focus()
  await page.keyboard.press('Tab')
  await expect(tab(page, 'Work')).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(tab(page, 'Work')).toHaveAttribute('aria-current', 'page')
})

test('Authority wins over the query and its permalink works in a fresh page', async ({ page, context }) => {
  await page.goto('/en-US/settings?tab=work#orchestrator-authority')
  await expect(tab(page, 'Orchestrator')).toHaveAttribute('aria-current', 'page')
  const link = page.getByRole('link', { name: 'Link to Authority' })
  const href = await link.getAttribute('href')
  expect(href).toBe('/en-US/settings?tab=orchestrator#orchestrator-authority')
  const fresh = await context.newPage()
  await fresh.goto(href!)
  await expect(heading(fresh, 'Authority')).toBeInViewport()
  await fresh.close()
  await page.goto('/de-DE/settings#api-tokens')
  await expect(page).toHaveURL('/de-DE/account?panel=api-keys')
  await expect(page.locator('#api-tokens')).toBeInViewport()
})

test('the language switch keeps the tab', async ({ page }) => {
  await page.goto('/en-US/settings?tab=connections')
  await page.getByRole('button', { name: 'Account menu' }).click()
  await page.getByRole('menuitem', { name: 'Language' }).click()
  await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
  await expect(page).toHaveURL(/\/de-DE\/settings\?tab=connections$/)
  await expect(tab(page, 'Verbindungen')).toHaveAttribute('aria-current', 'page')
})

for (const locale of ['en-US', 'de-DE'] as const) {
  test(`every tab fits a phone in ${locale}`, async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 })
    await page.goto(`/${locale}/settings`)
    for (const { value, names } of tabs) {
      const trigger = tab(page, names[locale])
      await trigger.scrollIntoViewIfNeeded()
      const box = (await trigger.boundingBox())!
      expect(box.x).toBeGreaterThanOrEqual(0)
      expect(box.x + box.width).toBeLessThanOrEqual(360)
      expect(box.height).toBeGreaterThanOrEqual(44)
      await trigger.click()
      await expect(trigger).toHaveAttribute('aria-current', 'page')
      await loaded(page)
      const sideways = await page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
      )
      expect(sideways, value).toBeLessThanOrEqual(0)
    }
  })

  for (const scheme of ['light', 'dark'] as const) {
    test(`no tab has a finding in ${scheme} mode in ${locale}`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme })
      await page.goto(`/${locale}/settings`)
      for (const { value, names } of tabs) {
        await tab(page, names[locale]).click()
        await loaded(page)
        expect(await accessibilityFindings(page), value).toEqual([])
      }
    })
  }
}

test('the empty list of incoming leads to the sources', async ({ page }) => {
  await page.route(/\/v1\/incoming\?/, (route) => route.fulfill({ json: { items: [] } }))
  await page.goto('/en-US/incoming')
  await expect(page.locator('main').getByRole('link', { name: 'Go to the sources' })).toHaveAttribute(
    'href',
    '/en-US/settings?tab=connections#sources',
  )
})

test('the account menu opens personal settings and old links focus the right section', async ({ page }) => {
  await page.goto('/en-US/settings')
  await page.getByRole('button', { name: 'Account menu' }).press('Enter')
  await page.getByRole('menuitem', { name: 'Account', exact: true }).press('Enter')
  await expect(page).toHaveURL('/en-US/account')
  await expect(page.locator('#appearance')).toBeVisible()
  await expect(navigation(page)).toHaveCount(0)
  for (const hash of ['account', 'appearance']) {
    await page.goto('/en-US/settings#' + hash)
    await expect(page).toHaveURL('/en-US/account#' + hash)
    await expect(page.locator(hash === 'account' ? '#account h1' : '#appearance')).toBeFocused()
  }
})

test.describe('saving a draft', () => {
  test.use({ allowStatuses: [404, 500] })
  test('a rejected edit stays in the field and the retry persists it', async ({ page }) => {
    await page.goto('/en-US/settings?tab=work')
    const runs = page.getByLabel('Runs')
    await expect(runs).toBeVisible()
    await page.route(apiOrigin + '/v1/settings', async (route) => {
      if (route.request().method() !== 'PUT') return route.continue()
      await route.fulfill({ status: 500, json: { code: 'internal' } })
      await page.unroute(apiOrigin + '/v1/settings')
    })
    await runs.fill('23')
    await runs.press('Enter')
    const retry = page.locator('#task-limits').getByRole('button', { name: 'Try again' })
    await expect(retry).toBeVisible()
    await expect(runs).toHaveValue('23')
    await retry.click()
    await expect(page.getByText('Limits saved')).toBeVisible()
    await page.reload()
    await expect(runs).toHaveValue('23')
  })

  test('the retry keeps the focus while it runs and after it fails', async ({ page }) => {
    await page.goto('/en-US/settings?tab=work')
    const requests = await holdRequests(page, 'PUT', /\/v1\/settings$/)
    const runs = page.getByLabel('Runs')
    await runs.fill('23')
    await runs.press('Enter')
    await expect.poll(requests.count).toBe(1)
    requests.release(serverError)
    const retry = page.locator('#task-limits').getByRole('button', { name: 'Try again' })
    // Leaving the field sends the draft again, while the focus arrives on the button.
    await retry.focus()
    await expect.poll(requests.count).toBe(2)
    await expectPending(retry)
    requests.release(serverError)
    await expect(retry).not.toHaveAttribute('aria-disabled', 'true')
    await expect(retry).toBeFocused()
    await page.keyboard.press('Enter')
    await expect.poll(requests.count).toBe(3)
    requests.release()
    await expect(page.getByText('Limits saved')).toBeVisible()
    expect(requests.count()).toBe(3)
  })

  for (const reject of [false, true]) {
    test(
      'the last two edits survive a delayed whole-object write' + (reject ? ' after retry' : ''),
      async ({ page }) => {
        const bodies: unknown[] = []
        await page.goto('/en-US/settings?tab=work')
        const runs = page.getByLabel('Runs')
        await expect(runs).toBeVisible()
        const gate = Promise.withResolvers<undefined>()
        const started = Promise.withResolvers<undefined>()
        await page.route(apiOrigin + '/v1/settings', async (route) => {
          if (route.request().method() === 'PUT') {
            bodies.push(route.request().postDataJSON())
            if (reject && bodies.length === 2)
              return route.fulfill({ status: 500, json: { code: 'internal' } })
            started.resolve(undefined)
            await gate.promise
          }
          await route.continue()
        })
        await runs.fill('19')
        await runs.blur()
        await started.promise
        const minutes = page.getByLabel('Run time (minutes)')
        await minutes.fill('180')
        await minutes.blur()
        const cost = page.getByLabel('Cost (USD)')
        const storedCost = await cost.inputValue()
        await cost.fill('unfinished')
        const persisted = page.waitForResponse(
          (response) =>
            response.ok() &&
            response.url().endsWith('/v1/settings') &&
            response.request().method() === 'PUT' &&
            response.request().postDataJSON().task_limits.runs === 19 &&
            response.request().postDataJSON().task_limits.run_seconds === 180 * 60,
        )
        gate.resolve(undefined)
        if (reject) {
          const limits = page.locator('#task-limits')
          await expect(limits.getByRole('alert')).toBeVisible()
          await expect(cost).toHaveValue('unfinished')
          await limits.getByRole('button', { name: 'Try again' }).click()
        }
        await persisted
        if (reject) expect(bodies[2]).toEqual(bodies[1])
        await expect(cost).toHaveValue('unfinished')
        await page.reload()
        await expect(runs).toHaveValue('19')
        await expect(minutes).toHaveValue('180')
        await expect(cost).toHaveValue(storedCost)
      },
    )
  }
})

for (const [id, original, temporary] of [
  ['quiet-from', '22:00', '20:30'],
  ['away-until', '2099-01-02T08:30', '2099-01-02T09:15'],
] as const) {
  test('restoring ' + id + ' before the first reply survives reload', async ({ page }) => {
    await page.goto('/en-US/settings')
    const field = page.locator('#' + id)
    const endpoint = apiOrigin + '/v1/me/notifications'
    await expect(page.locator('#away-until')).toBeVisible()
    if (id === 'quiet-from') await page.locator('#quiet-hours').click()
    else {
      const read = page.waitForResponse((r) => r.url() === endpoint && r.request().method() === 'GET')
      await field.fill(original)
      await field.blur()
      await read
      await page.reload()
    }
    await expect(field).toHaveValue(original)
    const gate = Promise.withResolvers<undefined>()
    const started = Promise.withResolvers<undefined>()
    let writes = 0
    await page.route(endpoint, async (route) => {
      if (route.request().method() === 'PUT' && ++writes === 1) {
        started.resolve(undefined)
        await gate.promise
      }
      await route.continue()
    })
    await field.fill(temporary)
    await field.blur()
    await started.promise
    await field.fill(original)
    await field.blur()
    const restored = page.waitForResponse(
      (r) => r.url() === endpoint && r.request().method() === 'PUT' && writes === 2,
    )
    gate.resolve(undefined)
    await restored
    await page.reload()
    await expect(field).toHaveValue(original)
  })
}

test('notification replies keep unfinished times and restored values clear errors', async ({ page }) => {
  await page.goto('/en-US/settings')
  await page.locator('#quiet-hours').click()
  const from = page.locator('#quiet-from')
  const to = page.locator('#quiet-to')
  const away = page.locator('#away-until')
  await expect(from).toHaveValue('22:00')
  const endpoint = apiOrigin + '/v1/me/notifications'
  const refreshed = () => page.waitForResponse((r) => r.url() === endpoint && r.request().method() === 'GET')
  for (const [first, second, before, after, invalid] of [
    [from, to, '20:30', '06:15', '20:30'],
    [away, away, '2099-01-02T08:30', '2099-01-02T09:15', '2001-01-01T10:00'],
  ] as const) {
    const gate = Promise.withResolvers<undefined>()
    const started = Promise.withResolvers<undefined>()
    await page.route(endpoint, async (route) => {
      if (route.request().method() === 'PUT') {
        started.resolve(undefined)
        await gate.promise
      }
      await route.continue()
    })
    await first.fill(before)
    await first.blur()
    await started.promise
    await second.fill(after)
    const read = refreshed()
    gate.resolve(undefined)
    await read
    await expect(second).toHaveValue(after)
    const saved = refreshed()
    await second.blur()
    await saved
    await page.reload()
    await expect(second).toHaveValue(after)
    await second.fill(invalid)
    await second.blur()
    await expect(second).toHaveAttribute('aria-invalid', 'true')
    await second.fill(after)
    await second.blur()
    await expect(second).toHaveAttribute('aria-invalid', 'false')
  }
  await expect(from).toHaveValue('20:30')
})

test('model tiles share a row on desktop and stack on a phone', async ({ page }) => {
  const result = await page.request.patch(apiOrigin + '/v1/orchestrator', {
    data: {
      mode: 'built-in',
      sort_run: { provider: 'claude', model: 'haiku' },
      decide_run: { provider: 'claude', model: 'sonnet' },
    },
  })
  expect(result.ok()).toBe(true)
  await page.goto('/en-US/settings?tab=orchestrator')
  const small = page.getByRole('group', { name: 'Own choice for the small model' })
  const strong = page.getByRole('group', { name: 'Own choice for the strong model' })
  await expect(small.getByLabel('Model', { exact: true })).toHaveValue('haiku')
  await expect(strong.getByLabel('Model', { exact: true })).toHaveValue('sonnet')
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 900 })
    const left = (await small.boundingBox())!
    const right = (await strong.boundingBox())!
    if (width === 1440) {
      expect(left.x + left.width).toBeLessThan(right.x)
      expect(left.y).toBeCloseTo(right.y, 0)
    } else {
      expect(left.y + left.height).toBeLessThan(right.y)
    }
    for (const tile of [small, strong]) {
      expect(await tile.evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0)
    }
  }
})
