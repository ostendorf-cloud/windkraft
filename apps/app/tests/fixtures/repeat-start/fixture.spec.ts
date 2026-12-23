// SPDX-License-Identifier: Elastic-2.0

import { test } from '@playwright/test'

test('the one test of the fixture', () => {
  if (process.env.REPEAT_CASE === 'failing-test') throw new Error('listen EADDRINUSE, says a test')
})
