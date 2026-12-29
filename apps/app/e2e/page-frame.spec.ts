// SPDX-License-Identifier: Elastic-2.0

import type { Page } from '@playwright/test'
import { accessibilityFindings, apiOrigin, expect, signIn, taskId, test } from './fixtures'
import { decisionId } from './mock-decisions'
import { reviewId } from './mock-reviews'

// The one frame of every page: back link (detail pages), title with the primary button beside it, intro,
// filters, then the content, in two widths, both left.

const project = '0192f0a0-0000-7000-8000-000000000010'
const defaultWorkflow = '0192f0a0-0000-7000-8000-000000000020'
const session = '0192f0a0-0000-7000-8000-000000000600'

interface Parts {
  path: string
  width: 'full' | 'reading'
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
  overview: { path: '', width: 'full', filter: 'Range' },
  inbox: { path: '/inbox', width: 'full' },
  incoming: { path: '/incoming', width: 'full', filter: 'State' },
  tasks: { path: '/tasks', width: 'full', action: 'New task', filter: 'State' },
  board: { path: '/board', width: 'full', filter: 'Project' },
  sessions: { path: '/sessions', width: 'full', filter: 'Show' },
  workflows: { path: '/workflows', width: 'full' },
  projects: { path: '/projects', width: 'full', action: 'New project', filter: 'Show' },
  hosts: { path: '/hosts', width: 'full', action: 'Add host' },
  runners: { path: '/runners', width: 'full', action: 'New runner' },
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
  runs: { path: '/activity', width: 'full', intro: 'How many runs worked', filter: 'Range' },
  results: { path: '/activity?view=results', width: 'full', intro: 'How often work', filter: 'Range' },
  holdUps: { path: '/activity?view=hold-ups', width: 'full', intro: 'How many runs', filter: 'Range' },
  orchestratorActivity: {
    path: '/activity?view=orchestrator',
    width: 'full',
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
  decision: { path: `/decisions/${decisionId(1)}`, width: 'reading', back: 'All decisions' },
  settings: { path: '/settings?tab=work', width: 'reading' },
  chat: { path: '/chat', width: 'reading', filter: 'Conversation' },
  orchestrator: { path: '/orchestrator', width: 'reading', filter: 'State' },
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
    if (entry.back) continue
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
})

test('reading pages are narrow and start at the left edge of the lists', async ({ page }) => {
  // It walks through many pages in one test.
  test.slow()
  await page.setViewportSize({ width: 1600, height: 900 })
  await open(page, pages.tasks!)
  const list = (await page.getByTestId('page-frame').boundingBox())!
  expect(list.width).toBeGreaterThan(768)
  for (const [name, entry] of Object.entries(pages)) {
    if (entry.width !== 'reading') continue
    await open(page, entry)
    const box = (await page.getByTestId('page-frame').boundingBox())!
    expect(box.width, name).toBeLessThanOrEqual(768)
    expect(box.x, name).toBe(list.x)
  }
  // The task page has no frame of its own: its back link and its content are measured.
  await page.goto(`/en-US/tasks/${taskId(1)}`)
  const back = page.getByRole('main').getByRole('link', { name: 'Tasks', exact: true })
  const heading = (await title(page).boundingBox())!
  // The arrow of the back link lines up with the title.
  const arrow = (await back.locator('svg').boundingBox())!
  expect(arrow.x).toBe(heading.x)
  expect(arrow.x).toBe(list.x)
  expect(arrow.y).toBeLessThan(heading.y)
  const content = (await back.locator('..').boundingBox())!
  expect(content.width).toBeLessThanOrEqual(768)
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
      if (name === 'settings')
        await expect(page.getByRole('button', { name: 'Save the models' })).toBeEnabled()
      expect(await accessibilityFindings(page)).toEqual([])
    })
  }
}
