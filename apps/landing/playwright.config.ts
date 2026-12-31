// SPDX-License-Identifier: Elastic-2.0

import { defineConfig, devices } from '@playwright/test'
import { runId } from '../app/e2e/own-server.ts'
import { ports } from '../app/e2e/ports.ts'

// The port is a free one, picked once and handed down through the environment.
const { E2E_LANDING_PORT: port } = ports(['E2E_LANDING_PORT'])

export default defineConfig({
  outputDir: `../../.tmp/landing-e2e-${runId()}`,
  testDir: 'e2e',
  globalSetup: './e2e/global-setup.ts',
  testMatch: '**/*.spec.ts',
  fullyParallel: true,
  retries: 0,
  reporter: [['list']],
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    trace: 'off',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: {
    command: 'node e2e/static-server.ts',
    url: `http://127.0.0.1:${port}/en-US`,
    reuseExistingServer: false,
    env: { E2E_LANDING_PORT: String(port) },
  },
})
