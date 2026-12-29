// SPDX-License-Identifier: Elastic-2.0

import { readFileSync, realpathSync } from 'node:fs'
import { createRequire } from 'node:module'
import { fileURLToPath } from 'node:url'

// Only literal text can be copied byte for byte. An escape would change the text in the browser.
export function styleOf(source: string): string {
  const match = /createTextNode\('(\[data-vaul-drawer\]\{[^'\\]*\})'\)/.exec(source)
  if (!match) throw new Error('Unexpected vaul-vue style. Update or remove build/drawer-style.ts.')
  return match[1]
}

// Resolve from duxt, which owns the dependency, then read the browser entry beside the CommonJS one.
export function drawerStyle(): string {
  const layer = realpathSync(
    fileURLToPath(new URL('../node_modules/@kirchdev/duxt/package.json', import.meta.url)),
  )
  const entry = createRequire(layer)
    .resolve('vaul-vue')
    .replace(/index\.umd\.cjs$/, 'index.js')
  return styleOf(readFileSync(entry, 'utf8'))
}
