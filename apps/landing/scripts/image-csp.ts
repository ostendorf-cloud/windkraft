// SPDX-License-Identifier: Elastic-2.0

// Loads the landing page from a running landing image in Chromium and fails on a
// Content-Security-Policy violation, a page error, a console error, a failed request or a request
// to another origin. The page must work with no call outside its own origin.
//
// It opens both languages, switches the language and the theme with the controls of the page, and
// opens the page of an unknown address.
//
// Usage: node scripts/image-csp.ts <site url>
import { chromium } from '@playwright/test'
import german from '../i18n/locales/de-DE.json' with { type: 'json' }

const siteUrl = process.argv[2]
if (!siteUrl) {
  console.error('usage: node scripts/image-csp.ts <site url>')
  process.exit(2)
}
const origin = new URL(siteUrl).origin
// The page may live below a path. The paths below are paths of the site.
const base = new URL(siteUrl).pathname.replace(/\/+$/, '')
const at = (path: string) => new URL(base + path, siteUrl).href

const problems: string[] = []
const browser = await chromium.launch()
try {
  const page = await browser.newPage()
  let expectNotFound = false
  await page.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (event) => {
      console.error(`CSP violation: ${event.violatedDirective} ${event.blockedURI}`)
    })
  })
  page.on('console', (message) => {
    if (message.type() !== 'error') return
    // The page of an unknown address: the browser logs the status, and Nuxt logs the error it shows.
    if (expectNotFound && !message.text().startsWith('CSP violation')) return
    problems.push(`console error: ${message.text()}`)
  })
  page.on('pageerror', (error) => problems.push(`page error: ${error.message}`))
  page.on('requestfailed', (request) => problems.push(`request failed: ${request.url()}`))
  page.on('request', (request) => {
    const url = request.url()
    if (!url.startsWith('data:') && !url.startsWith('blob:') && new URL(url).origin !== origin) {
      problems.push(`request to another origin: ${url}`)
    }
  })

  for (const path of ['/', '/en-US', '/de-DE']) {
    const response = await page.goto(at(path), { waitUntil: 'networkidle' })
    if (response?.status() !== 200) problems.push(`${path} answered ${response?.status()}`)
    if (path === '/') continue
    const header = response?.headers()['content-security-policy'] ?? ''
    if (!header.includes("script-src 'self'") || !header.includes("'sha256-"))
      problems.push(`${path}: the policy has no script hashes`)
    // The structured data is a data block. It must be there, parse, hold no placeholder and name
    // addresses of this site, and the policy must not report it.
    const data = await page.locator('script[type="application/ld+json"]').first().textContent()
    try {
      const graph = JSON.parse(data ?? '')['@graph'] as { url: string }[]
      if (!graph.every((item) => item.url === at(path)))
        problems.push(`${path}: the structured data does not name ${at(path)}`)
    } catch {
      problems.push(`${path}: the structured data is missing or no JSON`)
    }
    const canonical = await page.locator('link[rel="canonical"]').getAttribute('href')
    if (canonical !== at(path)) problems.push(`${path}: the canonical link is ${canonical}, want ${at(path)}`)
  }

  // The settings of the running image: the page reads /site-config.json after it has loaded and
  // shows the legal links and the addresses of the documentation and the repository.
  await page.goto(at('/en-US'), { waitUntil: 'networkidle' })
  for (const [name, href] of [
    ['Imprint', process.env.IMPRINT_URL],
    ['Privacy', process.env.PRIVACY_URL],
  ]) {
    if (!href) continue
    const link = page.getByRole('navigation', { name: 'Legal' }).getByRole('link', { name })
    await link.waitFor({ timeout: 10_000 })
    if ((await link.getAttribute('href')) !== href)
      problems.push(`the ${name} link does not point to ${href}`)
    if ((await link.getAttribute('rel')) !== 'noopener noreferrer')
      problems.push(`the ${name} link has no rel`)
  }
  const repository = process.env.REPOSITORY_URL
  if (repository) {
    const repositoryLink = page.getByRole('banner').getByRole('link', { name: 'Source repository on GitHub' })
    const href = await repositoryLink.getAttribute('href')
    if (href !== repository) problems.push(`the repository link is ${href}, want ${repository}`)
  }

  // The menus must open without a policy violation: no inline style may be injected.
  await page.getByRole('button', { name: 'Language: English' }).click()
  await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
  await page.waitForURL(`**${base}/de-DE`)
  await page.getByRole('heading', { level: 1, name: german.hero.title }).waitFor({ timeout: 10_000 })
  await page.getByRole('button', { name: /^Darstellung/ }).click()
  await page.getByRole('menuitemradio', { name: 'Dunkel' }).click()
  await page.locator('html.dark').waitFor({ timeout: 5_000 })

  // The picture of the product loads in both themes.
  const loaded = await page.evaluate(() =>
    Promise.all(
      [...document.images].map(async (image) => {
        await image.decode().catch(() => undefined)
        return image.naturalWidth > 0
      }),
    ),
  )
  if (loaded.length === 0 || !loaded.every(Boolean)) problems.push('a picture did not load')

  expectNotFound = true
  const missing = await page.goto(at('/no-such-page'), { waitUntil: 'networkidle' })
  if (missing?.status() !== 404) problems.push(`/no-such-page answered ${missing?.status()}, want 404`)
  await page.getByRole('heading', { level: 1 }).waitFor({ timeout: 10_000 })
  // The menus of the 404 page open without a violation too.
  await page
    .getByRole('banner')
    .getByRole('button', { name: /^(Language|Sprache)/ })
    .click()
  await page.getByRole('menuitemradio').first().waitFor({ timeout: 5_000 })
  await page.keyboard.press('Escape')
  await page
    .getByRole('banner')
    .getByRole('button', { name: /^(Theme|Darstellung)/ })
    .click()
  await page.getByRole('menuitemradio').first().waitFor({ timeout: 5_000 })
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
