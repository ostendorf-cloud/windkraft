// SPDX-License-Identifier: Elastic-2.0

import assert from 'node:assert/strict'
import { test } from 'node:test'
import { drawerStyle, styleOf } from '../build/drawer-style.ts'

test('keeps the exact drawer style for the content security policy hash', () => {
  const css = '[data-vaul-drawer]{color:red}  @media (x){a>b{content:""}}'
  assert.equal(styleOf(`a.appendChild(document.createTextNode('${css}'))`), css)
})

test('fails the build for missing, unrelated or escaped text', () => {
  for (const source of [
    'export default {}',
    "createTextNode('')",
    "createTextNode('other')",
    String.raw`createTextNode('[data-vaul-drawer]{content:"\\n"}')`,
  ]) {
    assert.throws(() => styleOf(source), /Unexpected vaul-vue style/)
  }
})

test('reads the drawer style from the package installed by duxt', () => {
  assert.match(drawerStyle(), /^\[data-vaul-drawer\]\{touch-action:none;.*\}$/)
})
