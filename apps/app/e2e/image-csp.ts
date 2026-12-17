// Loads the login page from a running app image in Chromium and fails on a
// Content-Security-Policy violation or a console error. The call to the API
// may fail, because the check runs against whatever the server answers.
//
// Usage: node e2e/image-csp.ts <app url>
import { chromium } from '@playwright/test'

const appUrl = process.argv[2]
if (!appUrl) {
  console.error('usage: node e2e/image-csp.ts <app url>')
  process.exit(2)
}

const problems: string[] = []
const browser = await chromium.launch()
try {
  const page = await browser.newPage()
  const config = await (await page.request.get(new URL('/config.json', appUrl).href)).json()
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

  const response = await page.goto(new URL('/en-US/login', appUrl).href, { waitUntil: 'networkidle' })
  if (response?.status() !== 200) problems.push(`/en-US/login answered ${response?.status()}`)
  const header = response?.headers()['content-security-policy'] ?? ''
  if (!header.includes("script-src 'self' 'sha256-")) problems.push('the policy has no script hashes')
} finally {
  await browser.close()
}

if (problems.length > 0) {
  for (const problem of problems) console.error(`image-csp: ${problem}`)
  process.exit(1)
}
console.log('image-csp: no policy violation and no console error')
