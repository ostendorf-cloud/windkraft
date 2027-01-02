// SPDX-License-Identifier: Elastic-2.0

import type { Page } from '@playwright/test'
import { accessibilityFindings, apiOrigin, expect, signIn, taskId, test } from './fixtures'
import { decisionId } from './mock-decisions'
import { reviewId } from './mock-reviews'

// The one frame of every page: back link (detail pages), title with the primary button beside it, intro,
// filters, then the content.

const project = '0192f0a0-0000-7000-8000-000000000010'
const defaultWorkflow = '0192f0a0-0000-7000-8000-000000000020'
const session = '0192f0a0-0000-7000-8000-000000000600'

interface Parts {
  path: string
  width: 'full' | 'settings'
  /** The accessible name of the primary button. */
  action?: string
  /** The label of the first filter. */
  filter?: string
  /** The name of the back link. */
  back?: string
  /** How the intro starts. */
  intro?: string
}

const pages: Record<string, Parts> = {
  overview: { path: '', width: 'full', action: 'New task' },
  inbox: { path: '/inbox', width: 'full' },
  incoming: { path: '/incoming', width: 'full', filter: 'State' },
  tasks: { path: '/tasks', width: 'full', action: 'New task', filter: 'State' },
  board: { path: '/tasks?view=board', width: 'full', action: 'New task', filter: 'Project' },
  sessions: { path: '/sessions', width: 'full', filter: 'Show' },
  workflows: { path: '/workflows', width: 'full' },
  projects: { path: '/projects', width: 'full', action: 'New project', filter: 'Show' },
  hosts: { path: '/runners?tab=hosts', width: 'full', action: 'Add host' },
  runners: { path: '/runners', width: 'full', action: 'Set up a runner' },
  providers: { path: '/providers', width: 'full', intro: 'Add the accounts' },
  usage: { path: '/usage', width: 'full', intro: 'What the runs used', filter: 'Range' },
  usageReviews: {
    path: '/usage/reviews',
    width: 'full',
    back: 'Usage',
    action: 'Review now',
    intro: 'A usage review',
    filter: 'Range to review',
  },
  usageReview: { path: `/usage/reviews/${reviewId}`, width: 'full', back: 'Usage reviews' },
  releases: { path: '/releases', width: 'full', intro: 'Open releases', filter: 'Project' },
  projectReleases: {
    path: `/releases?project=${project}`,
    width: 'full',
    action: 'Mark as published',
    filter: 'Project',
  },
  release: {
    path: `/releases?project=${project}&release=next`,
    width: 'full',
    back: 'All releases',
    action: 'Mark as published',
    filter: 'Project',
  },
  runs: {
    path: '/activity',
    width: 'full',
    back: 'Overview',
    intro: 'How many runs worked',
    filter: 'Range',
  },
  results: {
    path: '/activity?view=results',
    width: 'full',
    back: 'Overview',
    intro: 'How often work',
    filter: 'Range',
  },
  holdUps: {
    path: '/activity?view=hold-ups',
    width: 'full',
    back: 'Overview',
    intro: 'How many runs',
    filter: 'Range',
  },
  orchestratorActivity: {
    path: '/activity?view=orchestrator',
    width: 'full',
    back: 'Overview',
    intro: 'What the orchestrator did',
    filter: 'Range',
  },
  behindTheNumber: { path: '/activity/tasks?metric=returned', width: 'full', back: 'Back to the results' },
  session: { path: `/sessions/${session}`, width: 'full', back: 'Sessions', intro: 'shop-api ·' },
  workflow: {
    path: `/workflows/${defaultWorkflow}`,
    width: 'full',
    back: 'Workflows',
    action: 'Customize',
    intro: 'Revision',
  },
  workflowEditor: {
    path: `/workflows/${defaultWorkflow}/edit`,
    width: 'full',
    back: 'Back to the workflow',
  },
  decisions: { path: '/decisions', width: 'full', filter: 'Project' },
  decision: { path: `/decisions/${decisionId(1)}`, width: 'full', back: 'All decisions' },
  settings: { path: '/settings?tab=work', width: 'settings' },
  chat: { path: '/chat', width: 'full', filter: 'Conversation' },
  orchestrator: { path: '/orchestrator', width: 'full', back: 'Inbox', filter: 'State' },
}

// The settings read the webhook of the person, which the mock does not have, and the sign-in page asks who is signed in.
test.use({ allowStatuses: [401, 404] })

test.beforeEach(async ({ context, request }) => {
  await signIn(context)
  await request.post(`${apiOrigin}/__mock/releases`)
})

const title = (page: Page) => page.getByRole('heading', { level: 1 })

/** The parts of a page that the table names, once they are on the screen. */
function parts(page: Page, { action, filter, back, intro }: Parts) {
  const main = page.getByRole('main')
  return {
    back: back ? main.getByRole('link', { name: back, exact: true }) : null,
    title: title(page),
    action: action ? main.getByRole('button', { name: action }).first() : null,
    intro: intro ? main.getByText(intro).first() : null,
    // The chat switches its views with buttons, every other page has a labeled control.
    filter: !filter
      ? null
      : filter === 'Conversation'
        ? main.getByRole('button', { name: filter })
        : main.getByLabel(filter, { exact: true }),
  }
}

async function open(page: Page, entry: Parts) {
  await page.goto(`/en-US${entry.path}`)
  if (entry === pages.settings)
    await expect(page.getByRole('navigation', { name: 'Settings groups' })).toBeVisible()
  else await expect(page.getByTestId('page-frame')).toHaveAttribute('aria-busy', 'false')
  const found = parts(page, entry)
  for (const part of Object.values(found)) if (part) await expect(part).toBeVisible()
  return found
}

/** Where the title stands: its left edge in the window and its top edge in the frame. */
async function titlePlace(page: Page) {
  const frame = (await page.getByTestId('page-frame').boundingBox())!
  const box = (await title(page).boundingBox())!
  return { x: Math.round(box.x), top: Math.round(box.y - frame.y) }
}

const sideways = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)

test('the title stands at the same place on every page without a back link', async ({ page }) => {
  // It walks through many pages in one test.
  test.slow()
  await page.setViewportSize({ width: 1280, height: 800 })
  const places: Record<string, { x: number; top: number }> = {}
  for (const [name, entry] of Object.entries(pages)) {
    if (entry.back || entry === pages.settings) continue
    await open(page, entry)
    places[name] = await titlePlace(page)
  }
  const expected = Object.fromEntries(Object.keys(places).map((name) => [name, places.tasks]))
  expect(places).toEqual(expected)
})

test('the parts follow one another from the back link to the filters', async ({ page }) => {
  // It walks through many pages in one test.
  test.slow()
  await page.setViewportSize({ width: 1280, height: 800 })
  for (const [name, entry] of Object.entries(pages)) {
    const found = await open(page, entry)
    const order = [found.back, found.title, found.intro, found.filter].filter((part) => part !== null)
    let end = 0
    for (const part of order) {
      const box = (await part.boundingBox())!
      expect(box.y, name).toBeGreaterThanOrEqual(end)
      end = box.y + box.height
    }
  }
})

async function expectBeside(page: Page, entry: Parts, name: string) {
  const found = await open(page, entry)
  const heading = (await found.title.boundingBox())!
  const button = (await found.action!.boundingBox())!
  expect(button.y, name).toBeLessThan(heading.y + heading.height)
  expect(button.y + button.height, name).toBeGreaterThan(heading.y)
  expect(button.x, name).toBeGreaterThanOrEqual(heading.x + heading.width)
}

test('the primary button stands beside the title, also on a phone', async ({ page }) => {
  // It walks through many pages in one test.
  test.slow()
  await page.setViewportSize({ width: 1280, height: 800 })
  for (const [name, entry] of Object.entries(pages)) {
    if (entry.action) await expectBeside(page, entry, name)
  }
  await page.setViewportSize({ width: 360, height: 800 })
  await expectBeside(page, pages.tasks!, 'tasks at 360px')
  for (const width of [390, 1920, 2560]) {
    await page.setViewportSize({ width, height: 900 })
    // The sidebar comes and goes after the resize and moves the frame.
    await expect(page.getByRole('complementary', { name: 'Sidebar' })).toBeVisible({ visible: width >= 768 })
    await expect
      .poll(async () => {
        const frame = (await page.getByTestId('page-frame').boundingBox())!
        const action = (await parts(page, pages.tasks!).action!.boundingBox())!
        return Math.abs(action.x + action.width - frame.x - frame.width)
      })
      .toBeLessThan(2)
    expect(await sideways(page)).toBe(0)
  }
})

for (const locale of ['en-US', 'de-DE']) {
  test(`no page scrolls sideways on a phone in ${locale}`, async ({ context, page }) => {
    test.slow()
    await page.setViewportSize({ width: 360, height: 800 })
    const paths = [...Object.values(pages).map((entry) => entry.path), `/tasks/${taskId(1)}`]
    for (const path of paths) {
      await page.goto(`/${locale}${path}`)
      await expect(title(page)).toBeVisible()
      await expect(page.locator('[aria-busy=true]')).toHaveCount(0)
      expect(await sideways(page), path).toBeLessThanOrEqual(0)
    }
    // The sign-in page shows only to a person who is signed out.
    await context.clearCookies()
    await page.goto(`/${locale}/login`)
    await expect(page.getByRole('button', { name: /GitHub/ })).toBeVisible()
    expect(await sideways(page), '/login').toBeLessThanOrEqual(0)
  })
}

for (const scheme of ['light', 'dark'] as const) {
  for (const name of ['projects', 'session', 'settings']) {
    test(`the frame of ${name} has no finding in ${scheme} mode`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme })
      await open(page, pages[name]!)
      if (name === 'settings') await expect(page.locator('#opinions form button').last()).toBeEnabled()
      expect(await accessibilityFindings(page)).toEqual([])
    })
  }
}

test('wide pages stay centered beside open and collapsed navigation', async ({ page }) => {
  test.slow()
  await page.setViewportSize({ width: 2560, height: 900 })
  for (const path of ['/tasks', '/tasks/' + taskId(1), '/chat', '/settings?tab=work', '/account']) {
    await page.goto('/en-US' + path)
    await expect(title(page)).toBeVisible()
    const narrow = path.startsWith('/settings') || path === '/account'
    const frame = page.locator(narrow ? '[data-layout-frame=settings]' : '[data-layout-frame=full]')
    const main = page.getByRole('main')
    const before = (await main.boundingBox())!.width
    for (const collapsed of [false, true]) {
      if (collapsed) {
        await page.keyboard.press('Control+b')
        await expect.poll(async () => (await main.boundingBox())!.width).not.toBe(before)
      }
      await expect
        .poll(async () => {
          const box = (await frame.boundingBox())!
          const area = (await main.boundingBox())!
          return [Math.round(box.width), Math.round(2 * (box.x - area.x) + box.width - area.width)]
        })
        .toEqual([narrow ? 880 : 1280, 0])
    }
    await page.keyboard.press('Control+b')
    await expect.poll(async () => (await main.boundingBox())!.width).toBe(before)
  }
})
