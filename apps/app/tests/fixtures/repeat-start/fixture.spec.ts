// SPDX-License-Identifier: Elastic-2.0

import { test } from '@playwright/test'

test('the one test of the fixture', async () => {
  if (process.env.REPEAT_CASE === 'slow-test') {
    console.log('the test is running')
    await new Promise((resolve) => setTimeout(resolve, 60_000))
  }
  if (process.env.REPEAT_CASE === 'failing-test') throw new Error('listen EADDRINUSE, says a test')
})
