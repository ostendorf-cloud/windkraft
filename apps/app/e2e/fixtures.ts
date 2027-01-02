// SPDX-License-Identifier: Elastic-2.0

import AxeBuilder from '@axe-core/playwright'
import { expect, test as base, type BrowserContext, type Locator, type Page } from '@playwright/test'

// The config of the suite sets E2E_API_URL to the free port it picked.
export const apiOrigin = process.env.E2E_API_URL!

/** The ID of task number `n` in the mock API. */
export const taskId = (n: number) => `0192f0a0-0000-7000-8000-${String(100 + n).padStart(12, '0')}`

export function signIn(context: BrowserContext) {
  return context.addCookies([{ name: 'mock_session', value: '1', url: apiOrigin }])
}

/** The fields of the settings that `save` sends. */
export async function sentSettings(page: Page, save: () => Promise<void>): Promise<string[]> {
  const sent = page.waitForRequest(
    (request) => request.method() === 'PUT' && request.url().endsWith('/v1/settings'),
  )
  await save()
  return Object.keys((await sent).postDataJSON())
}

/**
 * Neither the form with the control `label` nor the page scrolls sideways. The card can hide an
 * overflow of the form from the page, so both are measured.
 */
export async function expectFormFits(page: Page, label: string, role: 'button' | 'switch' = 'button') {
  const control = page.getByRole(role, { name: label, exact: true })
  await expect(control).toBeVisible()
  const overflow = await control.evaluate((element) =>
    [element.closest('form')!, document.documentElement].map((box) => box.scrollWidth - box.clientWidth),
  )
  expect(overflow).toEqual([0, 0])
}

/**
 * What axe finds on the page, or in the element `include`, one `<rule>: <targets>` for each violation.
 *
 * Transitions and animations are turned off first: an element that fades has colors in between that fail
 * the contrast. The style stays until the next page load, so it also covers a toast that appears during the
 * scan.
 */
export async function accessibilityFindings(
  page: Page,
  include?: string,
  rules?: string[],
): Promise<string[]> {
  await page.addStyleTag({
    content: '*, *::before, *::after { transition: none !important; animation: none !important }',
  })
  const scan = new AxeBuilder({ page })
  if (include) scan.include(include)
  if (rules) scan.withRules(rules)
  const { violations } = await scan.analyze()
  return violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`)
}

/** Opens "Actions for …" in a row or a card and picks an item. The items are outside the row in the page. */
export async function chooseFromMenu(row: Locator, item: string | RegExp) {
  await row.getByRole('button', { name: /^(Actions for|Aktionen für) / }).click()
  await row.page().getByRole('menuitem', { name: item, exact: true }).click()
}

interface Options {
  /** HTTP statuses that a test provokes on purpose. The browser logs them as console errors. */
  allowStatuses: number[]
  /** The start of a console error that a test provokes on purpose, such as the one of Nuxt for an unknown page. */
  allowMessages: string[]
  /**
   * Whether the event stream of the app opens. The app reads everything again when it does, which can
   * overtake a test that changed the mock, so only a test about events opens it.
   */
  liveEvents: boolean
}

// Every test starts from the same data, and fails on a console error or an error of the page.
export const test = base.extend<Options>({
  allowStatuses: [[], { option: true }],
  allowMessages: [[], { option: true }],
  liveEvents: [false, { option: true }],
  page: async ({ context, page, request, allowStatuses, allowMessages, liveEvents }, use) => {
    await request.post(`${apiOrigin}/__mock/reset`)
    // Never answered: the stream stays "connecting", so it neither opens nor fails.
    if (!liveEvents) await context.route('**/v1/events', () => {})
    const problems: string[] = []
    page.on('console', (message) => {
      if (message.type() !== 'error') return
      if (allowMessages.some((start) => message.text().startsWith(start))) return
      // A refused websocket upgrade is logged with the code of the answer.
      if (
        allowStatuses.some(
          (status) =>
            message.text().includes(`status of ${status}`) ||
            message.text().includes(`response code: ${status}`),
        )
      )
        return
      problems.push(message.text())
    })
    page.on('pageerror', (error) => problems.push(error.message))
    await use(page)
    // A request can still be in a route handler here. Its error would hit another test or get
    // lost, so the test waits for it. A handler that never answers must therefore be on the
    // `context`: this wait leaves those routes alone.
    await page.unrouteAll({ behavior: 'wait' })
    expect(problems).toEqual([])
  },
})

export { expect }
