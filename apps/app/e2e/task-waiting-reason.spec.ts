// SPDX-License-Identifier: Elastic-2.0

import type { Page } from '@playwright/test'
import { apiOrigin, expect, signIn, taskId, test } from './fixtures'

const name = `build-${'x'.repeat(100)}`

// The mock data has no task that waits for a slot: the answer of the API is changed on the way.
async function waiting(page: Page, change: Record<string, unknown>) {
  await page.route(`${apiOrigin}/v1/tasks/${taskId(1)}`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    Object.assign(body, {
      state: 'active',
      step_key: 'implement',
      step_status: 'waiting',
      current_run_id: null,
      attention_reason: null,
      attention_detail: undefined,
      runner_id: taskId(2),
      runner_name: name,
      waiting_reason: 'no_slot',
      ...change,
    })
    await route.fulfill({ response, json: body })
  })
}

// Accounts that take no run are a cause of their own, and the mock data has some.
async function accountsReady(page: Page) {
  await page.route(`${apiOrigin}/v1/provider-accounts`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    for (const account of body.items) account.blocked_by = null
    await route.fulfill({ response, json: body })
  })
}

async function fits(page: Page) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
}

const unbound = { runner_id: null, runner_name: undefined }
const locales = [
  {
    locale: 'en-US',
    texts: {
      bound: `Waits for a free slot on ${name}. The task moves when another runner that may take it has a free slot.`,
      unpushed: `Waits for a free slot on ${name}. The task stays there, because its last run may have left work that is not pushed.`,
      unbound: 'Waits for a free slot.',
      other: `Waits on ${name}: paused after a usage limit.`,
      otherUnbound: 'Waits: no runner could take the run.',
      unknown: 'Waits: a_future_reason.',
    },
  },
  {
    locale: 'de-DE',
    texts: {
      bound: `Wartet auf einen freien Slot auf ${name}. Die Aufgabe wechselt, sobald ein anderer Runner, der sie übernehmen darf, einen Slot frei hat.`,
      unpushed: `Wartet auf einen freien Slot auf ${name}. Die Aufgabe bleibt dort, weil bei ihrem letzten Lauf Arbeit liegen geblieben sein kann, die nicht gepusht ist.`,
      unbound: 'Wartet auf einen freien Slot.',
      other: `Wartet auf ${name}: pausiert nach einem Nutzungslimit.`,
      otherUnbound: 'Wartet: kein Runner konnte den Lauf übernehmen.',
      unknown: 'Wartet: a_future_reason.',
    },
  },
]
const variants = {
  bound: {},
  unpushed: { waits_with_unpushed_work: true },
  unbound,
  other: { waiting_reason: 'limit_pause' },
  otherUnbound: { ...unbound, waiting_reason: 'no_runner' },
  unknown: { ...unbound, waiting_reason: 'a_future_reason' },
}
// Another notice of the page says why the task waits.
const notices = {
  'a paused runner': { waits_for_paused_runner: true },
  'a runner that keeps the task': { kept_on_runner_reason: 'Refused by the runner.' },
  'a runner that is not ready': {
    runners_not_ready: [
      { runner_id: taskId(2), name, cause: 'login', reason: 'r', since: '2026-12-17T08:30:00Z' },
    ],
  },
  'a dependency': { waiting_reason: 'dependency' },
  'a reason that is not recorded yet': { waiting_reason: null },
}

for (const { locale, texts } of locales) {
  for (const [variant, change] of Object.entries(variants)) {
    test(`why a task waits, ${locale}, ${variant}`, async ({ context, page }) => {
      await signIn(context)
      await waiting(page, change)
      await page.setViewportSize({ width: 360, height: 740 })

      await page.goto(`/${locale}/tasks/${taskId(1)}`)
      await expect(page.getByTestId('task-waiting-reason')).toHaveText(texts[variant as keyof typeof texts])
      await fits(page)
    })
  }
}

for (const [notice, change] of Object.entries(notices)) {
  test(`no line about waiting, and no "nothing", beside ${notice}`, async ({ context, page }) => {
    await signIn(context)
    await waiting(page, change)
    await accountsReady(page)

    await page.goto(`/en-US/tasks/${taskId(1)}`)
    await expect(page.getByRole('heading', { name: 'Add cursor pagination' })).toBeVisible()
    await expect(page.getByTestId('task-facts')).toBeVisible()
    await expect(page.getByTestId('task-waiting-reason')).toHaveCount(0)
    await expect(page.getByTestId('task-waits')).toHaveCount(0)
  })
}

test('a task that does not wait says so', async ({ context, page }) => {
  await signIn(context)
  await waiting(page, { step_status: 'running', waiting_reason: null })

  await page.goto(`/en-US/tasks/${taskId(1)}`)
  await expect(page.getByTestId('task-waits')).toHaveText('nothing')
})
