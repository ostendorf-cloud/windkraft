// SPDX-License-Identifier: Elastic-2.0

import { accessibilityFindings, apiOrigin, expect, signIn, test } from './fixtures'
import { mockSummary } from './mock-summary'

const projectId = '0192f0a0-0000-7000-8000-000000000010'

test.beforeEach(async ({ page: _page, context }) => {
  await signIn(context)
})

test('the summary, the models and the averages of the range', async ({ page }) => {
  await page.goto('/en-US/usage')
  await expect(page.getByRole('heading', { name: 'Usage', level: 1 })).toBeVisible()
  await expect(page.getByTestId('usage-total-tokens')).toHaveText('65,400')
  await expect(page.getByTestId('usage-total-cost')).toHaveText('$27.00')
  await expect(page.getByTestId('usage-cost-note')).toHaveText(
    'Estimate at API list price. A subscription is not billed per token.',
  )
  await expect(page.getByTestId('usage-uncosted')).toHaveText(
    '6 requests without a price are not in this sum.',
  )
  const agents = page.getByTestId('usage-agents').getByRole('listitem')
  await expect(agents).toHaveCount(2)
  await expect(agents.first()).toContainText('Claude Code')
  await expect(agents.last()).toContainText('Codex')
  // The mock estimates the cost of the Codex account, and of no other.
  await expect(agents.first()).not.toContainText('estimated by Windkraft')
  await expect(agents.last()).toContainText('estimated by Windkraft')
  await expect(page.getByTestId('usage-estimated')).toContainText('Windkraft estimated the cost of')
  const accounts = page.getByTestId('usage-by-account').getByTestId('usage-line')
  await expect(accounts.filter({ hasText: 'team' })).toContainText('estimated by Windkraft')
  await expect(accounts.filter({ hasText: 'personal' })).not.toContainText('estimated by Windkraft')

  // Sorted by share, with the model that has no name last as its own row.
  const rows = page.getByTestId('usage-model-row')
  await expect(rows).toHaveCount(3)
  await expect(rows.nth(0)).toContainText('claude-opus-5-5')
  await expect(rows.nth(0)).toContainText('62%')
  await expect(rows.nth(0)).toContainText('Anthropic')
  await expect(rows.nth(1)).toContainText('gpt-6.3-astra')
  await expect(rows.nth(1)).toContainText('OpenAI')
  await expect(rows.nth(1)).toContainText('estimated by Windkraft')
  await expect(rows.nth(0)).not.toContainText('estimated by Windkraft')
  await expect(rows.nth(2)).toContainText('Unknown model')
  await expect(rows.nth(2)).toContainText('Unknown provider')

  await expect(page.getByTestId('usage-tokens-legend')).toContainText('Cache write')
  await expect(page.getByTestId('usage-per-run')).toContainText('3,633 tokens · $1.50')
  await expect(page.getByTestId('usage-per-merge')).toContainText('65,400 tokens · $27.00')
  await expect(page.getByTestId('usage-per-merge')).toContainText('1 merged')
  await expect(page.getByTestId('usage-failed')).toContainText('$2.70 · 10%')
})

test('the cache share, its change, the saving and the cost by kind', async ({ page }) => {
  await page.goto('/en-US/usage')
  await expect(page.getByTestId('usage-cache-share')).toHaveText('12%')
  await expect(page.getByTestId('usage-cache-change')).toHaveText(
    '+5.6 percentage points: more than in the period before',
  )
  await expect(page.getByTestId('usage-saved')).toContainText('$8.40')
  await expect(page.getByTestId('usage-saved')).toContainText('24 of 72 requests are not in this estimate.')
  const kinds = page.getByTestId('usage-cost-kinds').getByRole('listitem')
  await expect(kinds).toHaveCount(5)
  await expect(kinds.nth(1)).toContainText('Output')
  await expect(kinds.nth(1)).toContainText('$12.90 · 48%')
  await expect(kinds.last()).toContainText('Not split')
  await expect(page.getByTestId('usage-share-chart')).toBeVisible()
  await expect(page.getByTestId('usage-per-line')).toContainText('50 tokens per changed line')
  await expect(page.getByTestId('usage-per-line')).toContainText(
    'Changed lines: 400. Merged tasks counted: 1 of 1.',
  )
  const projects = page.getByRole('table', { name: /by project/ })
  await expect(projects.getByRole('columnheader', { name: 'Tokens per line' })).toBeVisible()
  await expect(projects.getByRole('row').nth(1).getByRole('cell').last()).toHaveText('50')
})

test('a change that cannot be computed is not shown, and a loss by the cache is named', async ({ page }) => {
  await page.route(/\/v1\/usage(?:\/series)?(?:\?|$)/, async (route) => {
    const response = await route.fetch()
    const body = JSON.parse(await response.text()) as {
      previous: { totals: { cache_share: number | null } } | null
      totals: { cache_saved_usd: number | null }
    }
    if (body.previous) body.previous.totals.cache_share = null
    body.totals.cache_saved_usd = -0.5
    await route.fulfill({ response, json: body })
  })
  await page.goto('/en-US/usage')
  await expect(page.getByTestId('usage-saved')).toContainText('Cost $0.50 more than it saved')
  await expect(page.getByTestId('usage-cache-share')).toHaveText('12%')
  await expect(page.getByTestId('usage-cache-change')).toHaveCount(0)
})

test('the tables sort by click and by keyboard', async ({ page }) => {
  await page.goto('/en-US/usage')
  const table = page.getByTestId('usage-by-task')
  const rows = table.getByTestId('usage-line')
  await expect(rows.first()).toContainText('Add cursor pagination')
  await expect(table.getByRole('columnheader', { name: 'Tokens' })).toHaveAttribute('aria-sort', 'descending')

  const share = table.getByRole('columnheader', { name: 'Cache share' })
  await share.getByRole('button').click()
  await expect(share).toHaveAttribute('aria-sort', 'descending')
  await expect(rows.last()).toContainText('No task')
  await share.getByRole('button').press('Enter')
  await expect(share).toHaveAttribute('aria-sort', 'ascending')
  await expect(rows.first()).toContainText('No task')
  await expect(table.getByRole('link', { name: 'Fix login redirect' })).toHaveAttribute(
    'href',
    /\/en-US\/tasks\/0192f0a0-0000-7000-8000-000000000102$/,
  )
})

test('the legend switches a kind of token off and keeps the last one', async ({ page }) => {
  await page.goto('/en-US/usage')
  const legend = page.getByTestId('usage-tokens-legend')
  const chart = page.getByTestId('usage-tokens-chart')
  await expect(chart).toBeVisible()
  const bars = chart.locator('rect')
  const all = await bars.count()
  const cacheRead = legend.getByRole('button', { name: 'Cache read' })
  await expect(cacheRead).toHaveAttribute('aria-pressed', 'true')
  await cacheRead.press('Enter')
  await expect(cacheRead).toHaveAttribute('aria-pressed', 'false')
  await expect.poll(() => bars.count()).toBeLessThan(all)

  for (const name of ['Input', 'Output']) await legend.getByRole('button', { name }).click()
  // The last shown kind says that it cannot be switched off, and a click leaves it on.
  const last = legend.getByRole('button', { name: 'Cache write' })
  await expect(last).toHaveAttribute('aria-disabled', 'true')
  await last.click({ force: true })
  await expect(legend.getByRole('button', { name: 'Cache write' })).toHaveAttribute('aria-pressed', 'true')
})

test('the estimate marker wraps inside a phone', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 })
  await page.goto('/de-DE/usage')
  await expect(page.getByTestId('usage-estimated')).toBeVisible()
  await expect(page.getByTestId('usage-agents')).toContainText('von Windkraft geschätzt')
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
})

test('the limits block shows the windows of each account', async ({ page }) => {
  await page.goto('/en-US/usage')
  const accounts = page.getByTestId('usage-account')
  await expect(accounts).toHaveCount(3)
  await expect(accounts.filter({ hasText: 'team' }).getByTestId('usage-quota')).toContainText(
    '5 hours: 35% left',
  )
  const personal = accounts.filter({ hasText: 'personal' }).getByTestId('usage-quota')
  await expect(personal).toContainText('5 hours: 62% left')
  await expect(personal).toContainText('Week: 90% left')
})

test('the two limit charts show the lines, the resets, even use and a forecast', async ({ page }) => {
  await page.goto('/en-US/usage')
  const week = page.getByTestId('usage-week')
  await expect(week.getByRole('heading', { name: 'Weekly limit' })).toBeVisible()
  await expect(week.getByTestId('limit-line')).toHaveCount(1)
  await expect(week.getByTestId('limit-reset')).toHaveCount(1)
  await expect(week.getByTestId('limit-even')).toHaveCount(1)
  await expect(week).toContainText('the project filter does not apply')
  await expect(week.getByTestId('usage-week-forecasts')).toContainText(
    'personal: at this pace it lasts until the reset',
  )
  const missing = week.getByTestId('usage-week-missing')
  await expect(missing).toContainText('weekly: no value in this range')
  await expect(missing).toContainText('team: not available: the program reports no value for this window')

  const fiveHour = page.getByTestId('usage-five-hour')
  await expect(fiveHour.getByTestId('limit-line')).toHaveCount(2)
  await expect(fiveHour.getByTestId('limit-reset')).toHaveCount(1)
  await expect(fiveHour.getByTestId('limit-even')).toHaveCount(0)
  await expect(fiveHour).toContainText('The chart shows the last 7 days of the range.')
})

test('the marker of the week chart reads the value of its time', async ({ page }) => {
  await page.goto('/en-US/usage?range=7d')
  const week = page.getByTestId('usage-week')
  await week.getByTestId('usage-week-chart').focus()
  // The third step of 6 hours lies between 160 and 140 hours ago, where 40 percent were left.
  for (const key of ['Home', 'ArrowRight', 'ArrowRight']) await page.keyboard.press(key)
  await expect(week.getByTestId('usage-week-marker')).toBeAttached()
  await expect(week.getByTestId('usage-week-legend')).toContainText('personal: 40%')
})

test('a page that stays open moves on with its ranges', async ({ page }) => {
  await page.clock.install()
  let hold = false
  let release = () => {}
  const released = new Promise<void>((resolve) => (release = resolve))
  const ends: string[] = []
  await page.route(/\/v1\/(usage|activity\/limits)/, async (route) => {
    const url = new URL(route.request().url())
    if (url.searchParams.get('window') === 'week') ends.push(url.searchParams.get('to')!)
    if (hold) await released
    await route.fallback()
  })
  await page.goto('/en-US/usage?range=24h')
  const week = page.getByTestId('usage-week')
  await expect(week.getByTestId('limit-even')).toHaveCount(1)
  await expect(page.getByTestId('usage-total-tokens')).toBeVisible()
  const first = ends[0]!

  hold = true
  await page.clock.fastForward('01:05:00')
  await expect.poll(() => ends.some((to) => to > first)).toBe(true)
  // The numbers and the line of even use stay while the next bucket loads.
  await expect(page.getByTestId('usage-total-tokens')).toBeVisible()
  await expect(week.getByTestId('limit-even')).toHaveCount(1)
  release()
  await expect(week.getByTestId('limit-even')).toHaveCount(1)
})

test('the forecast says when a week runs out, and a week that was not reported has words only', async ({
  page,
}) => {
  const inHours = (hours: number) => new Date(Date.now() + hours * 3_600_000).toISOString()
  await page.route(/\/v1\/provider-accounts$/, async (route) => {
    const response = await route.fetch()
    const body = JSON.parse(await response.text()) as {
      items: { name: string; limits: Record<string, unknown>[] }[]
    }
    for (const account of body.items) {
      const week = { window: 'week', resets_at: inHours(50), observed_at: inHours(0), unavailable: null }
      if (account.name === 'personal') account.limits = [{ ...week, left_percent: 5 }]
      if (account.name === 'team')
        account.limits = [{ ...week, left_percent: null, resets_at: null, unavailable: 'not_reported' }]
    }
    await route.fulfill({ response, json: body })
  })
  await page.goto('/en-US/usage')
  const week = page.getByTestId('usage-week')
  await expect(week.getByTestId('usage-week-forecasts')).toContainText('personal: at this pace it runs out')
  // 5 percent left with 50 of 168 hours ahead: used up long before the reset, so red.
  const red = 'oklch(0.5 0.19 27)'
  await expect(week.getByTestId('usage-week-forecasts').getByRole('listitem')).toHaveCSS('color', red)
  const quota = page.getByTestId('usage-account').filter({ hasText: 'personal' }).getByTestId('usage-quota')
  await expect(quota.getByText('5% left')).toHaveCSS('color', red)
  await expect(quota).toContainText(/At this pace used up on \w+ at .+ before the reset/)
  await expect(quota.locator('svg rect').last()).toHaveCSS('fill', red)
  await expect(week.getByTestId('usage-week-missing')).toContainText(
    'team: not available: no run has reported it yet',
  )
  await expect(week.getByTestId('limit-line')).toHaveCount(1)
})

test('the limit charts follow the account filter', async ({ page }) => {
  const requests: string[] = []
  page.on('request', (request) => {
    if (request.url().includes('/v1/activity/limits')) requests.push(request.url())
  })
  await page.goto(`/en-US/usage?account=team&project=${projectId}`)
  const week = page.getByTestId('usage-week')
  await expect(week.getByTestId('usage-week-missing').getByRole('listitem')).toHaveCount(1)
  await expect(week.getByTestId('usage-week-chart')).toHaveCount(0)
  await expect(page.getByTestId('usage-five-hour').getByTestId('limit-line')).toHaveCount(1)
  // The page reads everything again when the event stream opens, so a window may be asked for twice.
  const windows = new Set(requests.map((url) => new URL(url).searchParams.get('window')))
  expect([...windows].sort()).toEqual(['five_hour', 'week'])
  expect(requests.every((url) => url.includes('account=team') && !url.includes('project='))).toBe(true)
})

test('runs without an account or a project have their own names', async ({ page }) => {
  await page.route(/\/v1\/usage(?:\/series)?(?:\?|$)/, async (route) => {
    const response = await route.fetch()
    const body = JSON.parse(await response.text()) as {
      group_by: string | null
      groups: { key: string; label: string }[]
    }
    if (body.group_by === 'account' || body.group_by === 'project') {
      for (const entry of body.groups) {
        entry.key = ''
        entry.label = ''
      }
    }
    await route.fulfill({ response, json: body })
  })
  await page.goto('/en-US/usage')
  await expect(
    page.getByTestId('usage-by-account').getByRole('cell', { name: 'No account' }).first(),
  ).toBeVisible()
  await expect(page.getByRole('cell', { name: 'No project' })).toBeVisible()
})

test('the range switch changes the endpoint and the bucket', async ({ page }) => {
  const requests: string[] = []
  page.on('request', (request) => {
    if (request.url().includes('/v1/usage')) requests.push(request.url())
  })
  await page.goto('/en-US/usage')
  await expect(page.getByTestId('usage-total-tokens')).toBeVisible()
  expect(requests.some((url) => url.includes('/v1/usage/series') && url.includes('bucket=1d'))).toBe(true)

  requests.length = 0
  await page.getByRole('combobox', { name: 'Range' }).selectOption('24h')
  await expect(page).toHaveURL(/range=24h/)
  await expect
    .poll(() => requests.some((url) => url.includes('/v1/usage/series') && url.includes('bucket=1h')))
    .toBe(true)

  requests.length = 0
  await page.getByRole('combobox', { name: 'Range' }).selectOption('7d')
  await expect.poll(() => requests.some((url) => url.includes('bucket=6h'))).toBe(true)

  requests.length = 0
  await page.getByRole('combobox', { name: 'Range' }).selectOption('90d')
  await expect.poll(() => requests.some((url) => /\/v1\/usage\?/.test(url))).toBe(true)
  // A late request of 7d can still arrive here. It has the bucket 6h, a series for 90d would have 1d.
  expect(requests.filter((url) => url.includes('/v1/usage/series') && !url.includes('bucket=6h'))).toEqual([])

  await page.getByRole('combobox', { name: 'Range' }).selectOption('custom')
  await expect(page.getByLabel('From')).toBeVisible()
  await expect(page.getByLabel('To (included)')).toBeVisible()
})

test('the filters live in the URL and narrow every section', async ({ page }) => {
  const requests: string[] = []
  page.on('request', (request) => {
    if (request.url().includes('/v1/usage')) requests.push(request.url())
  })
  await page.goto(`/en-US/usage?account=team&project=${projectId}`)
  await expect(page.getByRole('combobox', { name: 'Account' })).toHaveValue('team')
  await expect(page.getByRole('combobox', { name: 'Project' })).toHaveValue(projectId)
  const rows = page.getByTestId('usage-model-row')
  await expect(rows).toHaveCount(1)
  await expect(rows.first()).toContainText('gpt-6.3-astra')
  // The accounts section shows only the chosen account, with no row for the others.
  await expect(page.getByTestId('usage-account')).toHaveCount(1)
  await expect(page.getByTestId('usage-account')).toContainText('team')
  expect(requests.every((url) => url.includes('account=team') && url.includes(`project=${projectId}`))).toBe(
    true,
  )

  await page.reload()
  await expect(page.getByRole('combobox', { name: 'Account' })).toHaveValue('team')
  await page.getByRole('combobox', { name: 'Account' }).selectOption('')
  await expect(page).not.toHaveURL(/account=/)
  await expect(rows).toHaveCount(3)
})

test('on a phone the page is one column and does not scroll sideways', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/en-US/usage')
  await expect(page.getByTestId('usage-model-row').first()).toBeVisible()
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  )
  expect(overflow).toBeLessThanOrEqual(0)
  const summary = await page.getByTestId('usage-summary').boundingBox()
  const models = await page.getByTestId('usage-models').boundingBox()
  expect(models!.y).toBeGreaterThan(summary!.y)
  expect(Math.abs(models!.x - summary!.x)).toBeLessThan(1)
})

test('long unbroken names stay inside their rows at phone width', async ({ page }) => {
  const long = (prefix: string) => `${prefix}${'x'.repeat(60 - prefix.length)}`
  // Every name of the usage answers and of the accounts is replaced by one that cannot break.
  await page.route(/\/v1\/usage(?:\/series)?(?:\?|$)/, async (route) => {
    const response = await route.fetch()
    const body = JSON.parse(await response.text()) as {
      group_by: string | null
      points?: { key: string | null; label: string | null }[]
      rows?: { key: string | null; label: string | null }[]
      groups: { key: string | null; label: string | null }[]
    }
    const name = long(body.group_by ?? 'none')
    for (const entry of [...(body.points ?? []), ...(body.rows ?? []), ...(body.groups ?? [])]) {
      if (entry.key !== null && entry.key !== '' && body.group_by !== 'agent_type') {
        entry.key = name
        entry.label = name
      }
    }
    await route.fulfill({ response, json: body })
  })
  await page.route(/\/v1\/provider-accounts$/, async (route) => {
    const response = await route.fetch()
    const body = JSON.parse(await response.text()) as { items: { name: string }[] }
    await route.fulfill({
      response,
      json: { ...body, items: body.items.map((a) => ({ ...a, name: long('account') })) },
    })
  })
  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/en-US/usage')
  // Each section has its own request, so the page is measured only after all of them are there.
  for (const group of ['model', 'step', 'project', 'task'])
    await expect(page.getByText(long(group), { exact: true }).first()).toBeVisible()
  await expect(page.getByTestId('usage-agents').getByRole('listitem')).toHaveCount(2)
  const account = page.getByTestId('usage-account').filter({ hasText: long('account') })
  await expect(account).toBeVisible()
  // These lists need the history of the limit and the accounts.
  for (const card of ['usage-week', 'usage-five-hour'])
    await expect(page.getByTestId(`${card}-missing`)).toContainText(long('account'))
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  )
  expect(overflow).toBeLessThanOrEqual(0)
  // A wide table may scroll inside its card, but the row holds the name: the name wraps and stays on screen.
  const names = page.getByText(/^(model|step|project|account|task)x+$/).filter({ visible: true })
  expect(await names.count()).toBeGreaterThanOrEqual(4)
  for (const name of await names.all()) {
    const box = await name.boundingBox()
    expect(box!.x + box!.width).toBeLessThanOrEqual(360)
  }
  const box = await account.boundingBox()
  const name = await account.getByText(long('account')).boundingBox()
  expect(name!.x + name!.width).toBeLessThanOrEqual(box!.x + box!.width + 1)
})

test('the German page has the same sections', async ({ page }) => {
  await page.goto('/de-DE/usage')
  await expect(page.getByTestId('usage-cost-note')).toContainText('nicht pro Token abgerechnet')
  await expect(page.getByTestId('usage-model-row').nth(2)).toContainText('Unbekanntes Modell')
  await expect(page.getByRole('heading', { name: 'Wochenlimit' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Fünf-Stunden-Limit' })).toBeVisible()
  await expect(page.getByTestId('usage-saved')).toContainText('Durch den Cache gespart')
  await expect(page.getByTestId('usage-cache-change')).toContainText('Prozentpunkte')
  await expect(page.getByRole('heading', { name: 'Kosten nach Art der Tokens' })).toBeVisible()
  await expect(page.getByTestId('usage-week-forecasts')).toContainText('Bei diesem Tempo reicht das Limit')
})

for (const scheme of ['light', 'dark'] as const) {
  test(`the usage page has no finding in ${scheme} mode`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await page.goto('/en-US/usage')
    await expect(page.getByTestId('usage-tokens-chart')).toBeVisible()
    await expect(page.getByTestId('usage-week-chart')).toBeVisible()
    await expect(page.getByTestId('usage-five-hour-chart')).toBeVisible()
    await expect(page.getByTestId('usage-share-chart')).toBeVisible()
    await expect(page.getByTestId('usage-by-task').getByTestId('usage-line').first()).toBeVisible()
    expect(await accessibilityFindings(page)).toEqual([])
  })
}

test.describe('with a failing section', () => {
  test.use({ allowStatuses: [500] })

  test('a failed limit history shows the alert and says so in its card', async ({ page }) => {
    await page.route(/\/v1\/activity\/limits\?.*window=week/, (route) =>
      route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"code":"internal"}' }),
    )
    await page.goto('/en-US/usage')
    await expect(page.getByTestId('usage-week').getByRole('alert')).toContainText(
      'The history of the limit could not be loaded.',
    )
    await expect(page.getByTestId('usage-five-hour-chart')).toBeVisible()
  })

  test('accounts that could not be loaded are named, and nothing is said about them', async ({ page }) => {
    await page.route(/\/v1\/provider-accounts$/, (route) =>
      route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"code":"internal"}' }),
    )
    await page.goto('/en-US/usage')
    const week = page.getByTestId('usage-week')
    await expect(week).toContainText('The accounts could not be loaded')
    await expect(week.getByTestId('limit-line')).toHaveCount(1)
    await expect(week.getByTestId('usage-week-forecasts')).toHaveCount(0)

    await page.goto('/en-US/usage?account=team')
    await expect(week).toContainText('The accounts could not be loaded')
    await expect(week).not.toContainText('No account reports this limit.')
  })

  test('a failed section shows one alert and the rest stays', async ({ page }) => {
    await page.route(/\/v1\/usage\/series\?.*group_by=model/, (route) =>
      route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"code":"internal"}' }),
    )
    await page.goto('/en-US/usage')
    await expect(page.getByRole('alert')).toHaveCount(1)
    await expect(page.getByTestId('usage-models').getByRole('alert')).toContainText(
      'The data could not be loaded',
    )
    await expect(page.getByTestId('usage-total-tokens')).toBeVisible()
  })
})

test('merges without line counts say so instead of a value', async ({ page }) => {
  await page.route(/\/v1\/usage(\/series)?\?/, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    body.merged_changes = { tasks: 0, lines_added: 0, lines_removed: 0, tokens: 0 }
    await route.fulfill({ response, json: body })
  })
  await page.goto('/en-US/usage')
  const card = page.getByTestId('usage-per-line')
  await expect(card).toContainText('No merge in this range has line counts.')
  await expect(card).not.toContainText('tokens per changed line')
})

test.describe('external sessions', () => {
  test.beforeEach(async ({ request }) => {
    await request.post(`${apiOrigin}/__mock/external`)
  })

  test('the card shows each computer, and the tables name the external sessions', async ({ page }) => {
    await page.goto('/en-US/usage')
    const card = page.getByTestId('usage-external')
    const row = card.getByTestId('usage-external-row')
    await expect(row).toHaveCount(1)
    for (const text of ['laptop', 'personal', 'claude-sonnet-5-6', '5,000', '$0.40'])
      await expect(row).toContainText(text)
    const external = page.getByTestId('usage-by-task').getByRole('cell', { name: 'External session' })
    await expect(external).toBeVisible()
    await expect(external.getByRole('link')).toHaveCount(0)
  })

  test('the filter is in the address and hides the card for only runs', async ({ page }) => {
    const sent: string[] = []
    page.on('request', (r) => sent.push(r.url()))
    await page.goto('/en-US/usage')
    await page.getByLabel('Sessions', { exact: true }).selectOption('runs')
    await expect(page).toHaveURL(/sessions=runs/)
    await expect(page.getByTestId('usage-external')).toHaveCount(0)
    await expect.poll(() => sent.some((url) => /\/v1\/usage.*sessions=runs/.test(url))).toBe(true)
    await page.getByLabel('Sessions', { exact: true }).selectOption('external')
    await expect(page).toHaveURL(/sessions=external/)
    await page.reload()
    await expect(page.getByLabel('Sessions', { exact: true })).toHaveValue('external')
    await expect(page.getByTestId('usage-external-row')).toHaveCount(1)
    await expect(page.getByText('No run ended and no session was reported in this range.')).toHaveCount(0)
    await page.getByLabel('Sessions', { exact: true }).selectOption('all')
    await expect(page).not.toHaveURL(/sessions=/)
  })

  test('a chosen project has no external sessions', async ({ page }) => {
    await page.goto('/en-US/usage')
    await page.getByLabel('Project', { exact: true }).selectOption({ index: 1 })
    await expect(page.getByTestId('usage-external')).toContainText('External sessions have no project.')
  })

  test('a long unbroken computer name stays inside its row on a phone, in German', async ({ page }) => {
    const long = 'x'.repeat(100)
    await page.route(/\/v1\/usage\/external/, async (route) => {
      const response = await route.fetch()
      const body = JSON.parse(await response.text()) as { rows: { name: string }[] }
      for (const row of body.rows) row.name = long
      await route.fulfill({ response, json: body })
    })
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto('/de-DE/usage')
    const card = page.getByTestId('usage-external')
    await expect(card.getByRole('heading', { name: 'Externe Sitzungen' })).toBeVisible()
    const box = await card.getByText(long).boundingBox()
    expect(box!.x + box!.width).toBeLessThanOrEqual(390)
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)
  })

  for (const scheme of ['light', 'dark'] as const) {
    test(`the card has no finding in ${scheme} mode`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme })
      await page.goto('/en-US/usage')
      await expect(page.getByTestId('usage-external-row')).toHaveCount(1)
      expect(await accessibilityFindings(page)).toEqual([])
    })
  }
})

test('without a reported session the card says how to set a computer up', async ({ page }) => {
  await page.goto('/en-US/usage')
  const card = page.getByTestId('usage-external')
  await expect(card).toContainText('No session was reported in this range.')
  const setUp = card.getByRole('link', { name: 'Set up a computer' })
  await expect(setUp).toHaveAttribute('href', '/en-US/settings?tab=usage#usage-reporters')
  await setUp.click()
  await expect(page).toHaveURL(/\/en-US\/settings/)
})

test('completion costs retain the step and link to a run', async ({ page }) => {
  await page.goto('/en-US/usage?step=review')
  const panel = page.getByTestId('usage-attribution')
  await expect(panel).toContainText('350')
  const request = page.waitForRequest((req) => new URL(req.url()).pathname === '/v1/usage/summary')
  await page.reload()
  expect(new URL((await request).url()).searchParams.get('step')).toBe('review')

  await page.getByText('Filter completion costs', { exact: false }).click()
  await expect(page.getByLabel('Step key')).toHaveValue('review')
  await panel.locator('summary').press('Enter')
  await panel.getByRole('link').click()
  await expect(page.getByRole('region', { name: 'Terminal output of attempt 1' })).toBeVisible()
})

for (const locale of ['en-US', 'de-DE']) {
  test.describe(`summary retry in ${locale}`, () => {
    test.use({ allowStatuses: [503] })
    test(`completion states in ${locale}`, async ({ page }) => {
      let fail = true
      const ready = Promise.withResolvers<undefined>()
      await page.route(/\/v1\/usage\/summary\?/, async (route) => {
        await ready.promise
        if (fail) return route.fulfill({ status: 503, json: { code: 'unavailable' } })
        return route.fulfill({ json: { ...mockSummary(), reading: [], largest: [] } })
      })
      await page.goto('/' + locale + '/usage')
      const state = page.getByTestId('attribution-state')
      try {
        await expect(state.locator('[data-shape="tiles"]')).toBeVisible()
      } finally {
        ready.resolve(undefined)
      }
      const alert = state.getByRole('alert')
      await expect(alert.locator('svg').first()).toBeVisible()
      fail = false
      await alert.getByRole('button').click()
      await state.locator('summary').press('Enter')
      await expect(state).toContainText(
        locale === 'de-DE' ? 'Wähle einen längeren Zeitraum' : 'Choose a wider date range',
      )
    })
  })
  for (const colorScheme of ['light', 'dark'] as const) {
    test(`expanded completion evidence in ${locale} ${colorScheme}`, async ({ page }) => {
      await page.setViewportSize({ width: 360, height: 800 })
      await page.emulateMedia({ colorScheme })
      const data = mockSummary()
      const name = 'skill'.repeat(38)
      data.inventory = [{ kind: 'skill', status: 'offered', name, runs: 1 }]
      data.notices[0]!.name = 'plugin'.repeat(30)
      data.reading.push({ group: 'git', commands: 1, measured: 0, bytes: 0, largest: 0, partial: 1, runs: 1 })
      await page.route(/\/v1\/usage\/summary\?/, (route) => route.fulfill({ json: data }))
      await page.goto('/' + locale + '/usage')
      const panel = page.getByTestId('usage-attribution')
      await panel.locator('summary').press('Enter')
      await expect(panel).toContainText(locale === 'de-DE' ? '08.12.2026' : '12/08/2026')
      await expect(panel.locator('details')).toContainText(locale === 'de-DE' ? 'Unbekannt' : 'Unknown')
      await expect(panel.getByText(name, { exact: false })).toBeVisible()
      expect(
        await panel.evaluate(
          (el) => el.scrollWidth <= el.clientWidth && el.getBoundingClientRect().right <= innerWidth,
        ),
      ).toBe(true)
      expect(await accessibilityFindings(page, '[data-testid="usage-attribution"]')).toEqual([])
    })
  }
}

test('a custom 32-day range reloads as an inclusive daily report', async ({ page }) => {
  await page.goto('/en-US/usage?range=invalid&account=team')
  const range = page.getByRole('combobox', { name: 'Range' })
  await expect(range).toHaveValue('30d')
  await page.goto('/en-US/usage?range=custom&from=2026-01-01&to=2026-02-01&account=team')
  await expect(range).toHaveValue('custom')
  const report = page.waitForRequest((r) => new URL(r.url()).pathname === '/v1/usage')
  await page.reload()
  expect(Object.fromEntries(new URL((await report).url()).searchParams)).toMatchObject({
    from: '2026-01-01',
    to: '2026-02-01',
    account: 'team',
  })
  await range.selectOption('30d')
  await expect(page).not.toHaveURL(/range=/)
  await expect(page).toHaveURL(/account=team/)
})
