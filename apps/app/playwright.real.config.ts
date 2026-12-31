// SPDX-License-Identifier: Elastic-2.0

import { defineConfig, devices } from '@playwright/test'
import { runId } from './e2e/own-server.ts'
import { ports } from './e2e/ports.ts'

// The suite runs the static build against the real server, with a PostgreSQL of its
// own (Compose, or a private server without a container engine) and the real GitHub
// sign-in through the GitHub stand-in (see e2e-real/stack.ts). The mock suite of playwright.config.ts stays for edge cases.
// The ports are free ones, picked once and handed down through the environment (e2e/ports.ts):
// app, API, metrics and GitHub stand-in. The stack and the specs read them from there.
// `task check:web-e2e-real` builds the app, the server and the stand-in first.
const { E2E_APP_PORT: appPort, E2E_API_PORT: apiPort } = ports([
  'E2E_APP_PORT',
  'E2E_API_PORT',
  'E2E_METRICS_PORT',
  'E2E_STUB_PORT',
])
process.env.E2E_API_URL = `http://localhost:${apiPort}`
// The servers return the value of the run, and the global setup checks it (e2e/own-server.ts).

export default defineConfig({
  testDir: 'e2e-real',
  outputDir: 'test-results/' + runId(),
  globalSetup: './e2e-real/global-setup.ts',
  testMatch: '**/*.spec.ts',
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [['list']],
  use: {
    baseURL: `http://localhost:${appPort}`,
    trace: 'off',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: [
    {
      command: 'node e2e-real/stack.ts',
      url: `http://127.0.0.1:${apiPort}/readyz`,
      timeout: 120_000,
      reuseExistingServer: false,
      // The server writes its log to stdout, which Playwright drops by default.
      stdout: 'pipe',
      // The stack removes its PostgreSQL when it gets SIGTERM.
      gracefulShutdown: { signal: 'SIGTERM', timeout: 60_000 },
    },
    {
      command: 'node e2e/static-server.ts',
      url: `http://127.0.0.1:${appPort}/config.json`,
      env: { E2E_APP_PORT: String(appPort), E2E_API_URL: `http://localhost:${apiPort}` },
      reuseExistingServer: false,
    },
  ],
})
