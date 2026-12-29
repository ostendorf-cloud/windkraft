// SPDX-License-Identifier: Elastic-2.0

import { apiOrigin, expect, signIn, test } from './fixtures'
import { ids } from './mock-sessions'

for (const provider of ['codex', 'claude']) {
  test(`${provider} explains the token check on a narrow run page`, async ({ page, context }) => {
    await signIn(context)
    await page.setViewportSize({ width: 360, height: 800 })
    await page.emulateMedia({ colorScheme: provider === 'codex' ? 'dark' : 'light' })
    await page.route(`${apiOrigin}/v1/sessions/${ids.liveSession}`, async (route) => {
      const response = await route.fetch()
      const session = await response.json()
      session.agent_type = provider
      Object.assign(session.runs[1], {
        run_warning_tokens: 50,
        run_stop_tokens: 100,
        token_check: provider === 'claude' ? 'live' : 'completion',
        warning_tokens_used: provider === 'claude' ? 55 : null,
        warning_reached: provider === 'claude',
      })
      await route.fulfill({ response, json: session })
    })
    for (const locale of ['en-US', 'de-DE']) {
      await page.goto(`/${locale}/sessions/${ids.liveSession}`)
      const message =
        provider === 'claude'
          ? /55 (weighted tokens|gewichteten Token)/
          : /never stops a running Codex run|stoppt keinen laufenden Codex-Lauf/
      await expect(page.getByText(message)).toBeVisible()
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
    }
  })
}
