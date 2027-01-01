// SPDX-License-Identifier: Elastic-2.0

// Loads the landing page from a running landing image in Chromium and fails on a
// Content-Security-Policy violation, a page error, a console error, a failed request or a request
// to another origin. The page must work with no call outside its own origin.
//
// It opens both languages, switches the language and the theme with the controls of the page, and
// opens the imprint, the privacy page and the page of an unknown address. It checks optional links before and after hydration and
// reports any nodes added or removed in the page content or footer.
//
// Usage: node scripts/image-csp.ts <site url>
import { chromium, type Page } from '@playwright/test'
import english from '../i18n/locales/en-US.json' with { type: 'json' }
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

// The settings of the running image. An unset variable is not checked, an empty one means that no
// link with these labels is in the page.
const messages = { '/en-US': english, '/de-DE': german }
type Path = keyof typeof messages
const labels = (text: typeof english): [string | undefined, string[]][] => [
  [
    process.env.LANDING_DOCS_URL,
    [
      text.hero.start,
      text.compare.link,
      text.setup.securityLink,
      text.runners.hostLink,
      text.runners.programsLink,
      text.usage.link,
      text.footer.docs,
      text.footer.security,
    ],
  ],
  [
    process.env.REPOSITORY_URL,
    [text.nav.repository, text.hero.source, text.footer.github, text.footer.licenseLink],
  ],
  [process.env.IMPRINT_URL, [text.footer.imprint]],
  [process.env.PRIVACY_URL, [text.footer.privacy]],
]

const problems: string[] = []

/** Compares the links of the page with the settings: a set address has its links, an empty one none. */
async function checkLinks(page: Page, path: Path, when: string) {
  const links = await page.locator('a').evaluateAll((all) =>
    all.map((a) => ({
      name: (a.getAttribute('aria-label') ?? a.textContent ?? '').trim(),
      href: a.getAttribute('href') ?? '',
    })),
  )
  for (const [address, names] of labels(messages[path])) {
    if (address === undefined) continue
    for (const name of names) {
      const found = links.filter((link) => link.name.startsWith(name))
      if (address === '' && found.length > 0)
        problems.push(`${path} ${when}: the link ${name} is there without an address`)
      if (address !== '' && !found.some((link) => link.href.startsWith(address)))
        problems.push(`${path} ${when}: no link ${name} to ${address}`)
    }
  }
}
const browser = await chromium.launch()
try {
  // The HTML as the file server sends it: no script runs.
  const plain = await browser.newPage({ javaScriptEnabled: false })
  for (const path of Object.keys(messages) as Path[]) {
    await plain.goto(at(path))
    await checkLinks(plain, path, 'before hydration')
  }
  await plain.close()

  const page = await browser.newPage()
  let expectNotFound = false
  await page.addInitScript(() => {
    document.addEventListener('securitypolicyviolation', (event) => {
      console.error(`CSP violation: ${event.violatedDirective} ${event.blockedURI}`)
    })
  })
  // Vue must adopt the HTML of the file server as it is. The document turns interactive before the
  // deferred scripts run, so the observer sees every node that hydration adds or removes.
  await page.addInitScript(() => {
    const changes: string[] = []
    Object.assign(window, { hydrationChanges: changes })
    document.addEventListener('readystatechange', () => {
      if (document.readyState !== 'interactive') return
      const observer = new MutationObserver((records) => {
        for (const { target, addedNodes, removedNodes } of records)
          changes.push(`${target.nodeName} +${addedNodes.length} -${removedNodes.length}`)
      })
      for (const part of document.querySelectorAll('main, footer'))
        observer.observe(part, { childList: true, subtree: true })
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
    await checkLinks(page, path as Path, 'after hydration')
    const changes = await page.evaluate(
      () => (window as unknown as { hydrationChanges: string[] }).hydrationChanges,
    )
    if (changes.length > 0) problems.push(`${path}: hydration changed the page: ${changes.join(', ')}`)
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

  // The file server writes the configured addresses into the HTML before serving the page.
  await page.goto(at('/en-US'), { waitUntil: 'networkidle' })
  for (const [name, href] of [
    [english.footer.imprint, process.env.IMPRINT_URL],
    [english.footer.privacy, process.env.PRIVACY_URL],
  ]) {
    if (!href) continue
    const link = page.getByRole('navigation', { name: english.footer.legalLabel }).getByRole('link', { name })
    await link.waitFor({ timeout: 10_000 })
    if ((await link.getAttribute('href')) !== href)
      problems.push(`the ${name} link does not point to ${href}`)
    if ((await link.getAttribute('rel')) !== 'noopener noreferrer')
      problems.push(`the ${name} link has no rel`)
  }
  const repository = process.env.REPOSITORY_URL
  if (repository) {
    const repositoryLink = page.getByRole('banner').getByRole('link', { name: english.nav.repository })
    const href = await repositoryLink.getAttribute('href')
    if (href !== repository) problems.push(`the repository link is ${href}, want ${repository}`)
  }

  // The imprint and the privacy page. With an operator they hold his name and the imprint holds the
  // note on dispute resolution. Without a name they show one sentence, which comes after the mount.
  const operator = process.env.OPERATOR_NAME
  if (operator !== undefined) {
    for (const [locale, text, dispute] of [
      ['/en-US', english, 'dispute resolution proceedings'],
      ['/de-DE', german, 'Streitbeilegungsverfahren'],
    ] as const) {
      for (const name of ['imprint', 'privacy'] as const) {
        const path = `${locale}/${name}`
        const response = await page.goto(at(path), { waitUntil: 'networkidle' })
        if (response?.status() !== 200) problems.push(`${path} answered ${response?.status()}`)
        if ((await page.content()).includes('__ss_')) problems.push(`${path}: a placeholder is left`)
        const main = await page.locator('main').innerText()
        const wanted = operator ? [operator, ...(name === 'imprint' ? [dispute] : [])] : [text.legal.missing]
        for (const part of wanted) if (!main.includes(part)) problems.push(`${path}: the page lacks ${part}`)
        if (!operator && main.includes(dispute)) problems.push(`${path}: legal text without an operator`)
        const changes = await page.evaluate(
          () => (window as unknown as { hydrationChanges: string[] }).hydrationChanges,
        )
        if (operator && changes.length > 0)
          problems.push(`${path}: hydration changed the page: ${changes.join(', ')}`)
      }
    }
    await page.goto(at('/en-US'), { waitUntil: 'networkidle' })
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
