import { defineConfig, devices } from '@playwright/test'
import { configured, configuredPort } from './e2e/configured'

// The suite runs the static build. `task check:landing-e2e` builds first. Two servers run it: one
// whose settings file is empty and one whose settings file names addresses, like an image that
// runs with and without the settings of the operator.
const port = 4273

export default defineConfig({
  testDir: 'e2e',
  testMatch: '**/*.spec.ts',
  fullyParallel: true,
  retries: 0,
  reporter: [['list']],
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    trace: 'off',
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
  webServer: [
    {
      command: 'node e2e/static-server.ts',
      url: `http://127.0.0.1:${port}/en-US`,
      reuseExistingServer: false,
      env: { E2E_LANDING_PORT: String(port) },
    },
    {
      command: 'node e2e/static-server.ts',
      url: `http://127.0.0.1:${configuredPort}/en-US`,
      reuseExistingServer: false,
      env: { E2E_LANDING_PORT: String(configuredPort), E2E_SITE_CONFIG: JSON.stringify(configured) },
    },
  ],
})
