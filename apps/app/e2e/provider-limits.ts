// SPDX-License-Identifier: Elastic-2.0

// Accounts of all four products with limits of every pace, put in place of those of the mock API.
import type { Page } from '@playwright/test'

const inHours = (hours: number) => new Date(Date.now() + hours * 3_600_000).toISOString()

/** A week limit with `left` percent whose reset is `resetsIn` hours ahead. */
export const week = (left: number, resetsIn: number) => ({
  window: 'week',
  left_percent: left,
  resets_at: inHours(resetsIn),
  observed_at: inHours(0),
  unavailable: null,
})

/** Half of the week is over and 60 percent are used: used up long before the reset. */
export const red = () => week(40, 84)
/** Five of seven days are over and 73 percent are used: used up a few hours before the reset. */
export const yellow = () => week(27, 48)
/** Little is used: it lasts, without a color. */
export const green = () => week(90, 84)

export function account(provider: string, limits: ReturnType<typeof week>[], reserve = 20) {
  return {
    name: `${provider}-main`,
    family: 'other',
    provider,
    billing: 'subscription',
    reserve_percent: reserve,
    public_projects: true,
    limits,
    usage: { today_tokens: 0, week_tokens: 0 },
    runners: [],
    paused_until: null,
    blocked_by: null,
  }
}

export const fourProducts = () => [
  account('claude', [red()]),
  account('codex', [yellow()]),
  account('antigravity', [green()]),
  account('opencode', [green()]),
]

export async function useAccounts(page: Page, items: ReturnType<typeof account>[]) {
  await page.route(/\/v1\/provider-accounts(\?.*)?$/, async (route) => {
    if (route.request().method() !== 'GET') return route.fallback()
    await route.fulfill({
      json: { items, next_cursor: null },
      headers: {
        'access-control-allow-origin': process.env.E2E_APP_ORIGIN!,
        'access-control-allow-credentials': 'true',
      },
    })
  })
}
