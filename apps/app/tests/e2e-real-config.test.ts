// SPDX-License-Identifier: Elastic-2.0

import { afterEach, beforeEach, expect, it, vi } from 'vitest'

beforeEach(() => {
  for (const name of ['E2E_APP_PORT', 'E2E_API_PORT', 'E2E_METRICS_PORT', 'E2E_STUB_PORT'])
    vi.stubEnv(name, '1')
  vi.stubEnv('E2E_API_URL', '')
  vi.stubEnv('E2E_RUN_ID', '')
})

afterEach(() => {
  vi.unstubAllEnvs()
})

it('shows the stdout of the stack, where the server writes its log', async () => {
  const { default: config } = await import('../playwright.real.config')
  const stack = [config.webServer ?? []].flat().find((server) => server.command.includes('e2e-real/stack.ts'))
  expect(stack?.stdout).toBe('pipe')
})
