// SPDX-License-Identifier: Elastic-2.0

import { defineConfig, devices } from '@playwright/test'
import { runId } from '../app/e2e/own-server.ts'
import { ports } from '../app/e2e/ports.ts'

for (const name of Object.keys(process.env)) {
  if (/^(WINDKRAFT|GIT)_/.test(name)) Reflect.deleteProperty(process.env, name)
}

const { E2E_DOCS_PORT: port } = ports(['E2E_DOCS_PORT'])

export default defineConfig({
  outputDir: `../../.tmp/docs-e2e-${runId()}`,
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
    command: `node ../landing/e2e/static-server.ts .output/public ${port}`,
    url: `http://127.0.0.1:${port}/`,
    reuseExistingServer: false,
  },
})
