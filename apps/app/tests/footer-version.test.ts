// SPDX-License-Identifier: Elastic-2.0

import { expect, it } from 'vitest'
import { footerVersion } from '../../footer-version'

it.each([
  ['1.2.3', 'release'],
  ['v1.2.3', 'release'],
  ['1.2.3-rc.1', 'release'],
  ['0.7.2-main.42.g45f9680', 'build'],
  ['dev', 'build'],
  ['custom-42', 'build'],
])('classifies %s for the shared footer component', (value, kind) => {
  expect(footerVersion(` ${value} `, (v) => `Version ${v}`)).toEqual({
    value,
    kind,
    label: `Version ${value}`,
  })
})

it.each([undefined, '', '  '])('omits a missing version (%s)', (value) => {
  expect(footerVersion(value, String)).toBeUndefined()
})
