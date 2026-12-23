// SPDX-License-Identifier: Elastic-2.0

import { expect, signIn, test } from './fixtures'

test('the event stream stays closed unless a test asks for it', async ({ context, page }) => {
  await signIn(context)
  const asked = page.waitForRequest('**/v1/events')
  await page.goto('/en-US/tasks')
  const request = await asked
  // The mock answers the stream at once, so only a held request is still open after a second.
  const answer = await Promise.race([request.response(), page.waitForTimeout(1000).then(() => 'none')])
  expect(answer).toBe('none')
})

test.describe('route handlers at the end of a test', () => {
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
})
