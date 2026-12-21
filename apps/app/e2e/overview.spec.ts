// SPDX-License-Identifier: Elastic-2.0

import AxeBuilder from '@axe-core/playwright'
import { apiOrigin, expect, signIn, taskId, test } from './fixtures'

test.beforeEach(async ({ page: _page, context }) => {
  await signIn(context)
})

test('the root shows the overview and does not redirect', async ({ page }) => {
  await page.goto('/en-US')
  await expect(page.getByRole('heading', { name: 'Overview', level: 1 })).toBeVisible()
  await expect(page).not.toHaveURL(/inbox/)
  await expect(page.getByRole('heading', { name: 'Needs you (2)', level: 2 })).toBeVisible()
  await expect(page.getByText('Operator tasks (2)')).toBeVisible()
  await expect(page.getByTestId('overview-needs-you')).not.toContainText('Fix login redirect')
  await expect(page.getByRole('heading', { name: 'Runners', level: 2 })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Usage per account', level: 2 })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Overview', exact: true })).toHaveAttribute(
    'aria-current',
    'page',
  )
})

test('the status line is on every page', async ({ page }) => {
  await page.goto('/en-US/tasks')
  const line = page.getByTestId('status-line')
  await expect(line).toContainText('2 need you')
  await expect(line).toContainText('working')
  await expect(line).toContainText('done')
})

test('the overview shows the runs of a host and the usage of a provider', async ({ page }) => {
  await page.goto('/en-US')
  const host = page.getByTestId('overview-host').first()
  await expect(host).toContainText('workstation')
  await expect(host).toContainText('Add cursor pagination')
  await expect(page.getByTestId('provider-tile')).toContainText('personal / claude')
  await expect(page.getByTestId('overview-usage-card')).toContainText('personal / claude')
})

test('a needs-you item opens in the panel and an answer selects the next one', async ({ page }) => {
  await page.goto('/en-US')
  await page.getByRole('link', { name: /Plan the export/ }).click()
  await expect(page).toHaveURL(new RegExp(`task=${taskId(3)}`))
  await page.getByRole('button', { name: 'Approve' }).click()
  await expect(page).toHaveURL(new RegExp(`task=${taskId(4)}`))
})

test('the range is in the URL and survives a reload', async ({ page }) => {
  await page.goto('/en-US')
  await page.getByLabel('Range').selectOption('7d')
  await expect(page).toHaveURL(/range=7d/)
  await page.reload()
  await expect(page.getByLabel('Range')).toHaveValue('7d')
  await page.getByLabel('Range').selectOption('24h')
  await expect(page).not.toHaveURL(/range=/)
})

test('compact mode hides the charts and keeps the numbers', async ({ page }) => {
  await page.goto('/en-US')
  await expect(page.getByTestId('overview-usage-chart')).toBeVisible()
  await expect(page.getByTestId('overview-host-chart')).toBeVisible()
  await page.getByRole('switch', { name: 'Compact' }).click()
  await expect(page).toHaveURL(/compact=1/)
  await expect(page.getByTestId('overview-usage-chart')).toHaveCount(0)
  await expect(page.getByTestId('overview-host-chart')).toHaveCount(0)
  await expect(page.getByTestId('provider-tile')).toBeVisible()
  await page.reload()
  await expect(page.getByRole('switch', { name: 'Compact' })).toBeChecked()
  await expect(page.getByTestId('overview-usage-chart')).toHaveCount(0)
})

test('on a phone needs you comes first and the page does not scroll sideways', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto('/en-US')
  const needs = await page.getByRole('heading', { name: /Needs you/, level: 2 }).boundingBox()
  const stats = await page.getByRole('heading', { name: 'Agents and usage', level: 2 }).boundingBox()
  const hosts = await page.getByRole('heading', { name: 'Runners', level: 2 }).boundingBox()
  expect(needs!.y).toBeLessThan(stats!.y)
  expect(stats!.y).toBeLessThan(hosts!.y)
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  )
  expect(overflow).toBeLessThanOrEqual(0)
})

test.describe('with a failing usage', () => {
  test.use({ allowStatuses: [500] })

  test('a failed section shows an error with a retry and the others stay', async ({ page }) => {
    await page.route(`${apiOrigin}/v1/usage/series*`, (route) =>
      route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"code":"internal"}' }),
    )
    await page.goto('/en-US')
    await expect(page.getByRole('alert').first()).toBeVisible()
    await expect(page.getByRole('button', { name: 'Try again' }).first()).toBeVisible()
    await expect(page.getByRole('heading', { name: 'Needs you (2)', level: 2 })).toBeVisible()
  })
})

for (const scheme of ['light', 'dark'] as const) {
  test(`the overview has no finding in ${scheme} mode`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await page.goto('/en-US')
    await expect(page.getByTestId('overview-usage-chart')).toBeVisible()
    const result = await new AxeBuilder({ page }).analyze()
    expect(
      result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`),
    ).toEqual([])
  })
}
