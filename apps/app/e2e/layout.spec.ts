// SPDX-License-Identifier: Elastic-2.0
import { checkLayout, checkLayoutCoverage } from '@ostendorf-cloud/ui/scripts/layout.mjs'
import { settingsInventory } from '../app/utils/settings-tabs.ts'
import { apiOrigin, expect, signIn, taskId, test } from './fixtures'
import { decisionId } from './mock-decisions'
import { reviewId } from './mock-reviews'

const workflow = '0192f0a0-0000-7000-8000-000000000020'
const session = '0192f0a0-0000-7000-8000-000000000600'
const routes = {
  'index.vue': '/en-US',
  'account.vue': '/en-US/account',
  'activity/index.vue': '/en-US/activity',
  'activity/tasks.vue': '/en-US/activity/tasks',
  'board.vue': '/en-US/board',
  'chat.vue': '/en-US/chat',
  'decisions/index.vue': '/en-US/decisions',
  'decisions/[id].vue': '/en-US/decisions/' + decisionId(1),
  'hosts.vue': '/en-US/hosts',
  'inbox.vue': '/en-US/inbox',
  'incoming.vue': '/en-US/incoming',
  'initiatives/index.vue': '/en-US/initiatives',
  'initiatives/[id].vue': '/en-US/initiatives/' + taskId(1),
  'login.vue': '/en-US/login',
  'orchestrator.vue': '/en-US/orchestrator',
  'projects.vue': '/en-US/projects',
  'providers.vue': '/en-US/providers',
  'releases.vue': '/en-US/releases',
  'runners.vue': '/en-US/runners',
  'sessions/index.vue': '/en-US/sessions',
  'sessions/[id].vue': '/en-US/sessions/' + session,
  'settings.vue': '/en-US/settings',
  'tasks/index.vue': '/en-US/tasks',
  'tasks/[id].vue': '/en-US/tasks/' + taskId(1),
  'usage/index.vue': '/en-US/usage',
  'usage/reviews/index.vue': '/en-US/usage/reviews',
  'usage/reviews/[id].vue': '/en-US/usage/reviews/' + reviewId,
  'workflows/index.vue': '/en-US/workflows',
  'workflows/[id]/index.vue': '/en-US/workflows/' + workflow,
  'workflows/[id]/edit.vue': '/en-US/workflows/' + workflow + '/edit',
  'workflows/[id]/compare.vue': '/en-US/workflows/' + workflow + '/compare',
}
const tabs = Object.keys(settingsInventory) as (keyof typeof settingsInventory)[]
const urls = Object.values(routes)
  .filter((url) => url !== routes['settings.vue'])
  .map((url) => (url.endsWith('activity/tasks') ? url + '?metric=returned' : url))
urls.push(...tabs.map((tab) => '/en-US/settings?tab=' + tab))

test('layout inventory covers each page and tab', () => {
  checkLayoutCoverage('app/pages', urls, { routes })
  expect(() => checkLayoutCoverage('app/pages', urls.slice(1), { routes })).toThrow(/index.vue/)
  expect(urls.filter((url) => url.includes('?tab=')).map((url) => url.split('=')[1])).toEqual(tabs)
})
test.use({ allowStatuses: [401, 404] })
for (const address of urls) {
  test('layout ' + address, async ({ page, context, request }, info) => {
    if (address !== routes['login.vue']) await signIn(context)
    let url = address
    if (address.endsWith('/compare')) {
      await page.goto(routes['workflows/[id]/index.vue'])
      await page.getByRole('button', { name: 'Customize' }).click()
      await expect(page.getByRole('heading', { name: 'Edit Default (own)', level: 1 })).toBeVisible()
      url = new URL(page.url()).pathname.replace(/edit$/, 'compare')
    }
    const seed = address.startsWith('/en-US/decisions')
      ? 'decisions'
      : address.endsWith('/orchestrator')
        ? 'orchestrator'
        : address.endsWith('/releases')
          ? 'releases'
          : address.endsWith('/projects')
            ? 'project-first'
            : undefined
    if (seed) expect((await request.post(apiOrigin + '/__mock/' + seed)).ok()).toBe(true)
    const expected = url.replace('/initiatives/', '/tasks/').replace(/\/initiatives$/, '/chat')
    const ready = async (theme: string) => {
      await expect(page).toHaveURL(expected)
      await expect(page.locator('main h1')).toBeVisible()
      if (address.startsWith('/en-US/decisions')) await expect(page.getByRole('main')).toContainText('0001')
      await expect
        .poll(() => page.locator('html').evaluate((el) => el.classList.contains('dark')))
        .toBe(theme === 'dark')
      if (url.includes('?tab=')) {
        const tab = url.split('=')[1] as keyof typeof settingsInventory
        await expect(page.locator('[data-layout-settings-tabs] [aria-current=page]')).toHaveAttribute(
          'href',
          url,
        )
        for (const id of settingsInventory[tab]) await expect(page.locator('#' + id)).toBeVisible()
      }
      await expect(
        page.locator('main [aria-busy=true]:visible, main [data-slot=skeleton]:visible'),
      ).toHaveCount(0)
      await page.evaluate(() => document.fonts.ready.then(() => {}))
    }
    try {
      await checkLayout(page, [url], (_, __, theme) => ready(theme))
    } catch (error) {
      const seen = new Set<string>()
      for (const [, width, theme] of String(error).matchAll(/ (\d+)px (dark|light) /g)) {
        const name = 'layout-' + address.replace(/[^a-z0-9]+/gi, '-') + '-' + width + '-' + theme + '.png'
        if (seen.has(name)) continue
        seen.add(name)
        await page.emulateMedia({ colorScheme: theme as 'light' | 'dark' })
        await page.setViewportSize({ width: Number(width), height: 900 })
        await ready(theme!)
        const path = info.outputPath(name)
        await page.screenshot({ path, fullPage: true, animations: 'disabled' })
        await info.attach(name, { path, contentType: 'image/png' })
      }
      throw error
    }
  })
}
