// SPDX-License-Identifier: Elastic-2.0

import { expect, signIn, test } from './fixtures'

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

let finished = false

// Checked here and not in the test: the `page` fixture ends after the body of the test, and
// `afterAll` runs after it. So the result does not depend on a second test or on the order.
test.afterAll(() => {
  expect(finished).toBe(true)
})

test('a test waits for the route handlers that still run at its end', async ({ page }) => {
  let start = () => {}
  const started = new Promise<void>((resolve) => (start = resolve))
  await page.route(/\/v1\/runs\/endings/, async (route) => {
    const response = await route.fetch()
    start()
    await new Promise((resolve) => setTimeout(resolve, 500))
    await response.text()
    await route.fulfill({ response })
    finished = true
  })
  await page.goto('/en-US/activity')
  await started
})
