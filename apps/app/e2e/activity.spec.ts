// SPDX-License-Identifier: Elastic-2.0

import type { Page } from '@playwright/test'
import type { Schemas } from '@windkraft/api-client'
import { accessibilityFindings, apiOrigin, expect, signIn, taskId, test } from './fixtures'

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
  await expect(page.getByTestId('activity-live-legend')).toContainText('Earlier chat')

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
    expect(await accessibilityFindings(page)).toEqual([])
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
  })

  test('one alert, and the other graph stays', async ({ page }) => {
    await page.route(/\/v1\/runs\/endings/, (route) =>
      route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"code":"internal"}' }),
    )
    await page.goto('/en-US/activity')
    await expect(page.getByRole('alert')).toHaveCount(1)
    await expect(page.getByTestId('activity-endings').getByRole('alert')).toContainText(
      'The data could not be loaded',
    )
    await expect(page.getByTestId('activity-live-chart')).toBeVisible()
  })
})

test('the view "Results" has its own address, and only the open view reads', async ({ page }) => {
  const requests: string[] = []
  page.on('request', (request) => {
    if (request.url().includes('/v1/runs/')) requests.push(new URL(request.url()).pathname)
  })
  await page.goto('/en-US/activity?view=results')
  await expect(page.getByRole('button', { name: 'Results' })).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByTestId('results-returns')).toContainText('All returns')
  await expect(page.getByTestId('results-returns')).toContainText('Automatic returns before review · 2')
  // The open of the event stream reads a second time, so only the paths count.
  expect([...new Set(requests)]).toEqual(['/v1/runs/statistics'])
  await page.getByRole('button', { name: 'Runs', exact: true }).click()
  await expect(page).not.toHaveURL(/view=/)
  await expect(page.getByTestId('activity-live-chart')).toBeVisible()
  await expect(page.getByTestId('results-returns')).toHaveCount(0)
})

test('the split, the note for few cases and the findings under a filter', async ({ page }) => {
  await page.goto('/en-US/activity?view=results')
  const passed = page.getByTestId('results-rounds').getByRole('table').first()
  await expect(passed.getByRole('row', { name: /Implement/ })).toContainText('75%')
  await expect(passed.getByRole('row', { name: /Review/ })).toContainText('Too few for a percentage')
  await expect(page.getByTestId('results-findings')).toContainText('Rejected as duplicate')

  await page.getByRole('button', { name: 'Model', exact: true }).click()
  await expect(page).toHaveURL(/split=model/)
  await expect(page.getByTestId('results-returns')).toContainText('Default model')

  await page.getByRole('combobox', { name: 'Account' }).selectOption('personal')
  await expect(page.getByTestId('results-findings')).toContainText('cannot be filtered by account or runner')
  await expect(page.getByTestId('results-findings').getByRole('table')).toHaveCount(0)
})

test('a number leads to its tasks, with the period and the filters, and back', async ({ page }) => {
  await page.goto('/en-US/activity?view=results&range=7d&split=step')
  const request = page.waitForRequest((r) => r.url().includes('/v1/runs/statistics/tasks'))
  await page.getByRole('link', { name: '2, Conflict, Implement: show the tasks' }).click()
  const url = new URL((await request).url())
  expect(Object.fromEntries(url.searchParams)).toMatchObject({
    metric: 'returned',
    key: 'implement',
    reason: 'conflict',
    group_by: 'step',
  })
  await expect(page).toHaveURL(/activity\/tasks\?.*range=7d/)
  await expect(page.getByTestId('statistics-tasks')).toContainText('#1 Add cursor pagination')
  await expect(page.getByTestId('statistics-tasks')).toContainText('Counted 2 times')
  await expect(page.getByText('Returns · Conflict')).toBeVisible()
  await page.getByRole('link', { name: 'Back to the results' }).click()
  await expect(page).toHaveURL(/range=7d.*view=results|view=results.*range=7d/)
})

test('the cost of repeats is split, and usage says how many runs reported it', async ({ page }) => {
  await page.goto('/en-US/activity?view=results')
  const tables = page.getByTestId('results-repeats').getByRole('table')
  await expect(tables).toHaveCount(3)
  const [, runTime, usage] = [tables.nth(0), tables.nth(1), tables.nth(2)]
  for (const table of [runTime, usage]) {
    await expect(table.getByRole('columnheader', { name: 'After a failure' })).toBeVisible()
    await expect(table.getByRole('columnheader', { name: 'For another round' })).toBeVisible()
  }
  const row = usage.getByRole('row', { name: /Implement/ })
  await expect(row).toContainText('2 of 3 runs reported usage')
  await expect(row).toContainText('2 of 2 runs reported usage')
  await expect(row).toContainText('Not reported')
  await expect(row).toContainText('0 of 1 run reported usage')
})

test('a group without a repeat says so instead of missing usage', async ({ page }) => {
  await page.route(/\/v1\/runs\/statistics\?/, async (route) => {
    const response = await route.fetch()
    const body = JSON.parse(await response.text()) as {
      groups: { repeated: Record<string, { runs: number; runs_with_usage: number }> }[]
    }
    for (const part of Object.values(body.groups[1]!.repeated))
      Object.assign(part, { runs: 0, runs_with_usage: 0 })
    await route.fulfill({ response, json: body })
  })
  await page.goto('/en-US/activity?view=results')
  const usage = page.getByTestId('results-repeats').getByRole('table').nth(2)
  const row = usage.getByRole('row', { name: /Review/ })
  await expect(row).toContainText('No repeated runs')
  await expect(row).not.toContainText('Not reported')
})

test('the failures of a runner lead to their tasks, and back without a filter', async ({ page }) => {
  await page.goto('/en-US/activity?view=results')
  const request = page.waitForRequest((r) => r.url().includes('/v1/runs/statistics/tasks'))
  await page.getByRole('link', { name: /1, Failed, workstation: show the tasks/ }).click()
  const url = new URL((await request).url())
  expect(url.searchParams.get('metric')).toBe('failed')
  expect(url.searchParams.get('runner')).toBeTruthy()
  await expect(page.getByText('Failed runs · workstation')).toBeVisible()
  await page.getByRole('link', { name: 'Back to the results' }).click()
  await expect(page).toHaveURL(/view=results/)
  await expect(page).not.toHaveURL(/runner=/)
})

test('the results in German', async ({ page }) => {
  await page.goto('/de-DE/activity?view=results')
  await expect(page.getByTestId('results-returns')).toContainText('Alle Rückgaben')
  await expect(page.getByTestId('results-rounds')).toContainText('Zu wenige für einen Prozentwert')
})

test('long unbroken names stay inside the results at phone width', async ({ page }) => {
  const long = 'x'.repeat(120)
  await page.route(/\/v1\/runs\/statistics/, async (route) => {
    const response = await route.fetch()
    const body = JSON.parse(await response.text()) as {
      groups?: { label: string }[]
      checks?: { name: string }[]
      items?: { title: string; project_name: string }[]
    }
    for (const group of body.groups ?? []) group.label = long
    for (const check of body.checks ?? []) check.name = long
    for (const item of body.items ?? []) Object.assign(item, { title: long, project_name: long })
    await route.fulfill({ response, json: body })
  })
  await page.setViewportSize({ width: 360, height: 800 })
  const overflow = () =>
    page.evaluate(() => {
      const wide = [...document.querySelectorAll('main, main table')].map(
        (el) => el.scrollWidth - el.clientWidth,
      )
      return Math.max(document.documentElement.scrollWidth - document.documentElement.clientWidth, ...wide)
    })
  await page.goto('/en-US/activity?view=results')
  await expect(page.getByTestId('results-returns')).toContainText(long)
  expect(await overflow()).toBeLessThanOrEqual(0)
  await page.goto('/en-US/activity/tasks?metric=returned')
  await expect(page.getByTestId('statistics-tasks')).toContainText(long)
  expect(await overflow()).toBeLessThanOrEqual(0)
})

test('a task that was sent back lists its rounds with a link to the comment', async ({ page }) => {
  await page.goto(`/en-US/tasks/${taskId(1)}`)
  const rounds = page.getByTestId('task-rounds')
  await expect(rounds).toContainText('The task is in round 2.')
  await expect(rounds).toContainText('Round 2: Review sent it back to Implement')
  await expect(rounds).toContainText('Red checks: build')
})

test('the link of a round moves to a comment on a later page', async ({ page }) => {
  // The result that sent the task back is on the second page of comments only.
  let wanted = ''
  await page.route(/\/v1\/tasks\/[^/]+\/rounds$/, async (route) => {
    const response = await route.fetch()
    const body = JSON.parse(await response.text()) as { returns: { comment_id: string }[] }
    wanted = body.returns[0]!.comment_id
    await route.fulfill({ response, json: body })
  })
  await page.route(/\/v1\/tasks\/[^/]+\/comments\?/, async (route) => {
    const url = new URL(route.request().url())
    const later = url.searchParams.get('cursor') === 'later'
    url.searchParams.delete('cursor')
    const response = await route.fetch({ url: url.toString() })
    const { items } = JSON.parse(await response.text()) as { items: object[] }
    const result = { ...items[0], id: wanted, kind: 'result', body: 'Sent back.' }
    await route.fulfill({ response, json: later ? { items: [result] } : { items, next_cursor: 'later' } })
  })
  await page.goto(`/en-US/tasks/${taskId(1)}`)
  await page.getByTestId('task-rounds').getByRole('button', { name: 'Show the comment' }).click()
  const comment = page.locator(`[id="comment-${wanted}"]`)
  await expect(comment).toBeFocused()
  await expect(comment).toBeInViewport()
})

test('the cancel of a task an agent filed takes a reason', async ({ page }) => {
  await page.goto(`/en-US/tasks/${taskId(2)}`)
  await page.getByRole('button', { name: 'Cancel task', exact: true }).click()
  const dialog = page.getByRole('alertdialog')
  await dialog.getByRole('combobox', { name: 'Reason (optional)' }).selectOption('duplicate')
  const request = page.waitForRequest((r) => r.url().endsWith('/cancel'))
  await dialog.getByRole('button', { name: 'Cancel the task' }).click()
  expect((await request).postDataJSON()).toEqual({ reason: 'duplicate' })
  await expect(page.getByText('Task canceled')).toBeVisible()
})

for (const scheme of ['light', 'dark'] as const) {
  test(`the results have no finding in ${scheme} mode`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    for (const [path, ready] of [
      ['/en-US/activity?view=results', 'results-findings'],
      ['/en-US/activity/tasks?metric=returned', 'statistics-tasks'],
    ] as const) {
      await page.goto(path)
      await expect(page.getByTestId(ready)).toBeVisible()
      expect(await accessibilityFindings(page)).toEqual([])
    }
  })
}

test('a reject that cancels the task of an agent takes a reason', async ({ page }) => {
  // The mock workflow sends a rejected plan back. Here the reject cancels, and an agent filed the task.
  await page.route(/\/v1\/workflows\/[^/]+\/revisions\//, async (route) => {
    const response = await route.fetch()
    const body = JSON.parse(await response.text()) as {
      steps: { key: string; outcomes: { key: string; to: string }[] }[]
    }
    const reject = body.steps
      .find((s) => s.key === 'plan_approval')!
      .outcomes.find((o) => o.key === 'reject')!
    reject.to = 'canceled'
    await route.fulfill({ response, json: body })
  })
  await page.route(new RegExp(`/v1/tasks/${taskId(3)}$`), async (route) => {
    const response = await route.fetch()
    const body = JSON.parse(await response.text()) as object
    await route.fulfill({ response, json: { ...body, created_by: 'agent' } })
  })
  await page.goto(`/en-US/tasks/${taskId(3)}`)
  await page.getByRole('combobox', { name: 'Reason for rejecting (optional)' }).selectOption('not_wanted')
  await page
    .getByRole('textbox', { name: /Comment/ })
    .first()
    .fill('We do not need it.')
  const request = page.waitForRequest((r) => r.url().endsWith('/respond'))
  await page.getByRole('button', { name: 'Reject' }).click()
  expect((await request).postDataJSON()).toMatchObject({ outcome: 'reject', cancel_reason: 'not_wanted' })
})

test.describe('the view Hold-ups', () => {
  /**
   * Opens the view and waits for the answers of the named reports. On a busy host an answer can take longer
   * than `expect` waits.
   */
  async function openWithAnswers(page: Page, ...reports: ('tasks' | 'today')[]) {
    const answers = reports.map((report) =>
      page.waitForResponse(
        (response) => new URL(response.url()).pathname === `/v1/activity/${report}` && response.ok(),
      ),
    )
    await page.goto('/en-US/activity?view=hold-ups')
    await Promise.all(answers)
  }

  const graphs = ['activity-tasks', 'activity-slots', 'activity-cpu', 'activity-memory', 'activity-quota']

  test('says what holds the work up and lives in the address', async ({ page }) => {
    await page.goto('/en-US/activity')
    await page.getByRole('button', { name: 'Hold-ups' }).click()
    await expect(page).toHaveURL(/view=hold-ups/)
    await expect(page.getByTestId('today-open')).toHaveText('7')
    await expect(page.getByTestId('activity-reading-findings')).toContainText(
      'tasks waited 12 min for a runner. The hosts have room: more slots help.',
    )
    await expect(page.getByTestId('wait-person-median')).toContainText('5 min')
    await expect(page.getByTestId('wait-orchestrator-median')).toContainText('–')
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
      await openWithAnswers(page, 'tasks')
      await expect(page.getByTestId('activity-days-chart')).toBeVisible()
      expect(await accessibilityFindings(page)).toEqual([])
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
    await openWithAnswers(page, 'tasks')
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
      await openWithAnswers(page, 'today', 'tasks')
      await expect(page.getByTestId('today-open')).toHaveText('7')
      await expect(page.getByTestId('today-utc')).toContainText('The days are in UTC')
      await expect(page.getByTestId('days-utc')).toContainText('The days are in UTC')
      await expect(page.getByTestId('wait-person-median')).toContainText('5 min')
      await expect(page.getByRole('button', { name: 'Try again' })).toHaveCount(0)
    })
  })
})

test.describe('the view Orchestrator', () => {
  test('shows turns, decisions and answer times', async ({ page }) => {
    await page.goto('/en-US/activity')
    await page.getByRole('button', { name: 'Orchestrator', exact: true }).click()
    await expect(page).toHaveURL(/view=orchestrator/)
    const turns = page.getByTestId('orchestrator-turns')
    await expect(turns.getByRole('row').filter({ hasText: 'Sort' })).toContainText('$0.84')
    await expect(turns).toContainText('11 of 13 runs reported usage')
    await expect(turns.getByRole('row').filter({ hasText: 'Outside session' })).toContainText('Not recorded')
    const decisions = page.getByTestId('orchestrator-decisions')
    const tasks = decisions.getByRole('row').filter({ hasText: 'Create, change, park and start tasks' })
    await expect(tasks).toContainText('Authority now: Alone')
    await expect(tasks.getByRole('cell')).toHaveText([
      /Create, change, park and start tasks/,
      /10$/,
      /0$/,
      /0$/,
      /0$/,
      /2$/,
    ])
    await expect(decisions.getByRole('row').filter({ hasText: 'Total' }).getByRole('cell')).toHaveText([
      'Total',
      /10$/,
      /3$/,
      /4$/,
      /1$/,
      /2$/,
    ])
    const answers = page.getByTestId('orchestrator-answers')
    await expect(answers.getByRole('row').filter({ hasText: 'Questions in the chat' })).toContainText(
      'No answer',
    )
    await expect(answers.getByRole('row').filter({ hasText: 'Tasks passed on' })).toContainText('1h')
    expect(await accessibilityFindings(page)).toEqual([])
    await decisions.getByRole('link', { name: 'Change the authority' }).click()
    await expect(page).toHaveURL(/\/settings\?tab=orchestrator#orchestrator-authority$/)
    await expect(page.getByRole('heading', { name: 'Authority', exact: true })).toBeInViewport()
    await expect(page.locator('#notifications')).toHaveCount(0)
  })

  test('says so when the range has nothing', async ({ page }) => {
    await page.route(/\/v1\/activity\/orchestrator/, async (route) => {
      const response = await route.fetch()
      const body = JSON.parse(await response.text()) as Schemas['OrchestratorActivity']
      for (const row of body.turns) row.turns = 0
      for (const row of body.decisions)
        Object.assign(row, { alone: 0, accepted: 0, passed_on: 0, declined: 0, taken_back: 0 })
      body.answers.total.count = 0
      await route.fulfill({ response, json: body })
    })
    await page.goto('/en-US/activity?view=orchestrator')
    await expect(page.getByText('No work of the orchestrator')).toBeVisible()
    await expect(page.getByTestId('orchestrator-turns')).toHaveCount(0)
  })

  test.describe('with a failing report', () => {
    test.use({ allowStatuses: [500] })

    test('offers a retry after an error', async ({ page }) => {
      let fail = true
      await page.route(/\/v1\/activity\/orchestrator/, async (route) => {
        if (!fail) return route.fallback()
        await route.fulfill({
          status: 500,
          contentType: 'application/problem+json',
          body: JSON.stringify({ type: 'about:blank', title: 'Internal', status: 500, code: 'internal' }),
        })
      })
      await page.goto('/en-US/activity?view=orchestrator')
      const retry = page.getByRole('button', { name: 'Try again' })
      await expect(retry).toBeVisible()
      fail = false
      await retry.click()
      await expect(page.getByTestId('orchestrator-turns')).toBeVisible()
    })
  })

  test('reads in German, dark and at phone width without sideways scrolling', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 800 })
    await page.emulateMedia({ colorScheme: 'dark' })
    await page.goto('/de-DE/activity?view=orchestrator')
    await expect(page.getByTestId('orchestrator-turns')).toContainText('Externe Sitzung')
    await expect(page.getByTestId('orchestrator-decisions')).toContainText('Aktuelle Befugnis')
    await expect(page.getByTestId('orchestrator-answers')).toContainText('Weitergegebene Aufgaben')
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)
    expect(await accessibilityFindings(page)).toEqual([])
  })
})

test('automatic return evidence fits a phone in both languages', async ({ page }) => {
  const path = 'folder/' + 'a'.repeat(400)
  await page.setViewportSize({ width: 360, height: 800 })
  await page.route(/\/v1\/tasks\/[^/]+\/comments\?/, async (route) => {
    const response = await route.fetch()
    const { items } = JSON.parse(await response.text()) as { items: object[] }
    const note = { ...items[0], kind: 'system', code: 'pre_review_return', body: path }
    await route.fulfill({ response, json: { items: [note], next_cursor: null } })
  })
  for (const locale of ['en-US', 'de-DE']) {
    await page.emulateMedia({ colorScheme: locale === 'en-US' ? 'light' : 'dark' })
    await page.goto(`/${locale}/tasks/${taskId(1)}`)
    await expect(page.getByText(path)).toBeVisible()
    await expect(
      page.getByText(locale === 'en-US' ? /automatically before review/ : /automatisch zurückgegeben/),
    ).toBeVisible()
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
  }
})

test('a custom week reloads with hourly buckets and an exclusive end', async ({ page }) => {
  const range = page.getByRole('combobox', { name: 'Range' })
  await page.goto('/en-US/activity?range=invalid')
  await expect(range).toHaveValue('24h')
  await page.goto('/en-US/activity?range=custom&from=2026-01-01&to=2026-01-07&by=step')
  await expect(range).toHaveValue('custom')
  const report = page.waitForRequest((r) => new URL(r.url()).pathname === '/v1/runs/activity')
  await page.reload()
  expect(Object.fromEntries(new URL((await report).url()).searchParams)).toMatchObject({
    from: '2026-01-01T00:00:00.000Z',
    to: '2026-01-08T00:00:00.000Z',
    bucket: '1h',
    group_by: 'step',
  })
  await range.selectOption('24h')
  await expect(page).not.toHaveURL(/range=/)
  await expect(page).toHaveURL(/by=step/)
})
