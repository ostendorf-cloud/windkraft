// SPDX-License-Identifier: Elastic-2.0

import { apiOrigin, expect, signIn, taskId, test } from './fixtures'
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

test.describe('run events', () => {
  test.use({ liveEvents: true })
  test('the session refreshes the first warning and keeps a completed outcome', async ({
    page,
    context,
    request,
  }) => {
    await signIn(context)
    let timing = 'unavailable'
    let warned = false
    let completed = false
    await page.route(`${apiOrigin}/v1/sessions/${ids.liveSession}`, async (route) => {
      const response = await route.fetch()
      const session = await response.json()
      session.agent_type = 'claude'
      Object.assign(session.runs[1], {
        run_warning_tokens: 50,
        run_stop_tokens: 100,
        token_check: timing,
        warning_tokens_used: warned ? 55 : null,
        warning_reached: warned,
        ...(completed
          ? {
              state: 'succeeded',
              outcome: 'implemented',
              ended_at: '2026-12-17T09:10:00Z',
              stop_reached: true,
              weighted_tokens: 110,
            }
          : {}),
      })
      await route.fulfill({ response, json: session })
    })
    const refresh = async () => {
      await request.post(`${apiOrigin}/__mock/emit/run`)
    }
    await page.goto(`/en-US/sessions/${ids.liveSession}`)
    await expect(page.getByText('Usage is unavailable for this run.')).toBeVisible()
    timing = 'completion'
    await refresh()
    await expect(page.getByText('Windkraft checks tokens after completion.')).toBeVisible()
    timing = 'live'
    warned = true
    await refresh()
    await expect(page.getByText(/Claude Code reports during/)).toBeVisible()
    await expect(page.getByText('Warned at 55 weighted tokens')).toBeVisible()
    completed = true
    await refresh()
    await expect(page.getByText(/Valid results still count/)).toBeVisible()
    await expect(page.getByText(/Outcome: implemented/i)).toBeVisible()
  })
})

test.describe('retry', () => {
  test.use({ allowStatuses: [409] })
  test('the owner can raise the task allowance after a refused retry', async ({ page, context }) => {
    await signIn(context)
    const url = `${apiOrigin}/v1/tasks/${taskId(2)}`
    let limit = 7
    await page.route(url, async (route) => {
      if (route.request().method() === 'PATCH') limit = route.request().postDataJSON().limits.tokens
      const response = await route.fetch()
      const task = await response.json()
      if (task.state === 'needs_attention') {
        task.attention_reason = 'limit_reached'
        task.limits = { tokens: limit, cost_usd: null, runs: null, run_seconds: null }
        task.limits_effective = { tokens: limit, used_tokens: 7 }
      }
      await route.fulfill({ response, json: task })
    })
    await page.route(url + '/retry', async (route) => {
      if (limit > 7) return route.continue()
      await route.fulfill({
        status: 409,
        json: { code: 'invalid_state', detail: 'The task is still over its limit.' },
      })
    })
    await page.goto(`/en-US/tasks/${taskId(2)}`)
    const retry = page.getByRole('button', { name: 'Retry', exact: true })
    const refused = page.waitForResponse(url + '/retry')
    await retry.click()
    expect((await refused).status()).toBe(409)
    await page.getByRole('button', { name: 'Edit the task' }).click()
    const dialog = page.getByRole('dialog', { name: 'Edit task' })
    await dialog.getByLabel('Weighted tokens per task').fill('8')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog).toBeHidden()
    expect(limit).toBe(8)
    await retry.click()
    await expect(retry).toBeHidden()
  })
})
