// SPDX-License-Identifier: Elastic-2.0

import { defineConfig, devices } from '@playwright/test'

// The suite runs the static build against a small mock API. `task check:web-e2e` builds first.
export default defineConfig({
  testDir: 'e2e',
  testMatch: '**/*.spec.ts',
  fullyParallel: false,
  workers: 1,
  retries: 0,
  reporter: [['list']],
  use: {
    baseURL: 'http://127.0.0.1:4173',
    trace: 'off',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: [
    { command: 'node e2e/mock-api.ts', url: 'http://127.0.0.1:8787/health', reuseExistingServer: false },
    {
      command: 'node e2e/static-server.ts',
      url: 'http://127.0.0.1:4173/config.json',
      reuseExistingServer: false,
    },
  ],
})
