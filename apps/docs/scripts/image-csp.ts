// Loads the documentation site from a running docs image in Chromium, in both languages, searches
// it, and fails on a Content-Security-Policy violation, on a page error, on a failed request or on
// a request to another origin. The site must work with no call outside its own origin.
//
// Usage: node scripts/image-csp.ts <site url>
import { chromium } from '@playwright/test'

const siteUrl = process.argv[2]
if (!siteUrl) {
  console.error('usage: node scripts/image-csp.ts <site url>')
  process.exit(2)
}
const origin = new URL(siteUrl).origin

const problems: string[] = []
const browser = await chromium.launch()
try {
  const page = await browser.newPage()
  await page.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (event) => {
      console.error(`CSP violation: ${event.violatedDirective} ${event.blockedURI}`)
    })
  })
  page.on('console', (message) => {
    if (message.type() !== 'error') return
    const text = message.text()
    // The footer of the theme reads its configuration once, so the plugin of this site adds the
    // legal links before the first render. The prerendered page has no such row, and Vue reports
    // the row it adds. This is the only mismatch the page has, and it is no policy problem.
    if (process.env.IMPRINT_URL && text.startsWith('Hydration completed but contains mismatches')) return
    problems.push(`console error: ${text}`)
  })
  page.on('pageerror', (error) => problems.push(`page error: ${error.message}`))
  page.on('requestfailed', (request) => problems.push(`request failed: ${request.url()}`))
  page.on('request', (request) => {
    const url = request.url()
    if (!url.startsWith('data:') && !url.startsWith('blob:') && new URL(url).origin !== origin) {
      problems.push(`request to another origin: ${url}`)
    }
  })

  // The root of each language leads to the first page of Getting started.
  const roots: Record<string, string> = {
    '/': '/getting-started/what-is-windkraft',
    '/de-DE': '/de-DE/getting-started/what-is-windkraft',
  }
  for (const path of [
    '/',
    '/de-DE',
    '/guides/run-a-runner',
    '/de-DE/reference/errors',
    '/api/projects/listprojects',
  ]) {
    const response = await page.goto(new URL(path, siteUrl).href, { waitUntil: 'networkidle' })
    if (response?.status() !== 200) problems.push(`${path} answered ${response?.status()}`)
    const header = response?.headers()['content-security-policy'] ?? ''
    const target = roots[path]
    // A page has hashes for its inline scripts. The redirect page has no script at all.
    const wanted = target
      ? "script-src 'self' 'wasm-unsafe-eval'"
      : "script-src 'self' 'wasm-unsafe-eval' 'sha256-"
    if (!header.includes(wanted)) problems.push(`${path}: the policy lacks ${wanted}`)
    if (target) {
      await page.waitForURL(`**${target}`, { timeout: 10_000 })
      await page.waitForLoadState('networkidle')
    }
  }

  // The links to the imprint and the privacy policy come from the settings of the running image.
  // The client plugin sets them after the page has loaded, and the footer shows them.
  await page.goto(new URL('/guides/run-a-runner', siteUrl).href, { waitUntil: 'networkidle' })
  for (const href of [process.env.IMPRINT_URL, process.env.PRIVACY_URL]) {
    if (!href) continue
    await page
      .locator(`footer a[href="${href}"]`)
      .first()
      .waitFor({ timeout: 10_000 })
      .catch(() => problems.push(`the footer has no link to ${href}`))
  }

  // The search runs SQLite as WebAssembly in the page. It has to find a page.
  await page.goto(new URL('/guides/run-a-runner', siteUrl).href, { waitUntil: 'networkidle' })
  await page.keyboard.press('Control+k')
  await page.keyboard.type('runner')
  await page
    .getByRole('dialog')
    .getByText(/runner/i)
    .first()
    .waitFor({ timeout: 10_000 })
} catch (error) {
  problems.push(`the check failed: ${error instanceof Error ? error.message : String(error)}`)
} finally {
  await browser.close()
}

if (problems.length > 0) {
  for (const problem of new Set(problems)) console.error(`image-csp: ${problem}`)
  process.exit(1)
}
console.log('image-csp: no policy violation, no failed request and no request to another origin')
