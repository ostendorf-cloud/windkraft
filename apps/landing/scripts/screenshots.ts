// SPDX-License-Identifier: Elastic-2.0

// `task landing:screenshots`: takes the pictures of the hero from the real web app.
//
// It starts the mock API of the browser tests of the app and the static build of the app, opens
// the inbox in Chromium in both languages and both themes, and writes optimized WebP files into
// public/screenshots. The files are committed. Run it again when the web app changes its look.
//
// The static build of the app must exist: the task builds it first.
import { mkdir, readdir, rm, writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { type BrowserContext, chromium } from '@playwright/test'
import sharp from 'sharp'
import { ownServer, runId } from '../../app/e2e/own-server.ts'
import { ports } from '../../app/e2e/ports.ts'
import { locales } from '../shared/settings.ts'
import { shotHeight, shotName, shotScales, shotWidth, themes } from '../shared/shots.ts'
import { servers } from './servers.ts'

const appDir = fileURLToPath(new URL('../../app', import.meta.url))
const outDir = fileURLToPath(new URL('../public/screenshots', import.meta.url))
// Free ports, so the task runs next to the browser tests of the app. The mock API allows the
// origin of the static build, so it gets the origin of the app.
const { E2E_API_PORT: apiPort, E2E_APP_PORT: appPort } = ports(['E2E_API_PORT', 'E2E_APP_PORT'])
const apiOrigin = `http://127.0.0.1:${apiPort}`
const appOrigin = `http://127.0.0.1:${appPort}`
// The clock stands still, so a relative time reads the same on every run.
const now = new Date('2026-12-19T10:00:00Z')
// The app is laid out in a window that is 1.5 times the picture in each direction and scaled down,
// so the approval form and the concept below it are both in the picture.
const layout = 1.5

// The picture shows the inbox with a concept that waits for approval. The mock API holds test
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
      '**Ziel** Mitarbeitende des Shops laden ihre Bestellungen als CSV-Datei herunter.\n\n' +
      '**Akzeptanzkriterien**\n\n' +
      '- Die Bestellliste hat einen Knopf, der die gefilterten Bestellungen exportiert\n' +
      '- Eine Zeile je Bestellung, mit Nummer, Datum, Status und Summe\n\n' +
      '**Nicht Teil davon** Excel-Dateien, geplante Exporte\n\n' +
      '**Kosten** Zwei Bauaufgaben, kein neuer Dienst\n\n' +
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
    locales.flatMap((locale) =>
      themes.flatMap((theme) => shotScales.map((scale) => shotName(locale, theme, scale))),
    ),
  )
  for (const name of await readdir(outDir)) {
    if (!wanted.has(name)) await rm(join(outDir, name))
  }

  const browser = await chromium.launch()
  try {
    for (const locale of locales) {
      for (const theme of themes) {
        const context = await browser.newContext({
          viewport: { width: shotWidth * layout, height: shotHeight * layout },
          deviceScaleFactor: Math.max(...shotScales),
          colorScheme: theme,
          locale,
          reducedMotion: 'reduce',
        })
        await context.addCookies([{ name: 'mock_session', value: '1', url: apiOrigin }])
        await showcase(context, locale)
        const page = await context.newPage()
        await page.clock.setFixedTime(now)
        await page.goto(`${appOrigin}/${locale}/inbox?task=${shownTask}`, { waitUntil: 'networkidle' })
        // Wait for the concept in the open task, then for the fonts.
        await page.getByText(concepts[locale]!.title).first().waitFor()
        await page.evaluate(() => document.fonts.ready)
        const picture = await page.screenshot({ type: 'png' })
        await context.close()

        for (const scale of shotScales) {
          const width = shotWidth * scale
          const webp = await sharp(picture)
            .resize({ width })
            .webp({ quality: 82, effort: 6, smartSubsample: true })
            .toBuffer()
          const name = shotName(locale, theme, scale)
          await writeFile(join(outDir, name), webp)
          console.log(`${name}: ${(webp.length / 1024).toFixed(0)} KiB`)
        }
      }
    }
  } finally {
    await browser.close()
  }
} finally {
  stop()
}
