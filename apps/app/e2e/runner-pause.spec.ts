// SPDX-License-Identifier: Elastic-2.0

import type { Page } from '@playwright/test'
import { apiOrigin, expect, signIn, taskId, test } from './fixtures'

test.use({ liveEvents: true })

const name = `build-${'x'.repeat(100)}`

// The mock has no runs that end: the work left is set on the way to the app.
async function withWork(page: Page, work: { runs: number; checks: number }) {
  await page.route(`${apiOrigin}/v1/runners?*`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    Object.assign(body.items[0], { name, live_runs: work.runs, live_checks: work.checks })
    await route.fulfill({ response, json: body })
  })
  await page.route(`${apiOrigin}/v1/tasks/${taskId(2)}`, async (route) => {
    const response = await route.fetch()
    await route.fulfill({ response, json: { ...(await response.json()), waits_for_paused_runner: true } })
  })
}

async function fits(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
}

const cases = [
  {
    locale: 'en-US',
    pause: 'Pause',
    resume: 'Resume',
    paused: 'Runner paused',
    resumed: 'Runner resumed',
    runs: 'Pausing, 2 runs left',
    check: 'Pausing, 1 check left',
    done: 'Paused: the machine can be switched off',
    notice:
      'Waits for a runner that is paused or outside its hours. It continues when the runner is resumed or its hours begin.',
    link: 'Open Runners',
  },
  {
    locale: 'de-DE',
    pause: 'Pausieren',
    resume: 'Fortsetzen',
    paused: 'Runner pausiert',
    resumed: 'Runner fortgesetzt',
    runs: 'Wird pausiert, noch 2 Läufe',
    check: 'Wird pausiert, noch 1 Prüfung',
    done: 'Pausiert: Der Rechner kann ausgeschaltet werden',
    notice:
      'Wartet auf einen Runner, der pausiert oder außerhalb seiner Zeiten ist. Weiter geht es, sobald er fortgesetzt wird oder seine Zeiten beginnen.',
    link: 'Runner öffnen',
  },
]

for (const text of cases) {
  test(`pause a runner, watch the work end and resume it, ${text.locale}`, async ({
    context,
    page,
    request,
  }) => {
    const choose = async (item: string) => {
      await page.getByRole('button', { name: /^(Actions for|Aktionen für) / }).click()
      await page.getByRole('menuitem', { name: item, exact: true }).click()
    }
    await signIn(context)
    const work = { runs: 2, checks: 0 }
    await withWork(page, work)
    await page.setViewportSize({ width: 360, height: 740 })

    await page.goto(`/${text.locale}/runners`)
    await choose(text.pause)
    await expect(page.getByText(text.paused, { exact: true })).toBeVisible()
    const state = page.getByTestId('runner-pause')
    await expect(state).toHaveText(text.runs)
    await fits(page)

    // The text changes without a reload when a run or a task says so.
    Object.assign(work, { runs: 0, checks: 1 })
    await request.post(`${apiOrigin}/__mock/emit/run`)
    await expect(state).toHaveText(text.check)
    Object.assign(work, { checks: 0 })
    await request.post(`${apiOrigin}/__mock/emit/task`)
    await expect(state).toHaveText(text.done)
    await fits(page)

    await choose(text.resume)
    await expect(page.getByText(text.resumed, { exact: true })).toBeVisible()
    await expect(state).toHaveCount(0)

    await page.goto(`/${text.locale}/tasks/${taskId(2)}`)
    const notice = page.getByTestId('task-runner-paused')
    await expect(notice).toContainText(text.notice)
    await fits(page)
    await notice.getByRole('link', { name: text.link }).click()
    await expect(page).toHaveURL(new RegExp(`/${text.locale}/runners$`))
  })
}
