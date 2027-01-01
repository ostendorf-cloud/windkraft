// SPDX-License-Identifier: Elastic-2.0

import { defineConfig, devices } from '@playwright/test'
import { runId } from './e2e/own-server.ts'
import { ports } from './e2e/ports.ts'

// The suite runs the static build against a small mock API. `task check:web-e2e` builds first.
// The ports are free ones, picked once and handed down through the environment (e2e/ports.ts),
// so two runs on one host do not collide. The specs read the origins from the environment.
const { E2E_APP_PORT: appPort, E2E_API_PORT: apiPort } = ports(['E2E_APP_PORT', 'E2E_API_PORT'])
const appOrigin = `http://127.0.0.1:${appPort}`
const apiOrigin = `http://127.0.0.1:${apiPort}`
process.env.E2E_APP_ORIGIN = appOrigin
process.env.E2E_API_URL = apiOrigin
// The servers return the value of the run, and the global setup checks it (e2e/own-server.ts).

export default defineConfig({
  testDir: 'e2e',
  outputDir: 'test-results/' + runId(),
  globalSetup: './e2e/global-setup.ts',
  testMatch: '**/*.spec.ts',
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [['list']],
  use: {
    baseURL: appOrigin,
    trace: 'off',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: [
    {
      command: 'node e2e/mock-api.ts',
      url: `${apiOrigin}/health`,
      env: { E2E_API_PORT: String(apiPort), E2E_APP_ORIGIN: appOrigin },
      reuseExistingServer: false,
    },
    {
      command: 'node e2e/static-server.ts',
      url: `${appOrigin}/config.json`,
      env: { E2E_APP_PORT: String(appPort), E2E_API_URL: apiOrigin },
      reuseExistingServer: false,
    },
  ],
})
