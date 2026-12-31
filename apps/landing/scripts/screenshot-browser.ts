// SPDX-License-Identifier: Elastic-2.0

import { existsSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { chromium } from '@playwright/test'

export function launchScreenshotBrowser(
  env = process.env,
  platform = process.platform,
  hasFontconfig = existsSync('/etc/fonts/fonts.conf'),
) {
  if (platform !== 'linux' || !hasFontconfig) return chromium.launch()

  const config = fileURLToPath(new URL('./screenshot-fonts.conf', import.meta.url))
  return chromium.launch({ env: { ...env, FONTCONFIG_FILE: config } })
}
