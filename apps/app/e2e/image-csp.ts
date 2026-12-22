// SPDX-License-Identifier: Elastic-2.0

// Loads the login page from a running app image in Chromium and fails on a
// Content-Security-Policy violation or a console error. The call to the API
// may fail, because the check runs against whatever the server answers.
//
// Then it loads a signed-in page. The API is answered by the browser itself (the origin of the API
// is routed, so the check needs no server of its own), because the policy of the image is what is
// tested. The page opens a dialog, a menu and a toast, and shows a terminal that reads a recording
// and a live websocket. The service worker of web push is registered. Each of these fails on a violation.
//
// Usage: node e2e/image-csp.ts <app url>
import { chromium, type Page } from '@playwright/test'

const appUrl = process.argv[2]
if (!appUrl) {
  console.error('usage: node e2e/image-csp.ts <app url>')
  process.exit(2)
}

const problems: string[] = []

// The app may live below a path. The paths below are paths of the app.
const base = new URL(appUrl).pathname.replace(/\/+$/, '')
const at = (path: string) => new URL(base + path, appUrl).href

const id = (n: number) => `0192f0a0-0000-7000-8000-${String(n).padStart(12, '0')}`
const json = (body: unknown, status = 200) => ({
  status,
  contentType: status >= 400 ? 'application/problem+json' : 'application/json',
  body: JSON.stringify(body),
})
const recording = new TextEncoder().encode('\x1b[32mgreen\x1b[0m output of a finished run\r\n')

const run = {
  id: id(701),
  session_id: id(600),
  attempt: 1,
  state: 'running',
  cols: 80,
  rows: 24,
  recording_size: recording.length,
  created_at: '2026-12-17T08:00:00Z',
  started_at: '2026-12-17T08:00:05Z',
}
const session = {
  id: id(600),
  task_id: id(101),
  task_number: 1,
  task_title: 'Check the policy',
  initiative_id: null,
  initiative_number: null,
  message_id: null,
  step_key: 'implement',
  step_name: 'Implement',
  runner_id: id(30),
  account: 'personal',
  agent_type: 'claude',
  model: 'sonnet',
  thinking: '',
  runs: [run],
  ended: false,
  created_at: '2026-12-17T08:00:00Z',
  updated_at: '2026-12-17T09:00:00Z',
}
const runner = {
  id: id(30),
  name: 'workstation',
  account: 'personal',
  enabled: true,
  read_access: true,
  connected: true,
  last_seen_at: '2026-12-17T09:00:00Z',
  capacity: [],
  problems: [],
  metrics: {
    sampled_at: '2026-12-17T09:00:00Z',
    cpu_percent: 12.4,
    memory_used_bytes: 3 * 1024 ** 3,
    memory_total_bytes: 16 * 1024 ** 3,
    disk_used_bytes: 40 * 1024 ** 3,
    disk_total_bytes: 200 * 1024 ** 3,
    uptime_seconds: 3600,
  },
  created_at: '2026-12-01T10:00:00Z',
  updated_at: '2026-12-01T10:00:00Z',
}
const metricsSeries = {
  range: '24h',
  bucket_seconds: 600,
  points: Array.from({ length: 6 }, (_, i) => ({
    at: new Date(Date.parse('2026-12-17T08:00:00Z') + i * 600_000).toISOString(),
    cpu_percent: 10 + i,
    memory_used_bytes: 3 * 1024 ** 3,
    memory_total_bytes: 16 * 1024 ** 3,
    disk_used_bytes: 40 * 1024 ** 3,
    disk_total_bytes: 200 * 1024 ** 3,
    uptime_seconds: 600 * i,
  })),
}
const project = {
  id: id(10),
  name: 'shop-api',
  repository_url: 'git@github.com:example/shop-api.git',
  default_branch: 'main',
  workflow_id: id(20),
  runner_ids: [],
  archived: false,
  default_ask_level: 'everything',
  private: false,
  created_at: '2026-12-01T10:00:00Z',
  updated_at: '2026-12-01T10:00:00Z',
}

async function signedIn(page: Page, appUrl: string, apiOrigin: string, problems: string[]) {
  await page.route(`${apiOrigin}/**`, async (route) => {
    const request = route.request()
    const url = new URL(request.url())
    const path = url.pathname
    const headers = {
      'access-control-allow-origin': new URL(appUrl).origin,
      'access-control-allow-credentials': 'true',
      'access-control-expose-headers': 'X-Recording-Size',
    }
    if (request.method() === 'OPTIONS') {
      await route.fulfill({
        status: 204,
        headers: {
          ...headers,
          'access-control-allow-methods': 'GET, POST, PUT, PATCH, DELETE',
          'access-control-allow-headers': 'content-type, authorization',
        },
      })
      return
    }
    const answer = (body: unknown, status = 200) => route.fulfill({ ...json(body, status), headers })
    if (path === '/v1/me')
      return answer({
        id: id(1),
        github_login: 'octocat',
        name: 'Mona Lisa',
        avatar_url: 'data:image/gif;base64,R0lGODlhAQABAAAAACw=',
      })
    if (path === '/v1/projects') return answer({ items: [project], next_cursor: null })
    if (path === '/v1/sessions') return answer({ items: [session], next_cursor: null })
    if (path === `/v1/sessions/${session.id}`) return answer(session)
    if (path === '/v1/runners') return answer({ items: [runner], next_cursor: null })
    if (path === `/v1/runners/${runner.id}/metrics`) return answer(metricsSeries)
    if (path === `/v1/runs/${run.id}/recording`) {
      await route.fulfill({
        status: 200,
        contentType: 'application/octet-stream',
        headers: { ...headers, 'x-recording-size': String(recording.length) },
        body: Buffer.from(recording),
      })
      return
    }
    if (path === '/v1/tasks' && request.method() === 'POST')
      return answer(
        {
          id: id(106),
          number: 6,
          project_id: project.id,
          title: 'Check the policy',
          description: '',
          priority: 'normal',
          ask_level: 'everything',
          state: 'active',
          step_key: null,
          step_status: null,
          current_run_id: null,
          attention_reason: null,
          runner_id: null,
          created_by: 'user',
          actions: [],
          updated_at: '2026-12-17T09:00:00Z',
          created_at: '2026-12-17T09:00:00Z',
        },
        201,
      )
    return answer({ type: 'about:blank', title: 'internal_error', status: 500, code: 'internal_error' }, 500)
    if (path === '/v1/events') {
      await route.fulfill({ status: 200, contentType: 'text/event-stream', headers, body: ': ready\n\n' })
      return
    }
    if (path.endsWith('/push/config'))
      return answer({ type: 'about:blank', title: 'not_found', status: 404, code: 'not_found' }, 404)
    return answer({ items: [], next_cursor: null })
  })
  // The terminal connects with a websocket. The page answers one frame and the end of the run.
  await page.routeWebSocket(/\/v1\/runs\/[^/]+\/terminal/, (socket) => {
    socket.send(Buffer.from(recording))
    socket.send(JSON.stringify({ type: 'end' }))
  })

  await page.goto(at('/en-US/tasks'), { waitUntil: 'networkidle' })
  const check = async (label: string, probe: () => Promise<unknown>) => {
    try {
      await probe()
    } catch (error) {
      problems.push(`${label}: ${(error as Error).message.split('\n')[0]}`)
      problems.push(
        `  page text: ${(await page.locator('body').innerText()).replace(/\s+/g, ' ').slice(0, 300)}`,
      )
    }
  }
  await check('the page with a person signed in', () =>
    page.getByRole('button', { name: 'Account menu' }).waitFor({ timeout: 10000 }),
  )

  // A menu.
  await check('the menu', async () => {
    await page.getByRole('button', { name: 'Account menu' }).click()
    await page.getByRole('menuitem', { name: 'Settings' }).waitFor({ timeout: 5000 })
    await page.keyboard.press('Escape')
    await page.getByRole('menuitem', { name: 'Settings' }).waitFor({ state: 'hidden', timeout: 5000 })
  })
  // A dialog, and a toast from the answer of the API.
  const dialog = page.getByRole('dialog', { name: 'New task' })
  await check('the dialog', async () => {
    await page.getByRole('button', { name: 'New task' }).first().click()
    await dialog.waitFor({ timeout: 5000 })
  })
  await check('the toast', async () => {
    await dialog.getByLabel('Title').fill('Check the policy')
    await dialog.getByRole('button', { name: 'Create task' }).click()
    await page.locator('[data-sonner-toast]').first().waitFor({ timeout: 5000 })
  })
  // The terminal, with the recording of a finished run and with the websocket of a live one.
  await check('the terminal of a finished run', async () => {
    run.state = 'succeeded'
    session.ended = true
    await page.goto(at(`/en-US/sessions/${session.id}`), { waitUntil: 'networkidle' })
    await page
      .getByRole('region', { name: /Terminal output/ })
      .getByText('green')
      .waitFor({ timeout: 5000 })
  })
  await check('the terminal of a live run', async () => {
    run.state = 'running'
    session.ended = false
    await page.goto(at(`/en-US/sessions/${session.id}`), { waitUntil: 'networkidle' })
    await page
      .getByRole('region', { name: /Terminal output/ })
      .getByText('green')
      .waitFor({ timeout: 5000 })
    await page.getByText('Finished').first().waitFor({ timeout: 5000 })
  })
  // The charts of the metrics of a runner are drawn as SVG: a chart library would write a <style> element.
  await check('the metrics charts', async () => {
    await page.goto(at('/en-US/runners'), { waitUntil: 'networkidle' })
    await page.getByRole('button', { name: 'Metrics' }).click()
    await page.getByTestId('runner-metrics-charts').waitFor({ timeout: 5000 })
  })
  // The service worker of web push is allowed by the policy.
  await check('the service worker', async () => {
    const scope = await page.evaluate(async (worker) => {
      const registration = await navigator.serviceWorker.register(worker)
      await navigator.serviceWorker.ready
      return registration.scope
    }, `${base}/sw.js`)
    if (!scope) throw new Error('no scope')
  })
}

const browser = await chromium.launch()
try {
  const page = await browser.newPage()
  const config = await (await page.request.get(at('/config.json'))).json()
  const apiOrigin = new URL(config.api_url).origin

  await page.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (event) => {
      console.error(`CSP violation: ${event.violatedDirective} ${event.blockedURI}`)
    })
  })
  page.on('console', (message) => {
    if (message.type() !== 'error') return
    const text = message.text()
    // The failed call to the API and the error the app shows for it.
    if (message.location().url.startsWith(apiOrigin) || text.startsWith('[NUXT_E1005]')) return
    problems.push(`console error: ${text}`)
  })
  page.on('pageerror', (error) => problems.push(`page error: ${error.message}`))

  const response = await page.goto(at('/en-US/login'), { waitUntil: 'networkidle' })
  if (response?.status() !== 200) problems.push(`/en-US/login answered ${response?.status()}`)
  // No search engine may index the app: a header and a meta tag say noindex. robots.txt lets crawlers
  // in, because a crawler that obeys Disallow never reads noindex.
  if (response?.headers()['x-robots-tag'] !== 'noindex, nofollow')
    problems.push('X-Robots-Tag is not noindex')
  const robotsMeta = await page.locator('meta[name="robots"]').getAttribute('content')
  if (!robotsMeta?.includes('noindex')) problems.push('the page has no robots meta tag with noindex')
  const robots = await page.request.get(at('/robots.txt'))
  if ((await robots.text()).includes('Disallow: /'))
    problems.push('robots.txt disallows the app, which hides noindex')
  // The favicon link carries the base path of the layout and the file is served as SVG.
  const iconHref = await page.locator('link[rel="icon"]').first().getAttribute('href')
  if (!iconHref) {
    problems.push('the page has no icon link')
  } else {
    const iconUrl = new URL(iconHref, page.url())
    if (!iconUrl.href.startsWith(at('/')))
      problems.push(`the icon link ${iconHref} is not below the base of the app`)
    const icon = await page.request.get(iconUrl.href)
    if (icon.status() !== 200 || !(icon.headers()['content-type'] ?? '').includes('image/svg+xml'))
      problems.push(
        `the icon answered ${icon.status()} ${icon.headers()['content-type']}, not 200 image/svg+xml`,
      )
  }
  const header = response?.headers()['content-security-policy'] ?? ''
  if (!header.includes("script-src 'self' 'sha256-")) problems.push('the policy has no script hashes')

  // The links to the imprint and the privacy policy come from config.json of the running image.
  for (const href of [process.env.IMPRINT_URL, process.env.PRIVACY_URL]) {
    if (!href) continue
    await page
      .locator(`a[href="${href}"][rel="noopener noreferrer"][target="_blank"]`)
      .first()
      .waitFor({ timeout: 10_000 })
      .catch(() => problems.push(`the login page has no link to ${href}`))
  }

  await signedIn(page, appUrl, apiOrigin, problems)
} finally {
  await browser.close()
}

if (problems.length > 0) {
  for (const problem of problems) console.error(`image-csp: ${problem}`)
  process.exit(1)
}
console.log('image-csp: no policy violation and no console error')
