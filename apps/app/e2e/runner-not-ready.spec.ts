// SPDX-License-Identifier: Elastic-2.0

import type { Page } from '@playwright/test'
import { apiOrigin, expect, signIn, taskId, test } from './fixtures'

const name = `build-${'x'.repeat(100)}`
const reason = `git fetch failed: ${'y'.repeat(200)}`
const since = '2026-12-17T08:30:00Z'

// The mock data has no runner that is not ready: the answers of the API are changed on the way.
async function notReady(page: Page) {
  await page.route(`${apiOrigin}/v1/runners?*`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    Object.assign(body.items[0], { name, not_ready: { cause: 'login', reason, since } })
    await route.fulfill({ response, json: body })
  })
  await page.route(`${apiOrigin}/v1/tasks/${taskId(2)}`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    body.runners_not_ready = [{ runner_id: body.id, name, cause: 'login', reason, since }]
    await route.fulfill({ response, json: body })
  })
}

async function fits(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
}

const cases = [
  {
    locale: 'en-US',
    state: 'Not ready',
    line: 'Not ready: Git cannot sign in',
    details: 'Show details',
    since: 'Not ready since',
    advice: 'Git cannot sign in.',
    title: `Runner ${name} is not ready`,
    link: 'Open Runners',
  },
  {
    locale: 'de-DE',
    state: 'Nicht bereit',
    line: 'Nicht bereit: Git kann sich nicht anmelden',
    details: 'Details zeigen',
    since: 'Nicht bereit seit',
    advice: 'Git kann sich nicht anmelden.',
    title: `Runner ${name} ist nicht bereit`,
    link: 'Runner öffnen',
  },
]

for (const text of cases) {
  test(`a runner that is not ready and the task that waits for it, ${text.locale}`, async ({
    context,
    page,
  }) => {
    await signIn(context)
    await notReady(page)
    await page.setViewportSize({ width: 360, height: 740 })

    await page.goto(`/${text.locale}/tasks/${taskId(2)}`)
    const notice = page.getByTestId('task-runner-not-ready')
    await expect(notice).toContainText(text.title)
    await expect(notice).toContainText(reason)
    await fits(page)

    await notice.getByRole('link', { name: text.link }).click()
    await expect(page).toHaveURL(new RegExp(`/${text.locale}/runners$`))
    await expect(page.getByTestId('runner-not-ready')).toHaveText(text.line)
    await expect(page.getByTestId('runner-state')).toContainText(text.state)
    await fits(page)

    await page.getByRole('button', { name: /^(Actions for|Aktionen für) / }).click()
    await page.getByRole('menuitem', { name: text.details }).click()
    const state = page.getByTestId('runner-details')
    await expect(state).toContainText(text.since)
    await expect(state).toContainText(reason)
    await expect(state).toContainText(text.advice)
    await fits(page)
  })
}
