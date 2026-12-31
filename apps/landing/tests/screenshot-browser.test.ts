// SPDX-License-Identifier: Elastic-2.0

import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { chromium } from '@playwright/test'
import { expect, it, vi } from 'vitest'
import { launchScreenshotBrowser } from '../scripts/screenshot-browser'

vi.mock('@playwright/test', () => ({ chromium: { launch: vi.fn() } }))

it('overrides RGB smoothing only for the screenshot browser', async () => {
  const env = { FONTCONFIG_FILE: '/tmp/rgb.conf', LANG: 'de_DE.UTF-8' }
  const config = fileURLToPath(new URL('../scripts/screenshot-fonts.conf', import.meta.url))

  await launchScreenshotBrowser(env, 'linux', true)

  expect(chromium.launch).toHaveBeenLastCalledWith({ env: { FONTCONFIG_FILE: config, LANG: env.LANG } })
  expect(env.FONTCONFIG_FILE).toBe('/tmp/rgb.conf')
  const rules = readFileSync(config, 'utf8').replace(/\s+/g, ' ')
  expect(rules).toContain(
    '<include>/etc/fonts/fonts.conf</include> <match target="font"> <edit name="rgba" mode="assign"> <const>none</const>',
  )
})

it('uses the default launch without Linux fontconfig', async () => {
  await launchScreenshotBrowser({}, 'darwin', true)
  expect(chromium.launch).toHaveBeenLastCalledWith()
  await launchScreenshotBrowser({}, 'linux', false)
  expect(chromium.launch).toHaveBeenLastCalledWith()
})
