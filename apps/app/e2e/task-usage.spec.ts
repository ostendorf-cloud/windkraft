// SPDX-License-Identifier: Elastic-2.0

import { apiOrigin, expect, signIn, taskId, test } from './fixtures'

test('task usage shows the ended steps, their total and the limits from usage', async ({ page, context }) => {
  await signIn(context)
  await page.goto(`/en-US/tasks/${taskId(2)}`)
  const panel = page.getByRole('region', { name: 'Usage', exact: true })
  const table = panel.getByRole('table', { name: 'Usage of the task by step' })
  for (const cells of [
    [
      'Implement',
      '6',
      '3m',
      '1,200 in · 240 out · 300 cache write · 1,500 cache read',
      '50%',
      'approx. $2.50 (incomplete)',
      '40 kB average · 48 kB largest (known for 4 of 6 runs)',
    ],
    [
      'Review',
      '2',
      '1m',
      '600 in · 120 out · 400 cache write · 3,000 cache read',
      '75%',
      'approx. $1.25 estimated by Windkraft',
      'unknown',
    ],
    [
      'Total',
      '8',
      '4m',
      '1,800 in · 360 out · 700 cache write · 4,500 cache read',
      '64%',
      'approx. $3.75 (incomplete) estimated by Windkraft',
      '',
    ],
  ]) {
    const row = table
      .getByRole('row')
      .filter({ has: page.getByRole('cell', { name: cells[0], exact: true }) })
    await expect(row.getByRole('cell')).toHaveText(cells, { useInnerText: true })
  }
  await expect(table.getByRole('row')).toHaveCount(4)
  await page.setViewportSize({ width: 390, height: 800 })
  const scroller = panel.getByRole('region', { name: 'Usage of the task by step' })
  await scroller.focus()
  await expect(scroller).toBeFocused()
  await page.keyboard.press('ArrowRight')
  await expect.poll(() => scroller.evaluate((element) => element.scrollLeft)).toBeGreaterThan(0)
  for (const [text, reached] of [
    ['Weighted tokens used: 4,700 of 5,000', false],
    ['Runs: 8 of 8', true],
    ['Cost: $3.75 of $4.00', false],
    ['Run time: 4m of 3m', true],
  ] as const) {
    await expect(panel.getByRole('listitem').filter({ hasText: text })).toHaveClass(
      reached ? /text-destructive/ : /text-muted-foreground/,
    )
  }
})

test('task limits replace usage limits and disabled tokens stay off', async ({ page, context }) => {
  await signIn(context)
  await page.route(`${apiOrigin}/v1/tasks/${taskId(2)}`, async (route) => {
    const response = await route.fetch()
    const task = await response.json()
    task.limits_effective = {
      tokens: 0,
      used_tokens: 4700,
      runs: null,
      cost_usd: null,
      run_seconds: null,
      used_runs: 8,
      used_cost_usd: 3.75,
      used_run_seconds: 240,
    }
    await route.fulfill({ response, json: task })
  })
  await page.goto(`/en-US/tasks/${taskId(2)}`)
  const panel = page.getByRole('region', { name: 'Usage', exact: true })
  await expect(panel.getByRole('table')).toBeVisible()
  const line = panel.getByRole('list').first().getByRole('listitem')
  await expect(line).toHaveText(['Weighted tokens used: 4,700 of off'])
  await expect(line).toHaveClass(/text-muted-foreground/)
})

test('a task without ended runs has no usage table', async ({ page, context }) => {
  await signIn(context)
  await page.goto(`/en-US/tasks/${taskId(1)}`)
  const panel = page.getByRole('region', { name: 'Usage', exact: true })
  await expect(panel.getByText(/No run of this task ended yet/)).toBeVisible()
  await expect(panel.getByRole('table')).toHaveCount(0)
})
