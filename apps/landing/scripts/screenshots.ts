// SPDX-License-Identifier: Elastic-2.0

// `task landing:screenshots`: takes the pictures of the landing page from the real web app.
//
// It starts the mock API of the browser tests of the app and the static build of the app, opens
// every view of shared/shots.ts in Chromium in both languages and both themes, and writes optimized
// WebP files into public/screenshots. The files are committed. Run it again for each release and
// when the web app changes its look, then run `task landing:og-images`.
//
// The static build of the app must exist: the task builds it first.
import { mkdir, readdir, rm, writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import type { BrowserContext, Page } from '@playwright/test'
import sharp from 'sharp'
import { ownServer, runId } from '../../app/e2e/own-server.ts'
import { ports } from '../../app/e2e/ports.ts'
import { locales } from '../shared/settings.ts'
import { shotHeight, shotName, shotScales, shotWidth, themes, type View, views } from '../shared/shots.ts'
import { launchScreenshotBrowser } from './screenshot-browser.ts'
import { servers } from './servers.ts'
import * as data from './shot-data.ts'

const appDir = fileURLToPath(new URL('../../app', import.meta.url))
const outDir = fileURLToPath(new URL('../public/screenshots', import.meta.url))
// Free ports, so the task runs next to the browser tests of the app. The mock API allows the
// origin of the static build, so it gets the origin of the app.
const { E2E_API_PORT: apiPort, E2E_APP_PORT: appPort } = ports(['E2E_API_PORT', 'E2E_APP_PORT'])
const apiOrigin = `http://127.0.0.1:${apiPort}`
const appOrigin = `http://127.0.0.1:${appPort}`
// The picture of the hero shows the inbox with a concept that waits for approval. The mock API holds test
// data for the browser tests of the app, and its task in this state is a plan approval. The answers
// for that task are replaced here by an invented concept of the built-in workflow Concept. Every
// other answer is the mock as it is.
const shownTask = '0192f0a0-0000-7000-8000-000000000103'
// The ID of the workflow Concept in the mock API.
const conceptWorkflow = '0192f0a0-0000-7000-8000-000000000021'
const concepts: Record<string, { title: string; description: string; instruction: string }> = {
  'en-US': {
    title: 'Export orders as CSV',
    description:
      '**Goal** Staff of the shop download their orders as a CSV file.\n\n' +
      '**Acceptance criteria**\n\n' +
      '- The order list has a button that exports the filtered orders\n' +
      '- One row for each order, with number, date, status and total\n\n' +
      '**Out of scope** Excel files, scheduled exports\n\n' +
      '**Cost** Two build tasks, no new service\n\n' +
      '**Projects** shop-api\n\n' +
      '**Assumptions** UTF-8, comma as the separator',
    instruction: 'Approve the concept, or reject it with a comment.',
  },
  'de-DE': {
    title: 'Bestellungen als CSV exportieren',
    description:
      '**Ziel** Das Team des Shops kann seine Bestellungen als CSV-Datei herunterladen.\n\n' +
      '**Akzeptanzkriterien**\n\n' +
      '- Ein Button in der Bestellliste exportiert die gefilterten Bestellungen\n' +
      '- Jede Bestellung steht in einer eigenen Zeile, mit Nummer, Datum, Status und Summe\n\n' +
      '**Nicht enthalten** Excel-Dateien und Exporte nach Zeitplan\n\n' +
      '**Kosten** Zwei Bauaufgaben, kein zusätzlicher Dienst\n\n' +
      '**Projekte** shop-api\n\n' +
      '**Annahmen** UTF-8, Komma als Trennzeichen',
    instruction: 'Gib das Konzept frei oder lehne es mit einem Kommentar ab.',
  },
}
const conceptSteps = [
  { key: 'research', name: 'Research', type: 'agent', outcomes: [] },
  { key: 'answers', name: 'Answers', type: 'human', outcomes: [] },
  { key: 'concept', name: 'Concept', type: 'agent', outcomes: [] },
  {
    key: 'concept_approval',
    name: 'Concept approval',
    type: 'human',
    human: { kind: 'approval', skip_without_questions: false, person_only: true },
    outcomes: [],
  },
].map((step) => ({ skip_for_user_tasks: false, ...step }))

type Task = { id: string; pending_request?: object }

async function showcase(context: BrowserContext, locale: string) {
  const { title, description, instruction } = concepts[locale]!
  const concept = { title, workflow_id: conceptWorkflow, step_key: 'concept_approval' }
  await context.route(`${apiOrigin}/v1/tasks/${shownTask}`, async (route) => {
    const response = await route.fetch()
    const task = (await response.json()) as Task
    const pending_request = { ...task.pending_request, instruction }
    await route.fulfill({ response, json: { ...task, ...concept, description, pending_request } })
  })
  await context.route(new RegExp(`${apiOrigin}/v1/inbox(\\?|$)`), async (route) => {
    const response = await route.fetch()
    const inbox = (await response.json()) as { items: { id: string; task: Task | null }[] }
    const items = inbox.items.map((item) =>
      item.id === shownTask ? { ...item, task: { ...item.task, ...concept } } : item,
    )
    await route.fulfill({ response, json: { ...inbox, items } })
  })
  await context.route(`${apiOrigin}/v1/workflows/${conceptWorkflow}/revisions/*`, async (route) => {
    await route.fulfill({
      // The answer of another origin needs the headers that let the app read it.
      headers: { 'access-control-allow-origin': appOrigin, 'access-control-allow-credentials': 'true' },
      json: { workflow_id: conceptWorkflow, number: 1, name: 'Concept', rules: '', steps: conceptSteps },
    })
  })
}

// The other views get all their data from shot-data.ts: the mock computes some answers from the real
// clock, the page from the fixed one.
const answers: Record<string, (url: URL) => unknown> = {
  '/v1/projects': () => ({ items: data.projects, next_cursor: null }),
  '/v1/runners': () => ({ items: data.runners, next_cursor: null }),
  '/v1/sessions': () => ({ items: data.sessions, next_cursor: null }),
  '/v1/provider-accounts': () => ({ items: data.accounts }),
  '/v1/usage/series': data.usageSeries,
  '/v1/activity/limits': data.limitActivity,
  '/v1/activity/today': () => data.activityToday,
  '/v1/activity/tasks': data.taskActivity,
  '/v1/activity/reading': data.activityReading,
  '/v1/activity/resources': data.resourceActivity,
  '/v1/runs/activity': data.runActivity,
}

async function fill(context: BrowserContext) {
  await context.route(`${apiOrigin}/v1/**`, async (route) => {
    const url = new URL(route.request().url())
    const answer = answers[url.pathname]
    if (!answer || route.request().method() !== 'GET') return route.fallback()
    await route.fulfill({
      headers: { 'access-control-allow-origin': appOrigin, 'access-control-allow-credentials': 'true' },
      json: answer(url),
    })
  })
}

interface Scene {
  path: string
  /** The app is laid out in a window this many times the picture in each direction, then scaled down. */
  layout: number
  /** Only the content of the page, without the sidebar and the status line, so the text is larger. */
  contentOnly: boolean
  /** Waits until the data of the view is on the page. */
  ready: (page: Page, locale: string) => Promise<unknown>
  /** The element the picture starts at. Without one it starts at the top of the page. */
  from?: string
}

const shown = (selector: string) => (page: Page) => page.locator(selector).first().waitFor()

const scenes: Record<View, Scene> = {
  // The larger layout keeps the approval form and the concept below it both in the picture.
  task: {
    path: `inbox?task=${shownTask}`,
    layout: 1.5,
    contentOnly: false,
    ready: (page, locale) => page.getByText(concepts[locale]!.title).first().waitFor(),
  },
  // Ends above the card with the start command, which holds the address of this run.
  runners: { path: 'runners', layout: 1.15, contentOnly: true, ready: shown('text=cluster-pod') },
  usage: {
    path: 'usage?range=7d',
    layout: 1.25,
    contentOnly: true,
    ready: shown('[data-testid="usage-model-row"]'),
    // At the cards, so the tokens, the models and the chart over time all fit.
    from: '[data-testid="usage-summary"]',
  },
  limits: {
    path: 'usage?range=7d',
    layout: 0.94,
    contentOnly: true,
    ready: shown('[data-testid="usage-week-forecasts"]'),
    from: '[data-testid="usage-week"]',
  },
  'hold-ups': {
    // Eight days in buckets of six hours: fewer and wider bars than a day in quarter hours.
    path: 'activity?view=hold-ups&range=custom&from=2026-12-12&to=2026-12-19',
    layout: 0.78,
    contentOnly: true,
    ready: shown('[data-testid="activity-reading-findings"]'),
    // Below the filters: the numbers of today, what holds the work up and the open tasks by state.
    from: '[data-testid="tasks-today"]',
  },
}

/** The picture of a view as PNG, at twice the pixels of its layout. */
async function take(context: BrowserContext, view: View, locale: string) {
  const { path, layout, contentOnly, ready, from } = scenes[view]
  const width = Math.round(shotWidth * layout)
  const height = Math.round(shotHeight * layout)
  const page = await context.newPage()
  await page.setViewportSize({ width, height })
  await page.clock.setFixedTime(data.now)
  await page.goto(`${appOrigin}/${locale}/${path}`, { waitUntil: 'networkidle' })
  await ready(page, locale)
  let clip = { x: 0, y: 0, width, height }
  if (contentOnly) {
    // The window grows by what is left of the content and above it, so the content has the size of the
    // picture. The status line above it shows only while something needs a warning, and stays out.
    const { x } = (await page.locator('main').boundingBox())!
    const line = page.getByTestId('status-line')
    const box = (await line.count()) > 0 ? await line.boundingBox() : null
    const y = box ? Math.ceil(box.y + box.height) : 0
    await page.setViewportSize({ width: width + x, height: height + y })
    clip = { x, y, width, height }
  }
  if (from) {
    // No scroll: the window grows downwards and the picture is cut at the element, on a whole pixel.
    const gap = 16
    const top = Math.round((await page.locator(from).boundingBox())!.y) - gap
    await page.setViewportSize({ width: page.viewportSize()!.width, height: top + height })
    clip = { ...clip, y: top }
  }
  await page.waitForLoadState('networkidle')
  await page.evaluate(() => document.fonts.ready)
  // A chart measures itself again after the window changed, which can move what is below it: the
  // picture is taken once two in a row are the same.
  let picture: Buffer | undefined
  for (let attempt = 0; attempt < 20; attempt++) {
    await page.waitForTimeout(500)
    const next = await page.screenshot({ type: 'png', clip })
    if (picture && next.equals(picture)) return picture
    picture = next
  }
  throw new Error(`${view} ${locale}: the page does not stand still`)
}

const { start, stop } = servers(appDir)

// Before the servers start: they inherit it and return it.
runId()

try {
  start('e2e/mock-api.ts', { E2E_API_PORT: String(apiPort), E2E_APP_ORIGIN: appOrigin })
  start('e2e/static-server.ts', {
    E2E_APP_PORT: String(appPort),
    E2E_API_URL: apiOrigin,
  })
  // Waits for each server, and stops when another process answers on its port, before a picture is
  // deleted or written.
  await ownServer(`${apiOrigin}/health`)
  await ownServer(`${appOrigin}/config.json`)
  await fetch(`${apiOrigin}/__mock/reset`, { method: 'POST' })

  await mkdir(outDir, { recursive: true })
  // A name that no longer belongs to the set goes away.
  const wanted = new Set(
    views.flatMap((view) =>
      locales.flatMap((locale) =>
        themes.flatMap((theme) => shotScales.map((scale) => shotName(view, locale, theme, scale))),
      ),
    ),
  )
  for (const name of await readdir(outDir)) {
    if (!wanted.has(name)) await rm(join(outDir, name))
  }

  const browser = await launchScreenshotBrowser()
  try {
    for (const view of views) {
      for (const locale of locales) {
        for (const theme of themes) {
          const context = await browser.newContext({
            deviceScaleFactor: Math.max(...shotScales),
            colorScheme: theme,
            locale,
            reducedMotion: 'reduce',
            timezoneId: 'UTC',
          })
          await context.addCookies([{ name: 'mock_session', value: '1', url: apiOrigin }])
          if (view === 'task') await showcase(context, locale)
          else await fill(context)
          const picture = await take(context, view, locale)
          await context.close()

          for (const scale of shotScales) {
            const webp = await sharp(picture)
              .resize({ width: shotWidth * scale })
              .webp({
                quality: view === 'task' || view === 'runners' ? 82 : 67,
                effort: 6,
                smartSubsample: true,
              })
              .toBuffer()
            const name = shotName(view, locale, theme, scale)
            await writeFile(join(outDir, name), webp)
            console.log(`${name}: ${(webp.length / 1024).toFixed(0)} KiB`)
          }
        }
      }
    }
  } finally {
    await browser.close()
  }
} finally {
  stop()
}
