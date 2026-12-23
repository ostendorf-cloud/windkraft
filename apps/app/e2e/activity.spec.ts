// SPDX-License-Identifier: Elastic-2.0

import AxeBuilder from '@axe-core/playwright'
import { apiOrigin, expect, signIn, test } from './fixtures'

test.beforeEach(async ({ page: _page, context }) => {
  await signIn(context)
})

test('the runs, the slots of today and how runs ended', async ({ page }) => {
  await page.goto('/en-US/activity')
  await expect(page.getByRole('heading', { name: 'Activity', level: 1 })).toBeVisible()
  await expect(page.getByTestId('activity-live-legend')).toContainText('workstation')
  await expect(page.getByTestId('activity-live-legend')).toContainText('laptop')
  await expect(page.getByTestId('activity-live-line')).toContainText('Slots now: 4')
  await expect(page.getByTestId('activity-live-chart').locator('rect title').first()).toContainText(
    'workstation: 1.5 on average, at most 2',
  )
  const endings = page.getByTestId('activity-endings-legend').getByRole('listitem')
  await expect(endings).toHaveText(['Done: 4', 'Sent back: 1', 'Failed: 1', 'Timeout: 1', 'Other: 1'])
})

test('a run that hit its time limit stands above the graphs with a link', async ({ page }) => {
  await page.goto('/en-US/activity')
  const alert = page.getByTestId('activity-timeouts')
  await expect(alert).toContainText('1 run hit the time limit of its step')
  const link = alert.getByRole('link', { name: '#1 Add cursor pagination' })
  await expect(link).toHaveAttribute('href', /\/en-US\/sessions\//)
  const above = await alert.boundingBox()
  const chart = await page.getByTestId('activity-live').boundingBox()
  expect(above!.y).toBeLessThan(chart!.y)
  await link.click()
  await expect(page).toHaveURL(/\/sessions\//)
})

test.describe('in a browser that is not on UTC', () => {
  test.use({ timezoneId: 'America/New_York' })

  test('the alert names the time in UTC, like the graphs', async ({ page }) => {
    await page.route(/\/v1\/runs\/endings/, async (route) => {
      const response = await route.fetch()
      const body = JSON.parse(await response.text()) as { timeouts: { ended_at: string }[] }
      body.timeouts[0]!.ended_at = '2026-12-21T22:15:00Z'
      await route.fulfill({ response, json: body })
    })
    await page.goto('/en-US/activity')
    await expect(page.getByTestId('activity-timeouts')).toContainText(/12\/21\/26, 10:15\sPM/)
  })
})

test('the graphs and the alert stay while the next bucket loads', async ({ page }) => {
  await page.clock.install()
  let hold = false
  let release = () => {}
  const released = new Promise<void>((resolve) => (release = resolve))
  const held: string[] = []
  await page.route(/\/v1\/runs\//, async (route) => {
    if (hold) {
      held.push(route.request().url())
      await released
    }
    await route.fallback()
  })
  await page.goto('/en-US/activity')
  const first = page.getByTestId('activity-live-chart').locator('rect title').first()
  const before = await first.textContent()
  await expect(page.getByTestId('activity-endings-chart')).toBeVisible()

  hold = true
  await page.clock.fastForward('16:00')
  await expect.poll(() => held.filter((url) => url.includes('/runs/endings')).length).toBeGreaterThan(0)
  await expect(page.getByTestId('activity-live-chart')).toBeVisible()
  await expect(page.getByTestId('activity-endings-chart')).toBeVisible()
  await expect(page.getByTestId('activity-timeouts')).toBeVisible()
  // The answer on the screen is drawn with its own range.
  expect(await first.textContent()).toBe(before)

  release()
  await expect(first).not.toHaveText(before!)
})

test('the range, the filters and the split live in the address', async ({ page }) => {
  const requests: string[] = []
  page.on('request', (request) => {
    if (request.url().includes('/v1/runs/')) requests.push(request.url())
  })
  await page.goto('/en-US/activity')
  await expect(page.getByTestId('activity-live-chart')).toBeVisible()
  expect(requests.some((url) => url.includes('bucket=15m') && url.includes('group_by=runner'))).toBe(true)

  await page.getByRole('combobox', { name: 'Range' }).selectOption('7d')
  await expect(page).toHaveURL(/range=7d/)
  await expect.poll(() => requests.some((url) => url.includes('bucket=1h'))).toBe(true)

  await page.getByRole('button', { name: 'Step', exact: true }).click()
  await expect(page).toHaveURL(/by=step/)
  await expect(page.getByTestId('activity-live-legend')).toContainText('Chat')

  await page.getByRole('button', { name: 'Account', exact: true }).click()
  await expect(page.getByTestId('activity-live-legend')).toContainText('No account')

  // The slots belong to all projects and accounts.
  await page.getByRole('combobox', { name: 'Account' }).selectOption('personal')
  await expect(page).toHaveURL(/account=personal/)
  await expect(page.getByTestId('activity-live-chart')).toBeVisible()
  await expect(page.getByTestId('activity-live-line')).toHaveCount(0)

  await page.reload()
  await expect(page.getByRole('combobox', { name: 'Range' })).toHaveValue('7d')
  await expect(page.getByRole('button', { name: 'Account', exact: true })).toHaveAttribute(
    'aria-pressed',
    'true',
  )
})

test('a range without runs says so and shows no alert', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/empty`)
  await page.goto('/en-US/activity')
  await expect(page.getByText('No run was live in this range.')).toBeVisible()
  await expect(page.getByText('No run ended in this range.')).toBeVisible()
  await expect(page.getByTestId('activity-timeouts')).toHaveCount(0)
})

test('the German page', async ({ page }) => {
  await page.goto('/de-DE/activity')
  await expect(page.getByRole('heading', { name: 'Aktivität', level: 1 })).toBeVisible()
  await expect(page.getByTestId('activity-timeouts')).toContainText('1 Lauf erreichte das Zeitlimit')
  await expect(page.getByTestId('activity-live-line')).toContainText('Slots jetzt: 4')
})

test('long unbroken names stay inside their rows at phone width', async ({ page }) => {
  const long = 'x'.repeat(120)
  await page.route(/\/v1\/runs\//, async (route) => {
    const response = await route.fetch()
    const body = JSON.parse(await response.text()) as {
      points: { label?: string }[]
      timeouts?: { task_title: string; runner_name: string }[]
    }
    for (const point of body.points) if (point.label) point.label = long
    for (const run of body.timeouts ?? []) Object.assign(run, { task_title: long, runner_name: long })
    await route.fulfill({ response, json: body })
  })
  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/en-US/activity')
  await expect(page.getByTestId('activity-live-legend')).toContainText(long)
  await expect(page.getByTestId('activity-timeouts')).toContainText(long)
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  )
  expect(overflow).toBeLessThanOrEqual(0)
  for (const row of await page.getByTestId('activity-timeouts').getByRole('listitem').all()) {
    const box = await row.boundingBox()
    expect(box!.x + box!.width).toBeLessThanOrEqual(360)
  }
})

for (const scheme of ['light', 'dark'] as const) {
  test(`the activity page has no finding in ${scheme} mode`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await page.goto('/en-US/activity')
    await expect(page.getByTestId('activity-endings-chart')).toBeVisible()
    const result = await new AxeBuilder({ page }).analyze()
    expect(
      result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`),
    ).toEqual([])
  })
}

test.describe('with a failing report', () => {
  test.use({ allowStatuses: [500] })

  test('the live runs fail: one alert with one retry, and how runs ended stays', async ({ page }) => {
    await page.route(/\/v1\/runs\/activity/, (route) =>
      route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"code":"internal"}' }),
    )
    await page.goto('/en-US/activity')
    await expect(page.getByTestId('activity-endings-chart')).toBeVisible()
    await expect(page.getByRole('button', { name: 'Try again' })).toHaveCount(1)
    await expect(page.getByText('A part of the page could not be loaded')).toHaveCount(0)
  })

  test('one alert, and the other graph stays', async ({ page }) => {
    await page.route(/\/v1\/runs\/endings/, (route) =>
      route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"code":"internal"}' }),
    )
    await page.goto('/en-US/activity')
    await expect(page.getByRole('alert').first()).toContainText('A part of the page could not be loaded')
    await expect(page.getByTestId('activity-live-chart')).toBeVisible()
  })
})

test.describe('the view Hold-ups', () => {
  const graphs = ['activity-tasks', 'activity-slots', 'activity-cpu', 'activity-memory', 'activity-quota']

  test('says what holds the work up and lives in the address', async ({ page }) => {
    await page.goto('/en-US/activity')
    await page.getByRole('button', { name: 'Hold-ups' }).click()
    await expect(page).toHaveURL(/view=hold-ups/)
    await expect(page.getByTestId('today-open')).toHaveText('7')
    await expect(page.getByTestId('activity-reading-findings')).toContainText(
      'tasks waited 12 min for a runner. The hosts have room: more slots help.',
    )
    await expect(page.getByTestId('wait-owner-median')).toContainText('5 min')
    await expect(page.getByTestId('wait-operator-median')).toContainText('–')
    await expect(page.getByTestId('activity-days-chart')).toBeVisible()
    await page.reload()
    await expect(page.getByRole('button', { name: 'Hold-ups' })).toHaveAttribute('aria-pressed', 'true')
  })

  test('the pointer marks a time in all graphs', async ({ page }) => {
    await page.goto('/en-US/activity?view=hold-ups')
    const chart = page.getByTestId('activity-cpu-chart')
    await chart.scrollIntoViewIfNeeded()
    const box = (await chart.boundingBox())!
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2)
    const places = []
    for (const name of graphs) {
      places.push(await page.getByTestId(`${name}-marker`).getAttribute('x1'))
    }
    expect(new Set(places).size).toBe(1)
    await expect(page.getByTestId('activity-cpu-legend')).toContainText('workstation: 40%')
    await expect(page.getByTestId('activity-quota-legend')).toContainText('personal: 30%')
  })

  test('the arrow keys move the mark and Escape removes it', async ({ page }) => {
    await page.goto('/en-US/activity?view=hold-ups')
    await page.getByTestId('activity-memory-chart').focus()
    await page.keyboard.press('Home')
    const marker = page.getByTestId('activity-quota-marker')
    const first = Number(await marker.getAttribute('x1'))
    await page.keyboard.press('ArrowRight')
    await expect.poll(async () => Number(await marker.getAttribute('x1'))).toBeGreaterThan(first)
    await page.keyboard.press('Escape')
    for (const name of graphs) await expect(page.getByTestId(`${name}-marker`)).toHaveCount(0)
  })

  test.describe('with a failing report', () => {
    test.use({ allowStatuses: [500] })

    test('one card shows the error with a retry and the others stay', async ({ page }) => {
      await page.route(/\/v1\/activity\/reading/, (route) =>
        route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"code":"internal"}' }),
      )
      await page.goto('/en-US/activity?view=hold-ups')
      const reading = page.getByTestId('activity-reading')
      await expect(reading.getByRole('button', { name: 'Try again' })).toBeVisible()
      await expect(page.getByRole('button', { name: 'Try again' })).toHaveCount(1)
      await expect(page.getByTestId('activity-cpu-chart')).toBeVisible()
    })
  })

  test('the German view', async ({ page }) => {
    await page.goto('/de-DE/activity?view=hold-ups')
    await expect(page.getByTestId('activity-reading-findings')).toContainText('mehr Slots helfen')
    await expect(page.getByRole('heading', { name: 'Wartezeiten' })).toBeVisible()
  })

  test('long unbroken names stay inside at phone width', async ({ page }) => {
    const long = 'x'.repeat(120)
    await page.route(/\/v1\/activity\/resources/, async (route) => {
      const response = await route.fetch()
      const body = JSON.parse(await response.text()) as {
        runners: { name: string }[]
        accounts: { account: string }[]
      }
      for (const r of body.runners) r.name = long + r.name
      for (const a of body.accounts) a.account = long
      await route.fulfill({ response, json: body })
    })
    await page.setViewportSize({ width: 360, height: 800 })
    await page.goto('/en-US/activity?view=hold-ups')
    await expect(page.getByTestId('activity-cpu-legend')).toContainText(long)
    await expect(page.getByTestId('wait-runner-median')).toBeVisible()
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)
  })

  for (const scheme of ['light', 'dark'] as const) {
    test(`has no accessibility finding in ${scheme} mode`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme })
      await page.goto('/en-US/activity?view=hold-ups')
      await expect(page.getByTestId('activity-days-chart')).toBeVisible()
      const result = await new AxeBuilder({ page }).analyze()
      expect(
        result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`),
      ).toEqual([])
    })
  }

  test('the table for screen readers names the time before the recording as unknown', async ({ page }) => {
    await page.route(/\/v1\/activity\/tasks/, async (route) => {
      const response = await route.fetch()
      const body = (await response.json()) as { recorded_from: string; points: { start: string }[] }
      const recorded = Date.now() - 6 * 3_600_000
      body.recorded_from = new Date(recorded).toISOString()
      body.points = body.points.filter((p) => Date.parse(p.start) >= recorded)
      await route.fulfill({ response, json: body })
    })
    await page.goto('/en-US/activity?view=hold-ups')
    const rows = page.getByTestId('activity-tasks').locator('tbody tr')
    await expect(rows.first().locator('td').first()).toHaveText('not known')
    await expect(rows.last().locator('td').first()).toHaveText('0')
  })

  test.describe('with a time zone the server does not know', () => {
    test.use({ allowStatuses: [400], timezoneId: 'Europe/Kyiv' })

    test('the days are in UTC and the page says so', async ({ page }) => {
      await page.route(/\/v1\/activity\/(today|tasks)\?/, async (route) => {
        const url = new URL(route.request().url())
        if (url.searchParams.get('time_zone') === 'UTC') return route.fallback()
        await route.fulfill({
          status: 400,
          contentType: 'application/problem+json',
          body: JSON.stringify({
            type: 'about:blank',
            title: 'Invalid request',
            status: 400,
            code: 'validation_failed',
            errors: [{ field: 'time_zone', code: 'invalid_format' }],
          }),
        })
      })
      await page.goto('/en-US/activity?view=hold-ups')
      await expect(page.getByTestId('today-open')).toHaveText('7')
      await expect(page.getByTestId('today-utc')).toContainText('The days are in UTC')
      await expect(page.getByTestId('days-utc')).toContainText('The days are in UTC')
      await expect(page.getByTestId('wait-owner-median')).toContainText('5 min')
      await expect(page.getByRole('button', { name: 'Try again' })).toHaveCount(0)
    })
  })
})
