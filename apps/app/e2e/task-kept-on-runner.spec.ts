// SPDX-License-Identifier: Elastic-2.0

import type { Page } from '@playwright/test'
import { apiOrigin, expect, signIn, taskId, test } from './fixtures'

const name = `build-${'x'.repeat(100)}`
const reason = `Refused by the runner: ${'y'.repeat(200)}`

// The mock data has no task that is kept on a runner: the answer of the API is changed on the way.
async function kept(page: Page, alsoNotReady: boolean) {
  await page.route(`${apiOrigin}/v1/tasks/${taskId(2)}`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    Object.assign(body, {
      runner_name: name,
      kept_on_runner_reason: reason,
      actions: ['rebind', 'defer', 'cancel'],
      runners_not_ready: alsoNotReady
        ? [{ runner_id: body.id, name, cause: 'login', reason, since: '2026-12-17T08:30:00Z' }]
        : [],
    })
    await route.fulfill({ response, json: body })
  })
}

async function fits(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
}

const cases = [
  {
    locale: 'en-US',
    text: `${name} did not start the last run and gives its agents no read access. The task does not move by itself to a runner with read access. You can move it to another runner.`,
    move: 'Move to another runner',
  },
  {
    locale: 'de-DE',
    text: `${name} hat den letzten Lauf nicht gestartet und gibt seinen Agenten keinen Lesezugriff. Von selbst wechselt die Aufgabe nicht zu einem Runner mit Lesezugriff. Du kannst sie aber auf einen anderen Runner verschieben.`,
    move: 'Zu einem anderen Runner verschieben',
  },
]

for (const text of cases) {
  for (const alsoNotReady of [false, true]) {
    test(`a task kept on its runner, ${text.locale}, also not ready: ${alsoNotReady}`, async ({
      context,
      page,
    }) => {
      await signIn(context)
      await kept(page, alsoNotReady)
      await page.setViewportSize({ width: 360, height: 740 })

      await page.goto(`/${text.locale}/tasks/${taskId(2)}`)
      const notice = page.getByTestId('task-kept-on-runner')
      await expect(notice).toContainText(text.text)
      // The reason shows once, in the alert of the runner that is not ready when there is one.
      await expect(page.getByText(reason)).toHaveCount(1)
      await expect(notice.getByText(reason)).toHaveCount(alsoNotReady ? 0 : 1)
      await expect(page.getByRole('button', { name: text.move })).toBeVisible()
      await fits(page)
    })
  }
}
