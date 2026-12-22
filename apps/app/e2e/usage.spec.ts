// SPDX-License-Identifier: Elastic-2.0

import AxeBuilder from '@axe-core/playwright'
import { expect, signIn, test } from './fixtures'

const projectId = '0192f0a0-0000-7000-8000-000000000010'

test.beforeEach(async ({ page: _page, context }) => {
  await signIn(context)
})

test('the summary, the models and the yield of the range', async ({ page }) => {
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

  // Sorted by share, with the model that has no name last as its own row.
  const rows = page.getByTestId('usage-model-row')
  await expect(rows).toHaveCount(3)
  await expect(rows.nth(0)).toContainText('claude-opus-5-5')
  await expect(rows.nth(0)).toContainText('62%')
  await expect(rows.nth(0)).toContainText('Anthropic')
  await expect(rows.nth(1)).toContainText('gpt-6.3-astra')
  await expect(rows.nth(1)).toContainText('OpenAI')
  await expect(rows.nth(2)).toContainText('Unknown model')
  await expect(rows.nth(2)).toContainText('Unknown provider')

  await expect(page.getByTestId('usage-tokens-legend')).toContainText('Cache write')
  await expect(page.getByTestId('usage-yield')).toContainText(
    '65,400 tokens per merged pull request (1 merged)',
  )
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

test('runs without an account or a project have their own names', async ({ page }) => {
  await page.route(/\/v1\/usage/, async (route) => {
    const response = await route.fetch()
    const body = JSON.parse(await response.text()) as {
      group_by: string | null
      points?: { key: string | null; label: string | null }[]
      rows?: { key: string | null; label: string | null }[]
    }
    if (body.group_by === 'account' || body.group_by === 'project') {
      for (const entry of [...(body.points ?? []), ...(body.rows ?? [])]) {
        entry.key = ''
        entry.label = ''
      }
    }
    await route.fulfill({ response, json: body })
  })
  await page.goto('/en-US/usage')
  await expect(page.getByTestId('usage-account').filter({ hasText: 'No account' })).toHaveCount(1)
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
  expect(requests.some((url) => url.includes('/v1/usage/series'))).toBe(false)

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
  await page.route(/\/v1\/usage/, async (route) => {
    const response = await route.fetch()
    const body = JSON.parse(await response.text()) as {
      group_by: string | null
      points?: { key: string | null; label: string | null }[]
      rows?: { key: string | null; label: string | null }[]
    }
    const name = long(body.group_by ?? 'none')
    for (const entry of [...(body.points ?? []), ...(body.rows ?? [])]) {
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
  await expect(page.getByTestId('usage-account').first()).toBeVisible()
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  )
  expect(overflow).toBeLessThanOrEqual(0)
  // A wide table may scroll inside its card, but the row holds the name: the name wraps and stays on screen.
  const names = page.getByText(/^(model|step|project|account)x+$/).filter({ visible: true })
  expect(await names.count()).toBeGreaterThanOrEqual(4)
  for (const name of await names.all()) {
    const box = await name.boundingBox()
    expect(box!.x + box!.width).toBeLessThanOrEqual(360)
  }
  const account = page.getByTestId('usage-account').first()
  const box = await account.boundingBox()
  const name = await account.getByText(long('account')).boundingBox()
  expect(name!.x + name!.width).toBeLessThanOrEqual(box!.x + box!.width + 1)
})

test('the German page has the same sections', async ({ page }) => {
  await page.goto('/de-DE/usage')
  await expect(page.getByTestId('usage-cost-note')).toContainText('nicht pro Token abgerechnet')
  await expect(page.getByTestId('usage-model-row').nth(2)).toContainText('Unbekanntes Modell')
})

for (const scheme of ['light', 'dark'] as const) {
  test(`the usage page has no finding in ${scheme} mode`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await page.goto('/en-US/usage')
    await expect(page.getByTestId('usage-tokens-chart')).toBeVisible()
    const result = await new AxeBuilder({ page }).analyze()
    expect(
      result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`),
    ).toEqual([])
  })
}

test.describe('with a failing section', () => {
  test.use({ allowStatuses: [500] })

  test('a failed section shows one alert and the rest stays', async ({ page }) => {
    await page.route(/\/v1\/usage\/series\?.*group_by=model/, (route) =>
      route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"code":"internal"}' }),
    )
    await page.goto('/en-US/usage')
    await expect(page.getByRole('alert').first()).toContainText('A part of the page could not be loaded')
    await expect(page.getByTestId('usage-total-tokens')).toBeVisible()
  })
})
