// SPDX-License-Identifier: Elastic-2.0

// `task landing:screenshots`: takes the pictures of the hero from the real web app.
//
// It starts the mock API of the browser tests of the app and the static build of the app, opens
// the board in Chromium in both languages and both themes, and writes optimized WebP files into
// public/screenshots. The files are committed. Run it again when the web app changes its look.
//
// The static build of the app must exist: the task builds it first.
import { type ChildProcess, spawn } from 'node:child_process'
import { mkdir, readdir, rm, writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { type BrowserContext, chromium } from '@playwright/test'
import sharp from 'sharp'
import { ports } from '../../app/e2e/ports.ts'
import { locales } from '../shared/settings.ts'
import { shotHeight, shotName, shotScales, shotWidth, themes } from '../shared/shots.ts'

const appDir = fileURLToPath(new URL('../../app', import.meta.url))
const outDir = fileURLToPath(new URL('../public/screenshots', import.meta.url))
// Free ports, so the task runs next to the browser tests of the app. The mock API allows the
// origin of the static build, so it gets the origin of the app.
const { E2E_API_PORT: apiPort, E2E_APP_PORT: appPort } = ports(['E2E_API_PORT', 'E2E_APP_PORT'])
const apiOrigin = `http://127.0.0.1:${apiPort}`
const appOrigin = `http://127.0.0.1:${appPort}`
// The clock stands still, so a relative time reads the same on every run.
const now = new Date('2026-12-17T10:00:00Z')

// The picture shows the task list with the first task open. The mock API holds test data for the
// browser tests of the app, among it text that provokes the sanitizer. Two answers are replaced
// here, so the picture shows a plain task. Every other answer is the mock as it is.
const shownTask = '0192f0a0-0000-7000-8000-000000000101'
const shownDescriptions: Record<string, string> = {
  'en-US':
    'The order list returns every order at once. Add cursor pagination to the list endpoint.\n\n' +
    '- A cursor instead of an offset\n- A page size of 50\n- Update the client',
  'de-DE':
    'Die Bestellliste liefert alle Bestellungen auf einmal. Baue Cursor-Paginierung in den Endpunkt ein.\n\n' +
    '- Ein Cursor statt eines Offsets\n- Eine Seitengröße von 50\n- Den Client anpassen',
}
// The system comments with a code the app knows.
const shownComments = new Set(['usage_limit', 'run_repeated', 'step_changed'])

async function showcase(context: BrowserContext, locale: string) {
  await context.route(`${apiOrigin}/v1/tasks/${shownTask}`, async (route) => {
    const response = await route.fetch()
    const task = (await response.json()) as Record<string, unknown>
    await route.fulfill({ response, json: { ...task, description: shownDescriptions[locale] } })
  })
  await context.route(new RegExp(`${apiOrigin}/v1/tasks/${shownTask}/comments`), async (route) => {
    const response = await route.fetch()
    const page = (await response.json()) as { items: { code?: string }[] }
    const items = page.items.filter((item) => item.code && shownComments.has(item.code))
    await route.fulfill({ response, json: { ...page, items } })
  })
}

const children: ChildProcess[] = []
let stopping = false

function stop() {
  stopping = true
  for (const child of children) child.kill()
}

// A server says on stderr why it stopped. A taken port shows there, and e2e/repeat-start.ts of
// the app then runs this script again.
function start(script: string, env: Record<string, string>) {
  const child = spawn('node', [script], {
    cwd: appDir,
    env: { ...process.env, ...env },
    stdio: ['ignore', 'ignore', 'inherit'],
  })
  child.once('exit', (code, signal) => {
    if (stopping) return
    console.error(`${script} stopped (${signal ?? code})`)
    stop()
    process.exit(1)
  })
  children.push(child)
}

async function waitFor(url: string) {
  for (let attempt = 0; attempt < 100; attempt++) {
    try {
      if ((await fetch(url)).ok) return
    } catch {
      // Not up yet.
    }
    await new Promise((resolve) => setTimeout(resolve, 200))
  }
  throw new Error(`${url} did not answer`)
}

try {
  start('e2e/mock-api.ts', { E2E_API_PORT: String(apiPort), E2E_APP_ORIGIN: appOrigin })
  start('e2e/static-server.ts', {
    E2E_APP_PORT: String(appPort),
    E2E_API_URL: apiOrigin,
  })
  await waitFor(`${apiOrigin}/health`)
  await waitFor(`${appOrigin}/config.json`)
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
          viewport: { width: shotWidth, height: shotHeight },
          deviceScaleFactor: Math.max(...shotScales),
          colorScheme: theme,
          locale,
          reducedMotion: 'reduce',
        })
        await context.addCookies([{ name: 'mock_session', value: '1', url: apiOrigin }])
        await showcase(context, locale)
        const page = await context.newPage()
        await page.clock.setFixedTime(now)
        await page.goto(`${appOrigin}/${locale}/tasks?task=${shownTask}`, { waitUntil: 'networkidle' })
        // The board has columns with tasks in them. Wait for a card, then for the fonts.
        await page.getByText('Add cursor pagination').first().waitFor()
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
