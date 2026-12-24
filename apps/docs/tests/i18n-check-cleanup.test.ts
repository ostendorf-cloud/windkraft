// SPDX-License-Identifier: Elastic-2.0

import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { mkdtempSync, readdirSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'

test('the tests of the i18n check leave no temporary folder behind', (t) => {
  const dir = mkdtempSync(join(tmpdir(), 'docs-i18n-cleanup-'))
  t.after(() => rmSync(dir, { recursive: true, force: true }))
  // TMPDIR is for Linux and macOS, TEMP and TMP are for Windows.
  const env: NodeJS.ProcessEnv = { ...process.env, TMPDIR: dir, TEMP: dir, TMP: dir }
  // With this variable the child would report to the test runner around it.
  delete env.NODE_TEST_CONTEXT
  const file = fileURLToPath(new URL('i18n-check.test.ts', import.meta.url))
  const run = spawnSync(process.execPath, [file], { env, encoding: 'utf8' })
  assert.equal(run.status, 0, run.stdout + run.stderr)
  assert.deepEqual(readdirSync(dir), [])
})
