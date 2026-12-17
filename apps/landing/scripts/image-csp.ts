// Loads the landing page from a running landing image in Chromium and fails on a
// Content-Security-Policy violation, a page error, a console error, a failed request or a request
// to another origin. The page must work with no call outside its own origin.
//
// It opens both languages, switches the language and the theme with the controls of the page, and
// opens the page of an unknown address.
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
    const response = await page.goto(new URL(path, siteUrl).href, { waitUntil: 'networkidle' })
    if (response?.status() !== 200) problems.push(`${path} answered ${response?.status()}`)
    if (path === '/') continue
    const header = response?.headers()['content-security-policy'] ?? ''
    if (!header.includes("script-src 'self'") || !header.includes("'sha256-"))
      problems.push(`${path}: the policy has no script hashes`)
  }

  // The language switch and the theme switch run scripts and load a message file.
  await page.goto(new URL('/en-US', siteUrl).href, { waitUntil: 'networkidle' })
  // The menus must open without a policy violation: no inline style may be injected.
  await page.getByRole('button', { name: 'Language: English' }).click()
  await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
  await page.waitForURL(/\/de-DE$/)
  await page.getByRole('heading', { level: 1, name: /Coding-Agenten/ }).waitFor({ timeout: 10_000 })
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
  const missing = await page.goto(new URL('/no-such-page', siteUrl).href, { waitUntil: 'networkidle' })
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
