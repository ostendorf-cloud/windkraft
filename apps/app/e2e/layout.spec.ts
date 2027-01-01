// SPDX-License-Identifier: Elastic-2.0
import type { Page } from '@playwright/test'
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
const markers: Record<Exclude<keyof typeof routes, 'settings.vue'>, string> = {
  'index.vue': 'Plan the export',
  'account.vue': 'octocat',
  'activity/index.vue': 'Slots now: 4',
  'activity/tasks.vue': 'Counted 2 times',
  'board.vue': 'Choose the pagination',
  'chat.vue': 'They disagree on the default.',
  'decisions/index.vue': 'Sign every commit',
  'decisions/[id].vue': 'Why record 1 exists.',
  'hosts.vue': 'vm-new',
  'inbox.vue': 'Choose the pagination',
  'incoming.vue': 'Crash on login',
  'initiatives/index.vue': 'They disagree on the default.',
  'initiatives/[id].vue': 'Add cursor pagination',
  'login.vue': 'GitHub',
  'orchestrator.vue': 'runs: 20',
  'projects.vue': 'shop-api',
  'providers.vue': 'personal',
  'releases.vue': '0.10.0',
  'runners.vue': 'workstation',
  'sessions/index.vue': 'Fix login redirect',
  'sessions/[id].vue': 'Add cursor pagination',
  'tasks/index.vue': 'Add cursor pagination',
  'tasks/[id].vue': 'Add cursor pagination',
  'usage/index.vue': '65,400',
  'usage/reviews/index.vue': '2 wastes named',
  'usage/reviews/[id].vue': '480,000',
  'workflows/index.vue': 'Default',
  'workflows/[id]/index.vue': 'Revision 1',
  'workflows/[id]/edit.vue': 'Implement',
  'workflows/[id]/compare.vue': 'Build it with tests.',
}

function content(page: Page, file: keyof typeof markers) {
  if (file === 'providers.vue') return page.getByTestId('provider-account-' + markers[file])
  const root =
    file === 'workflows/[id]/compare.vue' ? page.locator('main li[data-kind=added]') : page.getByRole('main')
  return root.getByText(markers[file]).first()
}

test('an empty project list does not satisfy the layout check', async ({ context, page, request }) => {
  await signIn(context)
  expect((await request.post(apiOrigin + '/__mock/empty')).ok()).toBe(true)
  await page.goto(routes['projects.vue'])
  await expect(page.getByTestId('page-frame')).toHaveAttribute('aria-busy', 'false')
  await expect(content(page, 'projects.vue').waitFor({ state: 'visible', timeout: 500 })).rejects.toThrow(
    /Timeout/,
  )
})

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

for (const address of urls) {
  test.describe(address, () => {
    if (address === routes['login.vue']) test.use({ allowStatuses: [401] })
    if (address.endsWith('?tab=general')) test.use({ allowStatuses: [404] })
    test('layout ' + address, async ({ page, context, request }, info) => {
      if (address !== routes['login.vue']) await signIn(context)
      if (address.endsWith('/chat') || address.endsWith('/initiatives')) {
        expect((await request.post(apiOrigin + '/__mock/chat?discuss=done')).ok()).toBe(true)
      }
      if (address.endsWith('?tab=orchestrator')) {
        const result = await page.request.patch(apiOrigin + '/v1/orchestrator', {
          data: {
            mode: 'built-in',
            sort_run: { provider: 'claude', model: 'haiku' },
            decide_run: { provider: 'claude', model: 'sonnet' },
          },
        })
        expect(result.ok()).toBe(true)
      }
      if (address.endsWith('?tab=usage')) {
        const result = await page.request.put(apiOrigin + '/v1/budgets', {
          data: [{ account: 'team', monthly_usd: 50, daily_usd: 5 }],
        })
        expect(result.ok()).toBe(true)
      }
      if (address.endsWith('?tab=connections')) {
        const result = await page.request.post(apiOrigin + '/v1/sources', {
          data: { kind: 'github', name: 'Shop issues', repository: 'example/shop-api' },
        })
        expect(result.ok()).toBe(true)
      }
      let url = address
      if (address.endsWith('/compare') || address.endsWith('/edit')) {
        await page.goto(routes['workflows/[id]/index.vue'])
        await page.getByRole('button', { name: 'Customize' }).click()
        await expect(page.getByRole('heading', { name: 'Edit Default (own)', level: 1 })).toBeVisible()
        url = new URL(page.url()).pathname
        if (address.endsWith('/compare')) {
          const step = page.getByRole('group', { name: 'Step 3: Implement' })
          await step.getByRole('button', { expanded: false }).click()
          await step.getByLabel('Instruction').fill('Build it with tests.')
          await page.getByRole('button', { name: 'Save workflow' }).click()
          await expect(page.getByText('Saved as revision 2')).toBeVisible()
          url = url.replace(/edit$/, 'compare')
        }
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
      const expected = url
        .replace('/initiatives/', '/tasks/')
        .replace(/\/initiatives$/, '/chat')
        .replace(/\/board$/, '/tasks?view=board')
        .replace(/\/hosts$/, '/runners?tab=hosts')
      const ready = async (theme: string) => {
        await expect(page).toHaveURL(expected)
        await expect(page.locator('main h1')).toBeVisible()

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
          switch (tab) {
            case 'general':
              await expect(page.locator('#away-until')).toBeVisible()
              break
            case 'work':
              await expect(page.getByLabel('Runs')).toBeVisible()
              break
            case 'usage':
              await expect(page.locator('#budgets input').first()).toHaveValue('team')
              break
            case 'connections':
              await expect(page.locator('#sources')).toContainText('example/shop-api')
              break
            case 'orchestrator':
              for (const [role, model] of [
                ['small', 'haiku'],
                ['strong', 'sonnet'],
              ] as const) {
                const tile = page.getByRole('group', { name: 'Own choice for the ' + role + ' model' })
                await expect(tile.getByLabel('Model', { exact: true })).toHaveValue(model)
              }
          }
        } else {
          const file = (Object.keys(markers) as (keyof typeof markers)[]).find(
            (key) => routes[key] === address.split('?')[0],
          )
          expect(file).toBeDefined()
          await content(page, file!).waitFor({ state: 'visible' })
        }
        await expect(
          page.locator('main [aria-busy=true]:visible, main [data-slot=skeleton]:visible'),
        ).toHaveCount(0)
        await page.evaluate(() => document.fonts.ready.then(() => {}))
        // Chat scrolls to the latest message. Measure from the top so the sticky header covers no earlier rows.
        if (expected === routes['chat.vue']) await page.evaluate(() => window.scrollTo(0, 0))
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
  })
}
