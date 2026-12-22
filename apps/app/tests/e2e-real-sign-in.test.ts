// SPDX-License-Identifier: Elastic-2.0

import { readdirSync, readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

const suite = new URL('../e2e-real/', import.meta.url)

describe('the real browser suite', () => {
  it('signs in only in the tests about the sign-in', () => {
    const calls = Object.fromEntries(
      readdirSync(suite)
        .filter((file) => file.endsWith('.spec.ts'))
        .map((file) => [file, readFileSync(new URL(file, suite), 'utf8').split('signIn(').length - 1])
        .filter(([, count]) => count !== 0),
    )
    expect(
      calls,
      'Tests of e2e-real start signed in: do not call signIn(). The server limits sign-ins per minute, ' +
        'and only the tests about the sign-in itself go through it.',
    ).toEqual({ 'smoke.spec.ts': 2 })
  })
})
