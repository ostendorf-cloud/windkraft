// SPDX-License-Identifier: Elastic-2.0

// Loads the documentation site from a running docs image in Chromium, in both languages, searches
// it, checks the icon link, and fails on a Content-Security-Policy violation, on a page error, on a
// failed request or on a request to another origin. The site must work with no call outside its own
// origin.
//
// Usage: node scripts/image-csp.ts <site url>
import { chromium } from '@playwright/test'

const siteUrl = process.argv[2]
if (!siteUrl) {
  console.error('usage: node scripts/image-csp.ts <site url>')
  process.exit(2)
}
const origin = new URL(siteUrl).origin
// The site may live below a path, such as /docs. The paths below are paths of the site.
const base = new URL(siteUrl).pathname.replace(/\/+$/, '')
const at = (path: string) => new URL(base + path, siteUrl).href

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
    problems.push(`console error: ${message.text()}`)
  })
  page.on('pageerror', (error) => problems.push(`page error: ${error.message}`))
  page.on('requestfailed', (request) => problems.push(`request failed: ${request.url()}`))
  // The console names no address for a status of 404, so the answer is checked here.
  page.on('response', (response) => {
    if (response.status() >= 400) problems.push(`${response.url()} answered ${response.status()}`)
  })
  page.on('request', (request) => {
    const url = request.url()
    if (!url.startsWith('data:') && !url.startsWith('blob:') && new URL(url).origin !== origin) {
      problems.push(`request to another origin: ${url}`)
    }
  })

  // The root of each language leads to the first page of Getting started, and the old address of a
  // guide leads to the one that took it over.
  const redirects: Record<string, string> = {
    '/': '/getting-started/what-is-windkraft',
    '/de-DE': '/de-DE/getting-started/what-is-windkraft',
    '/guides/set-up-a-runner-host-over-ssh': '/guides/add-a-host-with-one-command',
    '/de-DE/guides/set-up-a-runner-host-over-ssh': '/de-DE/guides/add-a-host-with-one-command',
  }
  for (const path of [
    '/',
    '/de-DE',
    '/guides/set-up-a-runner-host-over-ssh',
    '/de-DE/guides/set-up-a-runner-host-over-ssh',
    '/guides/run-a-runner',
    '/de-DE/reference/errors',
    '/api/projects/listprojects',
  ]) {
    const response = await page.goto(at(path), { waitUntil: 'networkidle' })
    if (response?.status() !== 200) problems.push(`${path} answered ${response?.status()}`)
    const header = response?.headers()['content-security-policy'] ?? ''
    const target = redirects[path]
    // A page has hashes for its inline scripts. The redirect page has no script at all.
    const wanted = target
      ? "script-src 'self' 'wasm-unsafe-eval'"
      : "script-src 'self' 'wasm-unsafe-eval' 'sha256-"
    if (!header.includes(wanted)) problems.push(`${path}: the policy lacks ${wanted}`)
    if (target) {
      // static-server 0.2.0 sends a page without a trailing slash to the folder address.
      await page.waitForURL(`**${base}${target}{,/}`, { timeout: 10_000 })
      await page.waitForLoadState('networkidle')
    }
  }

  // The links to the imprint and the privacy policy come from the settings of the running image.
  // The file server writes them into the HTML, and the footer shows them without a script.
  await page.goto(at('/guides/run-a-runner'), { waitUntil: 'networkidle' })
  for (const href of [process.env.IMPRINT_URL, process.env.PRIVACY_URL]) {
    if (!href) continue
    await page
      .locator(`footer a[href="${href}"]`)
      .first()
      .waitFor({ timeout: 10_000 })
      .catch(() => problems.push(`the footer has no link to ${href}`))
  }

  // The icon link has to carry the base path. Below /docs, the address /favicon.svg answers 200 with
  // the icon of the landing page, so the address is compared and not only the status.
  const icons = await page
    .locator('link[rel="icon"]')
    .evaluateAll((links) => links.map((link) => link.getAttribute('href')))
  if (icons.length !== 1) {
    problems.push(`the page has ${icons.length} icon links`)
  } else {
    const href = icons[0] ?? ''
    const wanted = `${base}/favicon.svg`
    if (href !== wanted) {
      problems.push(`the icon link points to ${href}, not ${wanted}`)
    } else {
      const address = new URL(href, siteUrl).href
      const icon = await page.request.get(address)
      const type = icon.headers()['content-type'] ?? ''
      if (icon.status() !== 200 || !type.startsWith('image/svg+xml')) {
        problems.push(`the icon ${address} answered ${icon.status()} with the type ${type}`)
      }
    }
  }

  // The search runs SQLite as WebAssembly in the page. It has to find a page.
  await page.goto(at('/guides/run-a-runner'), { waitUntil: 'networkidle' })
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
