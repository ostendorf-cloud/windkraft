// SPDX-License-Identifier: Elastic-2.0

import { accessibilityFindings, expect, expectFormFits, signIn, test } from './fixtures'
import { mockSummary } from './mock-summary'
import { reviewId } from './mock-reviews'

// The settings page asks for a webhook, and a person without one gets 404.
test.use({ allowStatuses: [404] })

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

test('the overview and the page Usage lead to the reviews', async ({ page }) => {
  await page.goto('/en-US')
  const section = page.getByTestId('overview-usage-review')
  await expect(section).toContainText('Runs end at the time limit')
  await section.getByRole('link', { name: 'All reviews' }).click()
  await expect(page.getByRole('heading', { name: 'Usage reviews', level: 1 })).toBeVisible()
  const list = page.getByRole('list', { name: 'Usage reviews, newest first' })
  await expect(list.getByRole('listitem')).toHaveCount(1)
  await expect(list).toContainText('2 wastes named')

  await page.goto('/en-US/usage')
  await page.getByRole('link', { name: 'Usage reviews' }).click()
  await expect(page).toHaveURL(/\/en-US\/usage\/reviews$/)
})

test('a review asked for waits, and no second one can start', async ({ page }) => {
  await page.goto('/en-US/usage/reviews')
  await page.getByLabel('Range to review').selectOption('24h')
  const start = page.getByRole('button', { name: 'Review now' })
  await start.click()
  const list = page.getByRole('list', { name: 'Usage reviews, newest first' })
  await expect(list.getByRole('listitem')).toHaveCount(2)
  await expect(list.getByRole('listitem').first()).toContainText('Waiting')
  await expect(start).toBeDisabled()
})

test('the report shows the wastes and makes a task of a proposal', async ({ page }) => {
  await page.goto(`/en-US/usage/reviews/${reviewId}`)
  await expect(page.getByTestId('review-totals')).toContainText('480,000')
  await expect(page.getByTestId('review-totals')).toContainText('Runs that reported no usage: 2.')
  await expect(page.getByTestId('review-totals')).toContainText(
    'Signals left out of the input, those with the fewest tokens: 3.',
  )
  await expect(page.getByTestId('review-usage')).toContainText('2,500')
  await expect(page.getByText('Windkraft estimates a cost that the program does not report.')).toBeVisible()
  await expect(page.getByRole('link', { name: 'Open the session of the review' })).toBeVisible()
  const findings = page.getByTestId('review-finding')
  await expect(findings).toHaveCount(2)
  await expect(findings.first()).toContainText('Failed runs: Timeout')
  await expect(findings.last().getByRole('link', { name: '#2 Use a smaller model' })).toBeVisible()
  expect(await accessibilityFindings(page)).toEqual([])

  await findings.first().getByRole('button', { name: 'Create task' }).click()
  const dialog = page.getByRole('dialog', { name: 'Create task' })
  await expect(dialog.getByLabel('Title')).toHaveValue('Run only the changed tests')
  await expect(dialog).toContainText('Say it in the skill.')
  await dialog.getByRole('button', { name: 'Create task' }).click()
  await expect(dialog.getByLabel('Project')).toHaveAttribute('aria-invalid', 'true')
  await dialog.getByLabel('Project').selectOption({ index: 1 })
  await dialog.getByRole('button', { name: 'Create task' }).click()
  await expect(dialog).toBeHidden()
  await expect(findings.first().getByRole('link', { name: '#3 Run only the changed tests' })).toBeVisible()
  await expect(findings.first().getByRole('button', { name: 'Create task' })).toBeHidden()
})

test.describe('refusals', () => {
  // The mock answers 409, as the server does when another window made the task first.
  test.use({ allowStatuses: [404, 409] })

  test('a refused task of a finding shows the reason of the server', async ({ context, page }) => {
    const other = await context.newPage()
    const open = async (window: typeof page) => {
      await window.goto(`/en-US/usage/reviews/${reviewId}`)
      await window.getByTestId('review-finding').first().getByRole('button', { name: 'Create task' }).click()
      const dialog = window.getByRole('dialog', { name: 'Create task' })
      await dialog.getByLabel('Project').selectOption({ index: 1 })
      return dialog
    }
    const late = await open(page)
    const first = await open(other)
    await first.getByRole('button', { name: 'Create task' }).click()
    await expect(first).toBeHidden()

    await late.getByRole('button', { name: 'Create task' }).click()
    await expect(late.getByRole('alert')).toContainText(
      'This is not possible in the current state. A task was made of this finding already',
    )
  })
})

test('the report shows how long the done tasks waited for a person', async ({ page }) => {
  await page.goto(`/en-US/usage/reviews/${reviewId}`)
  const card = page.getByTestId('review-person-wait')
  await expect(card.getByRole('heading', { name: 'Waiting for answers and approvals' })).toBeVisible()
  await expect(card).toContainText('91 minutes')
  await expect(card).toContainText('90 minutes')
  // A wait below one minute does not show as none.
  await expect(card.getByRole('listitem').last()).toContainText('1 minute')
  await expect(card.getByRole('link', { name: '#2 Use a smaller model' })).toBeVisible()
  await expect(card).toContainText('Done tasks with an unknown wait: 1.')
  await card.getByRole('link', { name: 'Open Hold-ups in Activity' }).click()
  await expect(page).toHaveURL(/\/en-US\/activity\?view=hold-ups$/)
})

test('the card says when no task was done and when no wait is recorded', async ({ page }) => {
  let wait = { seconds: 0 as number | null, done_tasks: 0, unknown_tasks: 0, tasks: [] as unknown[] }
  let keep = true
  await page.route(`**/v1/usage/reviews/${reviewId}`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    if (keep) body.numbers.person_wait = wait
    else delete body.numbers.person_wait
    await route.fulfill({ response, json: body })
  })
  const card = page.getByTestId('review-person-wait')
  await page.goto(`/en-US/usage/reviews/${reviewId}`)
  await expect(card).toContainText('No task was done in this range.')

  wait = { seconds: null, done_tasks: 2, unknown_tasks: 2, tasks: [] }
  await page.reload()
  await expect(card).toContainText('Not recorded')
  await expect(card).not.toContainText('0 minutes')

  // A review from before windkraft counted the wait has no card.
  keep = false
  await page.reload()
  await expect(page.getByTestId('review-totals')).toBeVisible()
  await expect(card).toHaveCount(0)
})

test('the settings switch the weekly review on', async ({ page }) => {
  await page.goto('/en-US/settings?tab=usage')
  const card = page.getByTestId('settings-usage-review')
  const weekly = card.getByRole('switch', { name: 'Review the usage every Monday at 06:00 UTC' })
  await expect(weekly).not.toBeChecked()
  await weekly.click()
  const saved = page.waitForRequest(
    (request) => request.method() === 'PUT' && request.url().endsWith('/v1/settings'),
  )
  await card.getByRole('button', { name: 'Save usage review' }).click()
  // Only the changed setting goes out, so that no other one is overwritten.
  expect(Object.keys((await saved).postDataJSON())).toEqual(['usage_review'])
  await expect(page.getByText('The usage review setting was saved')).toBeVisible()
  await page.reload()
  await expect(weekly).toBeChecked()
})

test('a long title stays inside a phone, in German and dark', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await page.emulateMedia({ colorScheme: 'dark' })
  for (const path of ['', '/usage/reviews', `/usage/reviews/${reviewId}`]) {
    await page.goto(`/de-DE${path}`)
    await expect(page.getByText(/Accounts_unbroken/).first()).toBeVisible()
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow, path).toBe(0)
  }
  expect(await accessibilityFindings(page)).toEqual([])
  await page.goto('/de-DE/settings?tab=usage')
  await expectFormFits(page, 'Verbrauchsprüfung speichern')
})

test('saved notices appear independently of findings', async ({ page }) => {
  await page.route(`**/v1/usage/reviews/${reviewId}`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    body.numbers.summary = mockSummary()
    await route.fulfill({ response, json: body })
  })
  await page.goto(`/en-US/usage/reviews/${reviewId}`)
  await expect(page.getByTestId('usage-attribution')).toContainText('example@market')
})
