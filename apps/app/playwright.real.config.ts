// SPDX-License-Identifier: Elastic-2.0

import { defineConfig, devices } from '@playwright/test'

// The suite runs the static build against the real server, with PostgreSQL through
// Compose and the real GitHub sign-in through the GitHub stand-in (see
// e2e-real/stack.ts). The mock suite of playwright.config.ts stays for edge cases.
// The ports differ from `task dev` and from the mock suite: app 4174, API 18080.
// `task check:web-e2e-real` builds the app, the server and the stand-in first.
export default defineConfig({
  testDir: 'e2e-real',
  testMatch: '**/*.spec.ts',
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [['list']],
  use: {
    baseURL: 'http://localhost:4174',
    trace: 'off',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: [
    {
      command: 'node e2e-real/stack.ts',
      url: 'http://127.0.0.1:18080/readyz',
      timeout: 120_000,
      reuseExistingServer: false,
      // The stack removes its Compose project when it gets SIGTERM.
      gracefulShutdown: { signal: 'SIGTERM', timeout: 60_000 },
    },
    {
      command: 'node e2e/static-server.ts',
      url: 'http://127.0.0.1:4174/config.json',
      env: { E2E_APP_PORT: '4174', E2E_API_URL: 'http://localhost:18080' },
      reuseExistingServer: false,
    },
  ],
})
