// SPDX-License-Identifier: Elastic-2.0

import type { APIRequestContext, Locator, Page, Route } from '@playwright/test'
import { accessibilityFindings, apiOrigin, expect, signIn, taskId, test } from './fixtures'
import { account, fourProducts, red, useAccounts, week, green, yellow } from './provider-limits'

test.beforeEach(async ({ page: _page, context }) => {
  await signIn(context)
})

const needsYou = (page: Page) => page.getByTestId('overview-needs-you')
const details = (page: Page) => page.getByTestId('overview-details')

test('the root shows the overview and does not redirect', async ({ page }) => {
  await page.goto('/en-US')
  await expect(page.getByRole('heading', { name: 'Overview', level: 1 })).toBeVisible()
  await expect(page).not.toHaveURL(/inbox/)
  await expect(page.getByTestId('overview-counts')).toHaveText(/1 task running.*2 waiting for you/)
  for (const name of [/^Needs you/, /^Running now/, 'Accounts', 'Runners']) {
    await expect(page.getByRole('heading', { name, level: 2 })).toBeVisible()
  }
  await expect(page.getByTestId('overview-finished')).toContainText('Finished today')
  await expect(page.getByRole('link', { name: 'Overview', exact: true })).toHaveAttribute(
    'aria-current',
    'page',
  )
  // The details are behind a click.
  await expect(details(page)).toHaveCount(0)
  await expect(page.getByLabel('Range')).toHaveCount(0)
})

test('a row that needs you says what to do, in which step and since when', async ({ page }) => {
  await page.goto('/en-US')
  const rows = needsYou(page).getByRole('listitem')
  await expect(rows).toHaveCount(2)
  const plan = rows.filter({ hasText: 'Plan the export' })
  await expect(plan).toContainText('shop-api')
  await expect(plan).toContainText('Approve')
  await expect(plan).toContainText('Plan approval')
  await expect(plan).toContainText(/for \d/)
  await expect(rows.filter({ hasText: 'Choose the pagination' })).toContainText('Answer 3 questions')
  await needsYou(page).getByRole('link', { name: 'Show all' }).click()
  await expect(page).toHaveURL(/\/en-US\/inbox$/)
})

test('what the orchestrator works on is not on the overview, until it is off', async ({ page, request }) => {
  await page.goto('/de-DE')
  await expect(page.getByRole('heading', { name: /^Braucht dich/, level: 2 })).toBeVisible()
  await expect(needsYou(page).getByRole('listitem')).toHaveCount(2)
  await expect(needsYou(page)).not.toContainText('Fix login redirect')

  await request.post(`${apiOrigin}/__mock/orchestrator-off`)
  await page.goto('/en-US')
  await expect(needsYou(page).getByRole('listitem')).toHaveCount(4)
  await expect(needsYou(page)).toContainText('Fix login redirect')
})

test('a running task names its agent and runner, and a check has no agent', async ({ page, request }) => {
  await page.goto('/en-US')
  const running = page.getByTestId('overview-running')
  const row = running.getByRole('listitem').filter({ hasText: 'Add cursor pagination' })
  await expect(row).toContainText('Claude on workstation')
  await expect(row).toContainText('Implement')
  await request.post(`${apiOrigin}/__mock/step-status/${taskId(1)}/checking`)
  await page.reload()
  await expect(row).toContainText('Check without an agent')
  await expect(row).not.toContainText('workstation')
})

test('a wait opens with its reason, and never counts what waits for the person', async ({ page }) => {
  await page.goto('/en-US')
  const waiting = page.getByTestId('overview-waiting')
  const other = waiting.getByRole('button', { name: '1 waits for something else' })
  await expect(other).toHaveAttribute('aria-expanded', 'false')
  await expect(waiting).not.toContainText('for you')
  await other.click()
  await expect(other).toHaveAttribute('aria-expanded', 'true')
  await expect(waiting).toContainText('These tasks wait for a check on GitHub')
  await waiting.getByRole('link', { name: 'Show the hold-ups' }).click()
  await expect(page).toHaveURL(/\/activity\?view=hold-ups/)
})

test('Finished today leads to the activity, also with nothing finished', async ({ page }) => {
  await page.goto('/en-US')
  const card = page.getByTestId('overview-finished')
  await expect(card).toContainText(/\d+ tasks?.*0 releases/)
  await card.getByRole('link').click()
  await expect(page).toHaveURL(/\/en-US\/activity$/)
  await expect(page.getByRole('heading', { name: 'Activity', level: 1 })).toBeVisible()
})

for (const [locale, finished, overview, orchestrator, inbox] of [
  ['en-US', /Finished today/, 'Overview', 'Orchestrator', 'Inbox'],
  ['de-DE', /Heute fertig/, 'Übersicht', 'Orchestrator', 'Posteingang'],
] as const) {
  test(`Activity and Orchestrator lead back by keyboard, ${locale}`, async ({ page }) => {
    const main = page.getByRole('main')
    await page.goto(`/${locale}`)
    await main.getByRole('link', { name: finished }).press('Enter')
    await expect(page).toHaveURL(new RegExp(`/${locale}/activity$`))
    await main.getByRole('link', { name: overview, exact: true }).press('Enter')
    await expect(page).toHaveURL(new RegExp(`/${locale}$`))
    await expect(page.getByRole('heading', { name: overview, level: 1 })).toBeFocused()

    await page.goto(`/${locale}/inbox`)
    await main.getByRole('link', { name: orchestrator }).press('Enter')
    await expect(page).toHaveURL(new RegExp(`/${locale}/orchestrator$`))
    await main.getByRole('link', { name: inbox, exact: true }).press('Enter')
    await expect(page).toHaveURL(new RegExp(`/${locale}/inbox$`))
    await expect(page.getByRole('heading', { level: 1 })).toBeFocused()
  })
}

test.describe('with a project whose releases cannot be read', () => {
  test.use({ allowStatuses: [500] })

  test('Finished today says that its count is not complete, and tries again', async ({ page }) => {
    const url = /\/v1\/projects\/[^/]+\/releases(\?.*)?$/
    await page.route(url, (route) =>
      route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"code":"internal"}' }),
    )
    await page.goto('/en-US')
    const card = page.getByTestId('overview-finished')
    await expect(card).toContainText('The releases of today could not be counted in full.')
    await page.unroute(url)
    await card.getByRole('button', { name: 'Try again' }).click()
    await expect(card).not.toContainText('could not be counted')
  })
})

test('the sorting of a message on a host has no number and links to its session', async ({ page }) => {
  await page.route(`${apiOrigin}/v1/sessions?*`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    const live = body.items[0]
    body.items.unshift({
      ...live,
      id: '0192f0a0-0000-7000-8000-0000000005ee',
      task_id: null,
      task_number: null,
      task_title: null,
      message_id: '0192f0a0-0000-7000-8000-0000000012ee',
      opinion_round_id: null,
      step_key: 'sort',
      step_name: 'Sort',
    })
    await route.fulfill({ response, json: body })
  })
  await page.goto('/en-US?details=runners')
  const row = page
    .getByTestId('overview-host')
    .first()
    .getByRole('link', { name: /Sorting a message/ })
  await expect(row).toBeVisible()
  await expect(row).not.toContainText('#0')
  await expect(row).toHaveAttribute('href', '/en-US/sessions/0192f0a0-0000-7000-8000-0000000005ee')
})

const products = ['Claude', 'Codex', 'Antigravity', 'OpenCode']
/** One account of each product with its limit used up: only such a product is in the status line. */
const usedUp = () => products.map((name) => account(name.toLowerCase(), [week(0, 2)]))

test('the status line shows only warnings', async ({ page }) => {
  await useAccounts(page, fourProducts())
  await page.goto('/en-US/tasks')
  await expect(page.getByRole('heading', { name: 'Tasks', level: 1 })).toBeVisible()
  await expect(page.getByTestId('phone-limit')).toHaveCount(1)
  await expect(page.getByTestId('status-line')).toHaveCount(0)

  const paused = { ...account('codex', [green()]), paused_until: '2099-01-01T00:00:00Z' }
  await useAccounts(page, [account('claude', [week(0, 2)]), paused as never, account('opencode', [red()])])
  await page.reload()
  const line = page.getByTestId('status-line')
  await expect(line.getByTestId('status-claude')).toContainText(/0\s?%, [12]\s?h/)
  await expect(line.getByTestId('status-codex')).toContainText('paused until')
  await expect(line.getByTestId('status-opencode')).toHaveCount(0)
})

/** The images of a product in the status line that are shown, with the file each one loads. */
const shownLogos = (page: Page, provider: string) =>
  page
    .getByTestId(`status-${provider}`)
    .locator('img')
    .evaluateAll((images) =>
      (images as HTMLImageElement[])
        .filter((image) => getComputedStyle(image).display !== 'none')
        .map((image) => ({ file: image.src.split('/').pop(), loaded: image.naturalWidth > 0 })),
    )

test('the status line shows the logo of each product, named for screen readers', async ({ page }) => {
  await useAccounts(page, usedUp())
  await page.goto('/en-US/tasks')
  const line = page.getByTestId('status-line')
  for (const name of products) {
    const item = line.getByTestId(`status-${name.toLowerCase()}`)
    await expect(item.getByRole('img', { name, exact: true })).toBeVisible()
    await expect(item.getByRole('img')).toHaveCount(1)
    await expect.poll(async () => (await shownLogos(page, name.toLowerCase()))[0]?.loaded).toBe(true)
    await expect(line.getByText(name, { exact: true })).toHaveCount(0)
  }
  await line.getByTestId('status-codex').click()
  await expect(page.getByRole('dialog').getByText('Codex', { exact: true })).toBeVisible()
})

for (const [chosen, system] of [
  ['dark', 'light'],
  ['light', 'dark'],
] as const) {
  test(`the logos follow the ${chosen} theme of the app, not the ${system} one of the system`, async ({
    page,
  }) => {
    await useAccounts(page, usedUp())
    await page.emulateMedia({ colorScheme: system })
    await page.addInitScript((mode) => localStorage.setItem('ui-color-mode', mode), chosen)
    await page.goto('/en-US/tasks')
    for (const provider of ['codex', 'opencode']) {
      await expect
        .poll(() => shownLogos(page, provider))
        .toEqual([{ file: `${provider}-${chosen}.svg`, loaded: true }])
    }
  })
}

test('an account on the overview colors the pace and says it in words', async ({ page }) => {
  await useAccounts(page, fourProducts())
  await page.goto('/en-US')
  const row = (name: string) =>
    page.getByTestId('overview-accounts').getByRole('listitem').filter({ hasText: name })
  const bar = (name: string) => row(name).getByRole('progressbar').locator('> div')
  await expect(row('claude-main')).toContainText(/40\s?%/)
  await expect(bar('claude-main')).toHaveCSS('background-color', 'oklch(0.5 0.19 27)')
  await expect(bar('codex-main')).not.toHaveCSS('background-color', 'oklch(0.5 0.19 27)')
  await expect(row('claude-main')).toContainText('Used up on')
  await expect(row('antigravity-main')).toContainText('Lasts until')
  await page.goto('/de-DE')
  await expect(row('claude-main')).toContainText(/Bei diesem Tempo am \S+ leer/)
})

const sideways = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)

for (const [locale, needYou] of [
  ['en-US', '2 need you'],
  ['de-DE', '2 brauchen dich'],
] as const) {
  test(`a small phone shows the count and the worst limit in its header, ${locale}`, async ({ page }) => {
    await useAccounts(page, fourProducts())
    await page.setViewportSize({ width: 360, height: 400 })
    await page.goto(`/${locale}/tasks`)
    await expect(page.getByTestId('status-line')).toBeHidden()
    const count = page.getByTestId('phone-need-you')
    await expect(count).toHaveText('2')
    await expect(count).toHaveAccessibleName(needYou)
    const limit = page.getByTestId('phone-limit')
    await expect(limit).toContainText(/40\s?%/)
    await expect(limit).toHaveAccessibleName(/^Claude /)
    await limit.click()
    await expect(page.getByRole('dialog')).toContainText('claude-main')
    await page.keyboard.press('Escape')
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight))
    await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(56)
    await expect(count).toBeInViewport()
    expect(await sideways(page)).toBeLessThanOrEqual(0)
    await count.click()
    await expect(page).toHaveURL(new RegExp(`/${locale}/inbox`))
  })
}

test('a pause, a long instance label and the count fit into the header of a small phone', async ({
  page,
  request,
}) => {
  const paused = { ...account('antigravity', [week(90, 84)]), paused_until: '2099-01-01T00:00:00Z' }
  await useAccounts(page, [account('claude', [red()]), paused as never])
  await request.post(`${apiOrigin}/__mock/instance?label=Production-Europe-01&color=orange`)
  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/de-DE/tasks')
  const limit = page.getByTestId('phone-limit')
  await expect(limit.getByText('pausiert', { exact: true })).toBeVisible()
  await expect(limit).toHaveAccessibleName(/^Antigravity pausiert bis .*2099/)
  await expect(page.getByTestId('instance-badge')).toBeVisible()
  await expect(page.getByTestId('phone-need-you')).toBeInViewport({ ratio: 1 })
  await expect(limit).toBeInViewport({ ratio: 1 })
  expect(await sideways(page)).toBeLessThanOrEqual(0)
})

test('the header of a phone shows no count without items and no limit that cannot be read', async ({
  page,
}) => {
  const unreadable = { ...week(0, 1), left_percent: null, resets_at: null, unavailable: 'not_reported' }
  await useAccounts(page, [account('claude', [unreadable as never])])
  await page.route(/\/v1\/inbox\?/, (route) =>
    route.fulfill({
      json: { items: [], total: 0, next_cursor: null },
      headers: {
        'access-control-allow-origin': process.env.E2E_APP_ORIGIN!,
        'access-control-allow-credentials': 'true',
      },
    }),
  )
  await page.setViewportSize({ width: 360, height: 800 })
  const answered = page.waitForResponse(/\/v1\/provider-accounts/)
  await page.goto('/en-US')
  await answered
  // The card holds the same data: once it shows the account, the header had its chance too.
  await expect(page.getByTestId('overview-accounts')).toContainText('claude-main')
  await expect(page.getByTestId('phone-need-you')).toHaveCount(0)
  await expect(page.getByTestId('phone-limit')).toHaveCount(0)
})

test('the row on a computer is one line without a border', async ({ page }) => {
  await useAccounts(page, usedUp())
  await page.setViewportSize({ width: 1280, height: 800 })
  await page.goto('/en-US/tasks')
  const line = page.getByTestId('status-line')
  await expect(line.getByTestId('status-opencode')).toBeVisible()
  const centers = await line
    .locator('a, button')
    .evaluateAll((items) =>
      items.map((item) =>
        Math.round(item.getBoundingClientRect().y + item.getBoundingClientRect().height / 2),
      ),
    )
  expect(centers).toHaveLength(4)
  expect(new Set(centers).size).toBe(1)
  await expect(line).toHaveCSS('border-bottom-width', '0px')
  await expect(page.getByTestId('phone-limit')).toBeHidden()
})

for (const scheme of ['light', 'dark'] as const) {
  test(`the header of a phone passes axe in ${scheme}`, async ({ page }) => {
    await useAccounts(page, fourProducts())
    await page.emulateMedia({ colorScheme: scheme })
    await page.setViewportSize({ width: 360, height: 800 })
    await page.goto('/en-US/tasks')
    await expect(page.getByTestId('phone-limit')).toBeVisible()
    await expect(page.getByTestId('phone-need-you')).toBeVisible()
    expect(await accessibilityFindings(page, 'header')).toEqual([])
  })
}

for (const scheme of ['light', 'dark'] as const) {
  test(`the colored limits and their popover pass axe in ${scheme}`, async ({ page }) => {
    await useAccounts(page, [
      account('claude', [week(0, 2), red()]),
      account('codex', [week(0, 2), yellow()]),
    ])
    await page.emulateMedia({ colorScheme: scheme })
    await page.goto('/en-US/tasks')
    for (const provider of ['claude', 'codex']) {
      await page.getByTestId(`status-${provider}`).click()
      await expect(page.getByRole('dialog')).toContainText('At this pace')
      expect(await accessibilityFindings(page)).toEqual([])
      await page.keyboard.press('Escape')
      await expect(page.getByRole('dialog')).toHaveCount(0)
    }
  })
}

test('the details show the runs of a host and the usage of each account', async ({ page }) => {
  await page.goto('/en-US')
  await page
    .getByTestId('overview-runners')
    .getByRole('link', { name: /workstation/ })
    .click()
  await expect(page).toHaveURL(/details=runners/)
  const host = page.getByTestId('overview-host').first()
  await expect(host).toContainText('workstation')
  await expect(host).toContainText('Add cursor pagination')
  await expect(host.locator('[data-slot=item-description]').first()).toHaveText(/^\s*shop-api ·/)
  await details(page).getByRole('tab', { name: 'Accounts' }).click()
  // Every account has a card, also the one without usage, the dearest first.
  const titles = [/Claude Code: personal/, /Codex: team/, /Claude Code: weekly/]
  await expect(page.getByTestId('overview-usage-card')).toContainText(titles)
  await details(page).getByRole('tab', { name: 'Today' }).click()
  const tiles = page.getByTestId('provider-tile')
  await expect(tiles).toContainText(titles)
  await expect(tiles.filter({ hasText: 'Codex: team' })).toContainText('estimated by Windkraft')
  await expect(tiles.filter({ hasText: 'Claude Code: personal' })).not.toContainText('estimated by Windkraft')
  await page.getByRole('button', { name: 'Close the details' }).click()
  await expect(details(page)).toHaveCount(0)
  await expect(page).toHaveURL(/\/en-US$/)
})

test('a runner shows the account of each program and says which has none', async ({ page }) => {
  await page.goto('/en-US?details=runners')
  const accounts = page.getByTestId('overview-host').first().getByTestId('runner-accounts')
  await expect(accounts.getByRole('listitem')).toContainText([
    'Claude Code: personal',
    'Codex: team',
    'Antigravity: no account, starts no run',
  ])
  await accounts.getByRole('link', { name: 'Put one on in Accounts' }).click()
  await expect(page).toHaveURL(/\/en-US\/providers$/)
})

test('an account card shows its limits and its sign-in on each runner', async ({ page }) => {
  await page.route(`${apiOrigin}/v1/provider-accounts`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    body.items[0].runners = [
      {
        runner_id: '0192f0a0-0000-7000-8000-00000000001e',
        runner_name: 'workstation',
        agent_type: 'claude',
        slots: 2,
        sign_in: {
          state: 'signed_in',
          kind: 'subscription',
          ends_at: null,
          reason: null,
          checked_at: null,
          checking: false,
        },
        sign_in_command: null,
      },
    ]
    await route.fulfill({ response, json: body })
  })
  await page.goto('/en-US?details=accounts')
  const cards = page.getByTestId('overview-usage-card')
  const personal = cards.filter({ hasText: 'Claude Code: personal' })
  await expect(personal.getByTestId('overview-limits')).toContainText('62% left')
  await expect(personal.getByRole('listitem')).toContainText(['workstation'])
  await expect(personal.getByRole('listitem')).toContainText(['Signed in'])
  const weekly = cards.filter({ hasText: 'Claude Code: weekly' })
  await expect(weekly).toContainText('75% left')
  await expect(weekly).toContainText('Not on a runner yet')
  await expect(weekly).toContainText('No usage in this range.')
})

test.describe('with accounts that cannot be read', () => {
  test.use({ allowStatuses: [500] })

  test('the usage still shows, with a message and a retry', async ({ page }) => {
    await page.route(`${apiOrigin}/v1/provider-accounts`, (route) =>
      route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"code":"internal"}' }),
    )
    await page.goto('/en-US?details=accounts')
    const alert = page.getByRole('alert').filter({ hasText: 'The accounts could not be loaded.' })
    await expect(alert).toBeVisible()
    await expect(alert.getByRole('button', { name: 'Try again' })).toBeVisible()
    await expect(page.getByTestId('overview-usage-card')).toContainText([/personal/, /team/])
  })
})

test('a long unbroken account name stays inside its card, in German and dark at phone width', async ({
  page,
}) => {
  const name = 'k'.repeat(60)
  await page.route(`${apiOrigin}/v1/provider-accounts`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    body.items[1].name = name
    await route.fulfill({ response, json: body })
  })
  await page.route(`${apiOrigin}/v1/runners?*`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    body.items[0].capacity[0].account = name
    await route.fulfill({ response, json: body })
  })
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.setViewportSize({ width: 360, height: 800 })
  const inside = async (card: Locator) => {
    await expect(card).toContainText(name)
    const box = (await card.boundingBox())!
    const inner = (await card.getByText(name).first().boundingBox())!
    expect(inner.x + inner.width).toBeLessThanOrEqual(box.x + box.width + 0.5)
  }
  await page.goto('/de-DE')
  await inside(page.getByTestId('overview-accounts'))
  await page.goto('/de-DE?details=runners')
  await expect(page.getByText('Kein Konto zugewiesen, keine Läufe möglich')).toBeVisible()
  await inside(page.getByTestId('overview-host').first())
  await details(page).getByRole('tab', { name: 'Konten' }).click()
  await inside(page.getByTestId('overview-usage-card').filter({ hasText: name }))
  await details(page).getByRole('tab', { name: 'Heute' }).click()
  await inside(page.getByTestId('provider-tile').filter({ hasText: name }))
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  )
  expect(overflow).toBeLessThanOrEqual(0)
})

test('a needs-you item opens in the panel and an answer selects the next one', async ({ page }) => {
  await page.goto('/en-US')
  await page.getByRole('link', { name: /Plan the export/ }).click()
  await expect(page).toHaveURL(new RegExp(`task=${taskId(3)}`))
  await page.getByRole('button', { name: 'Approve' }).click()
  await expect(page).toHaveURL(new RegExp(`task=${taskId(4)}`))
})

test('the panel closes with Escape, the back key and its button, and the focus is on the row again', async ({
  page,
}) => {
  await page.goto('/en-US')
  const row = needsYou(page).getByRole('link', { name: /Plan the export/ })
  const panel = page.getByTestId('side-panel')
  for (const close of [
    () => page.keyboard.press('Escape'),
    () => page.goBack(),
    () => page.getByRole('button', { name: 'Close the details' }).click(),
  ]) {
    await row.focus()
    await page.keyboard.press('Enter')
    await expect(panel.getByRole('heading', { name: 'Plan the export' })).toBeVisible()
    await close()
    await expect(panel).toHaveCount(0)
    await expect(page).toHaveURL(/\/en-US$/)
    await expect(row).toBeFocused()
  }
  await page.goForward()
  await expect(panel).toBeVisible()
  await page.reload()
  await expect(panel.getByRole('heading', { name: 'Plan the export' })).toBeVisible()
})

test('the range is in the URL and survives a reload', async ({ page }) => {
  await page.goto('/en-US?details=accounts')
  await page.getByLabel('Range').selectOption('7d')
  await expect(page).toHaveURL(/range=7d/)
  await page.reload()
  await expect(page.getByLabel('Range')).toHaveValue('7d')
  await page.getByLabel('Range').selectOption('24h')
  await expect(page).not.toHaveURL(/range=/)
})

test('an older link with a range opens the accounts, and closing takes it out', async ({ page }) => {
  await page.goto('/en-US?range=7d&compact=1')
  await expect(details(page).getByRole('tab', { name: 'Accounts' })).toHaveAttribute('aria-selected', 'true')
  await expect(page.getByLabel('Range')).toHaveValue('7d')
  await page.keyboard.press('Escape')
  await expect(details(page)).toHaveCount(0)
  await expect(page).toHaveURL(/\/en-US$/)
})

test('compact mode hides the charts and keeps the numbers', async ({ page }) => {
  await page.goto('/en-US?details=accounts')
  await expect(page.getByTestId('overview-usage-chart').first()).toBeVisible()
  await page.getByRole('switch', { name: 'Compact' }).click()
  await expect(page).toHaveURL(/compact=1/)
  await expect(page.getByTestId('overview-usage-chart')).toHaveCount(0)
  await expect(page.getByTestId('overview-usage-card').first()).toBeVisible()
  await page.reload()
  await expect(page.getByRole('switch', { name: 'Compact' })).toBeChecked()
  await expect(page.getByTestId('overview-usage-card').first()).toBeVisible()
  await expect(page.getByTestId('overview-usage-chart')).toHaveCount(0)
  await details(page).getByRole('tab', { name: 'Runners' }).click()
  await expect(page.getByTestId('overview-host').first()).toBeVisible()
  await expect(page.getByTestId('overview-host-chart')).toHaveCount(0)
  await page.getByRole('switch', { name: 'Compact' }).click()
  await expect(page.getByTestId('overview-host-chart')).toBeVisible()
})

test('the cards stand below the lists on a phone and beside them on a computer', async ({ page }) => {
  const top = async (id: string) => (await page.getByTestId(id).boundingBox())!
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/en-US')
  await expect(page.getByTestId('overview-finished')).toBeVisible()
  const order = ['needs-you', 'running', 'waiting', 'accounts', 'runners', 'finished']
  let end = 0
  for (const name of order) {
    const box = await top(`overview-${name}`)
    expect(box.y, name).toBeGreaterThanOrEqual(end)
    end = box.y + box.height
  }
  expect(await sideways(page)).toBeLessThanOrEqual(0)
  await page.setViewportSize({ width: 1440, height: 900 })
  const list = await top('overview-needs-you')
  expect((await top('overview-accounts')).x).toBeGreaterThanOrEqual(list.x + list.width)
  expect(await sideways(page)).toBeLessThanOrEqual(0)
})

// A task row is a list item that opens a task.
const taskRows = (page: Page) =>
  page
    .getByRole('main')
    .getByRole('listitem')
    .filter({ has: page.locator('a[href*="task="]') })

const setStatus = (request: APIRequestContext, n: number, status: string) =>
  request.post(`${apiOrigin}/__mock/step-status/${taskId(n)}/${status}`)

test('the overview counts the running tasks, and Show all leads to exactly them', async ({
  page,
  request,
}) => {
  await setStatus(request, 3, 'checking')
  await page.goto('/en-US')
  await expect(page.getByTestId('overview-counts')).toContainText('2 tasks running')
  await expect(page.getByTestId('overview-running').getByRole('listitem')).toHaveCount(2)
  await page.goto('/en-US/tasks?state=running')
  await expect(page.getByLabel('State')).toHaveValue('running')
  const rows = taskRows(page)
  await expect(rows).toHaveCount(2)
  await expect(rows.filter({ hasText: 'Add cursor pagination' })).toHaveCount(1)
  await expect(rows.filter({ hasText: 'Plan the export' })).toHaveCount(1)
})

test.describe('with live events', () => {
  test.use({ liveEvents: true })

  test('the number of running tasks follows a task event without a reload', async ({ page, request }) => {
    await page.goto('/en-US')
    const counts = page.getByTestId('overview-counts')
    await expect(counts).toContainText('1 task running')
    await expect
      .poll(async () => (await (await request.get(`${apiOrigin}/__mock/streams`)).json()).open)
      .toBeGreaterThan(0)
    await setStatus(request, 1, 'waiting_for_person')
    await request.post(`${apiOrigin}/__mock/emit/task`)
    await expect(counts).toContainText('0 tasks running')
    await expect(page.getByTestId('overview-running')).toContainText('Nothing runs right now')
  })
})

test('a line on the running tasks leads to the tasks that wait for a slot', async ({ page, request }) => {
  await setStatus(request, 3, 'waiting')
  // A task held by a dependency waits too, but not for a slot: the line leaves it out.
  await request.post(`${apiOrigin}/__mock/hold/${taskId(4)}?by=${taskId(1)}`)
  await page.goto('/en-US/tasks?state=running')
  await page.getByRole('link', { name: '1 task waits for a slot in all projects' }).click()
  await expect(page).toHaveURL(/state=waiting/)
  await expect(page.getByLabel('State')).toHaveValue('waiting')
  await expect(page.getByLabel('State').locator('option:checked')).toHaveText('Waiting')
  const rows = taskRows(page)
  await expect(rows).toHaveCount(2)
  await expect(rows.filter({ hasText: 'Plan the export' })).toHaveCount(1)
  await expect(rows.filter({ hasText: 'Choose the pagination' })).toContainText('Waits for #1')
})

test('a waiting task does not move the filters', async ({ page, request }) => {
  await page.setViewportSize({ width: 1280, height: 800 })
  const select = page.getByLabel('State')
  await page.goto('/en-US/tasks?state=running')
  await expect(taskRows(page)).toHaveCount(1)
  const without = await select.boundingBox()
  await setStatus(request, 3, 'waiting')
  await page.reload()
  await expect(page.getByRole('link', { name: /waits for a slot/ })).toBeVisible()
  await expect(taskRows(page)).toHaveCount(1)
  expect(await select.boundingBox()).toEqual(without)
})

test('the German overview says one task runs and two run', async ({ page, request }) => {
  await page.goto('/de-DE')
  const counts = page.getByTestId('overview-counts')
  await expect(counts).toContainText('1 Aufgabe läuft')
  await setStatus(request, 3, 'running')
  await page.reload()
  await expect(counts).toContainText('2 Aufgaben laufen')
})

for (const scheme of ['light', 'dark'] as const) {
  test(`the running tasks and the waiting line pass axe in ${scheme}`, async ({ page, request }) => {
    await setStatus(request, 3, 'waiting')
    await page.emulateMedia({ colorScheme: scheme })
    await page.goto('/en-US/tasks?state=running')
    await expect(page.getByRole('link', { name: /waits for a slot/ })).toBeVisible()
    expect(await accessibilityFindings(page)).toEqual([])
  })
}

/** Nothing in a row is wider than the row. */
async function expectInside(row: Locator) {
  const outside = await row.evaluate((element) => {
    const box = element.getBoundingClientRect()
    return [...element.querySelectorAll('*')].filter((part) => {
      const inner = part.getBoundingClientRect()
      return inner.width > 0 && (inner.right > box.right + 0.5 || inner.left < box.left - 0.5)
    }).length
  })
  expect(outside).toBe(0)
}

const longWords = 'A very long title that keeps going and going '.repeat(5).trim()
const noSpaces = 'x'.repeat(150)

for (const viewport of [
  { name: 'desktop', width: 1280, height: 900 },
  { name: 'phone', width: 390, height: 844 },
]) {
  test(`long titles stay inside their row on ${viewport.name}`, async ({ page }) => {
    await page.setViewportSize({ width: viewport.width, height: viewport.height })
    let release = () => {}
    const held = new Promise<void>((resolve) => (release = resolve))
    const replace = (titles: string[], key: string) => async (route: Route) => {
      await held
      const response = await route.fetch()
      const body = await response.json()
      type Item = Record<string, unknown> & { task?: Record<string, unknown> }
      body.items.slice(0, titles.length).forEach((item: Item, i: number) => {
        ;(item.task ?? item)[key] = titles[i]
        // A session names its project in the description of its run.
        if (item.projects) item.projects = [{ id: taskId(10), name: titles[i] }]
      })
      await route.fulfill({ response, json: body })
    }
    await page.route(`${apiOrigin}/v1/inbox?*`, replace([longWords, noSpaces], 'title'))
    await page.route(`${apiOrigin}/v1/tasks?*`, replace([longWords, noSpaces], 'title'))
    await page.route(`${apiOrigin}/v1/sessions?*`, replace([longWords, noSpaces], 'task_title'))
    await page.goto('/en-US')
    await expect(page.getByTestId('overview-runners')).toContainText('workstation')
    release()

    for (const list of [needsYou(page), page.getByTestId('overview-running')]) {
      const rows = list.getByRole('listitem')
      await expect(rows.first()).toBeVisible()
      for (const row of await rows.all()) await expectInside(row)
    }
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)
  })
}

test.describe('with a failing usage', () => {
  test.use({ allowStatuses: [500] })

  test('a failed section shows an error with a retry and the others stay', async ({ page }) => {
    await page.route(`${apiOrigin}/v1/usage/series*`, (route) =>
      route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"code":"internal"}' }),
    )
    await page.goto('/en-US?details=accounts')
    await expect(page.getByRole('alert').first()).toBeVisible()
    await expect(page.getByRole('button', { name: 'Try again' }).first()).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(needsYou(page).getByRole('listitem')).toHaveCount(2)
  })
})

for (const scheme of ['light', 'dark'] as const) {
  for (const locale of ['en-US', 'de-DE']) {
    test(`the overview and its details have no finding in ${scheme} mode, ${locale}`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme })
      await page.goto(`/${locale}`)
      await expect(page.getByTestId('overview-finished')).toBeVisible()
      await page.getByTestId('overview-waiting').getByRole('button').first().click()
      expect(await accessibilityFindings(page)).toEqual([])
      await page.goto(`/${locale}?details=accounts`)
      await expect(page.getByTestId('overview-usage-chart').first()).toBeVisible()
      expect(await accessibilityFindings(page)).toEqual([])
    })
  }
}

test('the numbers of today stand above the tiles', async ({ page }) => {
  await page.goto('/en-US')
  await page.getByTestId('overview-counts').click()
  await expect(page).toHaveURL(/details=totals/)
  await expect(page.getByTestId('today-open')).toHaveText('7')
  await expect(page.getByTestId('tasks-today')).toContainText('For you: 1')
  await expect(page.getByTestId('tasks-today')).toContainText('For something else: 2')
})

test.describe('what blocks runs', () => {
  const runner = '0192f0a0-0000-7000-8000-00000000b10c'
  const all = [
    { kind: 'billing_unknown', account: 'claude-old' },
    { kind: 'api_without_budget', account: 'codex-api' },
    { kind: 'capacity_without_account', runner_id: runner, runner_name: 'bare', agent_type: 'codex' },
    {
      kind: 'runner_not_ready',
      runner_id: runner,
      runner_name: 'laptop',
      not_ready: { cause: 'disk', reason: '<b>no space</b>', since: '2026-01-01T00:00:00Z' },
    },
    { kind: 'runner_outdated', runner_id: runner, runner_name: 'attic', version: '0.5.0' },
    { kind: 'runner_disconnected', runner_id: runner, runner_name: 'cellar', since: '2026-12-25T12:30:00Z' },
  ]

  async function blockers(page: Page, items: unknown[], status = () => 200) {
    await page.route(`${apiOrigin}/v1/run-blockers`, async (route: Route) => {
      const response = await route.fetch()
      await route.fulfill({ response, status: status(), json: { items } })
    })
  }

  const problems = (page: Page, about: 'accounts' | 'runners') =>
    page.getByTestId(`overview-blockers-${about}`)

  test('each cause is named with the page that fixes it', async ({ page }) => {
    await blockers(page, all)
    await page.goto('/en-US')
    const entries = {
      accounts: [
        ['claude-old', 'Open Accounts', '/en-US/providers'],
        ['codex-api', 'Open the settings', '/en-US/settings?tab=usage#budgets'],
      ],
      runners: [
        ['bare has no account for Codex', 'Open Accounts', '/en-US/providers'],
        ['laptop is not ready', 'Open Runners', '/en-US/runners'],
        ['attic (version 0.5.0) is older than the server', 'Open Runners', '/en-US/runners'],
        ['cellar has not been connected since', 'Open Runners', '/en-US/runners'],
      ],
    } as const
    for (const about of ['accounts', 'runners'] as const) {
      const list = problems(page, about)
      const toggle = list.getByRole('button', { name: `${entries[about].length} problems` })
      await expect(toggle).toHaveAttribute('aria-expanded', 'false')
      await toggle.click()
      await expect(list.getByRole('listitem')).toHaveCount(entries[about].length)
      for (const [text, link, href] of entries[about]) {
        const entry = list.getByRole('listitem').filter({ hasText: text })
        await expect(entry.getByRole('link', { name: link })).toHaveAttribute('href', href)
      }
      expect(await accessibilityFindings(page, `[data-testid="overview-blockers-${about}"]`)).toEqual([])
    }
    // The reason comes from a host: it stays text.
    await expect(problems(page, 'runners').getByText('<b>no space</b>')).toBeVisible()
  })

  test('nothing shows when nothing blocks', async ({ page }) => {
    const answered = page.waitForResponse(`${apiOrigin}/v1/run-blockers`)
    await page.goto('/en-US')
    await answered
    await expect(needsYou(page).getByRole('listitem')).toHaveCount(2)
    await expect(problems(page, 'accounts')).toHaveCount(0)
    await expect(problems(page, 'runners')).toHaveCount(0)
  })

  test.describe('a failed request', () => {
    // The browser logs the answer of the server.
    test.use({ allowStatuses: [500] })

    test('shows one error with a retry', async ({ page }) => {
      let failing = true
      await blockers(page, all.slice(0, 1), () => (failing ? 500 : 200))
      await page.goto('/en-US')
      const error = page.getByRole('alert').filter({ hasText: 'What blocks runs could not be read.' })
      await expect(error).toHaveCount(1)
      failing = false
      await error.getByRole('button', { name: 'Try again' }).click()
      await problems(page, 'accounts').getByRole('button', { name: '1 problem' }).click()
      await expect(problems(page, 'accounts')).toContainText('claude-old')
      await expect(error).toHaveCount(0)
    })
  })

  test('a long name stays inside its row on a phone', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 800 })
    await blockers(page, [
      { kind: 'billing_unknown', account: 'a'.repeat(200) },
      {
        kind: 'runner_disconnected',
        runner_id: runner,
        runner_name: 'r'.repeat(200),
        since: '2026-12-25T12:30:00Z',
      },
    ])
    await page.goto('/en-US')
    for (const about of ['accounts', 'runners'] as const) {
      await problems(page, about).getByRole('button').click()
      const entry = problems(page, about).getByRole('listitem')
      await expect(entry).toHaveCount(1)
      expect(await entry.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    }
    expect(await sideways(page)).toBeLessThanOrEqual(0)
  })

  test('the problems are in German', async ({ page }) => {
    await blockers(page, all)
    await page.goto('/de-DE')
    await problems(page, 'accounts').getByRole('button', { name: '2 Probleme' }).click()
    await problems(page, 'runners').getByRole('button', { name: '4 Probleme' }).click()
    const list = problems(page, 'runners')
    await expect(list).toContainText('Der Runner attic (Version 0.5.0) ist älter als der Server.')
    await expect(list).toContainText(/Der Runner cellar ist seit .*2026.* nicht verbunden\./)
    await expect(
      problems(page, 'accounts').getByRole('link', { name: 'Zu den Einstellungen' }),
    ).toHaveAttribute('href', '/de-DE/settings?tab=usage#budgets')
  })
})

for (const [locale, needs, urgent, important] of [
  ['en-US', /^Needs you/, 'Notification: urgent', 'Notification: important'],
  ['de-DE', /^Braucht dich/, 'Benachrichtigung: dringend', 'Benachrichtigung: wichtig'],
] as const) {
  test(`the rows that need you say how urgent they are (${locale})`, async ({ page, request }) => {
    await request.post(`${apiOrigin}/__mock/levels`)
    await page.setViewportSize({ width: 360, height: 740 })
    await page.goto(`/${locale}/inbox`)
    await expect(page.getByRole('heading', { name: needs, level: 1 })).toBeVisible()
    // One urgent, one important and no badge for a normal item.
    const badges = page.getByTestId('item-level')
    await expect(badges.filter({ hasText: urgent })).toHaveCount(1)
    await expect(badges.filter({ hasText: important })).toHaveCount(1)
    await expect(badges).toHaveCount(2)
    await expect(badges.filter({ hasText: urgent })).toHaveAttribute('title', urgent)
    expect(await sideways(page)).toBeLessThanOrEqual(0)
  })
}

test('no row says how urgent it is while the orchestrator is off', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/levels`)
  await request.post(`${apiOrigin}/__mock/orchestrator-off`)
  await page.goto('/en-US/inbox')
  await expect(page.getByRole('heading', { name: /^Needs you/, level: 1 })).toBeVisible()
  await expect(page.getByRole('link', { name: /Unbroken/ })).toBeVisible()
  await expect(page.getByTestId('item-level')).toHaveCount(0)
})

test('Overview ignores unsupported ranges and preserves compact mode', async ({ page }) => {
  const series = page.waitForRequest((r) => new URL(r.url()).pathname === '/v1/usage/series')
  await page.goto('/en-US?range=90d&compact=1')
  await expect(page.getByLabel('Range')).toHaveValue('24h')
  expect(new URL((await series).url()).searchParams.get('bucket')).toBe('15m')
  await page.getByLabel('Range').selectOption('7d')
  await expect(page).toHaveURL(/range=7d/)
  await page.getByLabel('Range').selectOption('24h')
  await expect(page).toHaveURL(/\?compact=1$/)
})
