// SPDX-License-Identifier: Elastic-2.0

import assert from 'node:assert/strict'
import { test } from 'node:test'

interface Config {
  ogImage?: { security?: { renderTimeout?: number } }
}

// A busy host needs more than the module's 15 seconds for a picture, and the build fails then.
test('the build gives an OG image two minutes to render', async () => {
  // Nuxt provides this global when it loads the config.
  Object.assign(globalThis, { defineNuxtConfig: (config: Config) => config })
  // Typed as string so that tsc does not follow the import into the config.
  const path: string = '../nuxt.config.ts'
  const config = ((await import(path)) as { default: Config }).default

  assert.equal(config.ogImage?.security?.renderTimeout, 120_000)
})
