// SPDX-License-Identifier: Elastic-2.0

// The smallest suite that shows how Playwright reports a failed start, for
// tests/e2e-repeat-start.test.ts: a port from e2e/ports.ts, one server and one test without a
// browser. The global setup checks the server as the browser suites do.
import { defineConfig } from '@playwright/test'
import { runId } from '../../../e2e/own-server.ts'
import { ports } from '../../../e2e/ports.ts'

const { E2E_REPEAT_PORT: port } = ports(['E2E_REPEAT_PORT'])
runId()

export default defineConfig({
  testDir: '.',
  testMatch: 'fixture.spec.ts',
  globalSetup: './global-setup.ts',
  workers: 1,
  retries: 0,
  reporter: [['list']],
  webServer: {
    command: 'node server.ts',
    url: `http://127.0.0.1:${port}`,
    reuseExistingServer: false,
    // As the stack of the real suite: it cleans up when it gets SIGTERM.
    gracefulShutdown: { signal: 'SIGTERM', timeout: 10_000 },
  },
})
