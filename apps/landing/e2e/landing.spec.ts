// SPDX-License-Identifier: Elastic-2.0

import { existsSync, readFileSync } from 'node:fs'
import AxeBuilder from '@axe-core/playwright'
import { expect, test as base, type Page } from '@playwright/test'
import { expectSiteFooter, holdScripts } from '../../app/e2e/site-footer.ts'

// The build of the suite uses the default addresses of shared/settings.ts.
const docs = 'https://docs.windkraft.dev'
const repository = 'https://github.com/ostendorf-cloud/windkraft'

// Every test fails on a console error, a page error or a request to another origin.
const test = base.extend({
  page: async ({ page, baseURL }, use) => {
    const problems: string[] = []
    page.on('console', (message) => {
      if (message.type() !== 'error') return
      // The page of an unknown address: the browser logs the status 404, and Nuxt logs the error it shows.
      if (page.url().endsWith('/no-such-page')) return
      problems.push(message.text())
    })
    page.on('pageerror', (error) => problems.push(error.message))
    page.on('request', (request) => {
      const url = request.url()
      if (
        !url.startsWith('data:') &&
        !url.startsWith('blob:') &&
        new URL(url).origin !== new URL(baseURL!).origin
      )
        problems.push(`request to another origin: ${url}`)
    })
    await use(page)
    expect(problems).toEqual([])
  },
})

const activityFile = new URL('../.tmp/activity.json', import.meta.url)
const activity: { mergedPullRequests?: number; repositories?: number } = existsSync(activityFile)
  ? JSON.parse(readFileSync(activityFile, 'utf8').trim() || '{}')
  : {}
const hasActivity = Boolean(activity.mergedPullRequests || activity.repositories)

const pages = [
  {
    locale: 'en-US',
    heading: 'State an idea. Approve one concept. Get merged pull requests.',
    activityHeading: 'What Windkraft has merged',
    activityLabels: [
      'Pull requests merged from windkraft/* branches in public repositories',
      'Public repositories with those merges',
    ],
    sections: [
      'From your idea to merged pull requests',
      'One server, several runners and accounts',
      'See what your agents use and what holds them up',
      'What else it does',
      'Set up Windkraft',
      'Windkraft next to other tools',
      'Send it a first task',
    ],
    estimate: 'The cost is an estimate',
    links: ['Add a host', 'Read what is verified', 'Read about usage and budgets'],
  },
  {
    locale: 'de-DE',
    heading: 'Von der Idee zum gemergten Pull Request',
    activityHeading: 'Was Windkraft gemergt hat',
    activityLabels: [
      'Gemergte Pull Requests aus windkraft/*-Branches in öffentlichen Repositories',
      'Öffentliche Repositories mit diesen Merges',
    ],
    sections: [
      'Was du entscheidest und was die Agenten übernehmen',
      'Ein Server, mehrere Runner und Konten',
      'Verbrauch und Wartezeiten deiner Agenten',
      'Was Windkraft noch kann',
      'So richtest du Windkraft ein',
      'Windkraft und andere Tools',
      'Die erste Aufgabe anlegen',
    ],
    estimate: 'Die Kosten sind geschätzt',
    links: ['Host hinzufügen', 'Was genau geprüft ist', 'Mehr zu Verbrauch und Budgets'],
  },
]

// The pictures in the order of the page, one for each theme: the hero, the runners and the usage.
const pictures = 5
const requestedPictures = (page: Page) => {
  const urls: string[] = []
  page.on('request', (request) => {
    if (request.url().includes('/screenshots/')) urls.push(request.url())
  })
  return urls
}

// Scrolls the page down step by step, as a reader does, so every lazy picture comes near once.
async function readToTheEnd(page: Page) {
  const height = await page.evaluate(() => document.documentElement.scrollHeight)
  for (let top = 0; top <= height; top += 400) {
    await page.evaluate((y) => window.scrollTo({ top: y, behavior: 'instant' }), top)
    await page.waitForTimeout(30)
  }
  await page.waitForLoadState('networkidle')
}

for (const { locale, heading, activityHeading, activityLabels, sections, estimate, links } of pages) {
  test.describe(locale, () => {
    test('renders one h1, the landmarks and the sections', async ({ page }) => {
      await page.goto(`/${locale}`)
      await expect(page.locator('html')).toHaveAttribute('lang', locale)
      await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1)
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(heading)
      await expect(page.getByRole('banner')).toBeVisible()
      await expect(page.getByRole('main')).toBeVisible()
      await expect(page.getByRole('contentinfo')).toBeVisible()
      // How it works, the runners, the usage, the features, the setup, the comparison and the closing
      // call to action.
      await expect(page.getByRole('heading', { level: 2 })).toHaveText(
        hasActivity ? [activityHeading, ...sections] : sections,
      )
      await expect(
        page.getByRole('listitem').filter({ has: page.getByRole('heading', { level: 3 }) }),
      ).not.toHaveCount(0)
    })

    test('prerenders available activity figures without a cross-origin request', async ({ page }) => {
      const response = await page.goto(`/${locale}`)
      const section = page.getByRole('region', { name: activityHeading })
      if (!hasActivity) {
        await expect(section).toHaveCount(0)
        return
      }
      const html = await response!.text()
      expect(html).toContain(activityHeading)
      const values = [activity.mergedPullRequests, activity.repositories]
      const labels = activityLabels.filter((_, index) => values[index])
      await expect(section.locator('dt')).toHaveText(labels)
      await expect(section.locator('dd')).toHaveText(
        values
          .filter((count): count is number => count !== undefined && count > 0)
          .map((count) => {
            const rounded = count >= 10 ? Math.floor(count / 10) * 10 : count
            return new Intl.NumberFormat(locale).format(rounded) + (count >= 10 ? '+' : '')
          }),
      )
    })

    test('shows the five steps from an idea and says what is planned', async ({ page }) => {
      await page.goto(`/${locale}`)
      const flow = page.locator('section[aria-labelledby="flow"]')
      await expect(flow.locator('ol').first().getByRole('listitem')).toHaveCount(5)
      // The steps of the default workflow are part of this section.
      await expect(flow.locator('ol').nth(1).getByRole('listitem')).toHaveCount(11)
      await expect(flow.getByText(/Release/)).toContainText(locale === 'en-US' ? 'planned' : 'geplant')
    })

    test('names the two subscriptions that work and claims no open source', async ({ page }) => {
      await page.goto(`/${locale}`)
      const hero = page.locator('section.hero')
      await expect(hero).toContainText('Claude')
      await expect(hero).toContainText('Codex')
      await expect(hero).not.toContainText('Antigravity')
      await expect(page.locator('body')).not.toContainText(/open source/i)
    })

    test('names the four programs and says that the cost is an estimate', async ({ page }) => {
      await page.goto(`/${locale}`)
      const runners = page.locator('section[aria-labelledby="runners"]')
      for (const program of ['Claude Code', 'Codex', 'Antigravity', 'OpenCode']) {
        await expect(runners.getByText(program, { exact: true })).toBeVisible()
      }
      await expect(page.locator('section[aria-labelledby="usage"]')).toContainText(estimate)
      await expect(page.locator('section[aria-labelledby="usage"]')).toContainText(
        locale === 'de-DE' ? 'wartet sie vor dem nächsten Lauf' : 'waits before the next run',
      )
    })

    test('links the runners and the usage to the documentation in its language', async ({ page }) => {
      await page.goto(`/${locale}`)
      const prefix = locale === 'en-US' ? '' : `/${locale}`
      const targets = [
        '/guides/add-a-host-with-one-command',
        '/reference/agent-programs',
        '/guides/usage-and-budgets',
      ]
      for (const [index, name] of links.entries()) {
        await expect(page.getByRole('main').getByRole('link', { name })).toHaveAttribute(
          'href',
          `${docs}${prefix}${targets[index]}`,
        )
      }
    })

    test('loads only the pictures of the shown theme', async ({ page }) => {
      await page.emulateMedia({ colorScheme: 'light' })
      const requested = requestedPictures(page)
      await page.goto(`/${locale}`)
      await readToTheEnd(page)
      expect(requested.filter((url) => !url.includes('-light-'))).toEqual([])
      expect(new Set(requested).size).toBe(pictures)
    })

    test('loads pictures that fit their place on a screen with twice the pixels', async ({ browser }) => {
      const context = await browser.newContext({
        baseURL: test.info().project.use.baseURL,
        viewport: { width: 1440, height: 900 },
        deviceScaleFactor: 2,
        colorScheme: 'light',
      })
      const page = await context.newPage()
      const requested = requestedPictures(page)
      await page.goto(`/${locale}`)
      await readToTheEnd(page)
      const widths = Object.fromEntries(
        requested.map((url) => {
          const [, view, width] = /\/screenshots\/(.+?)-(?:en-US|de-DE)-light-(\d+)\.webp/.exec(url)!
          return [view, Number(width)]
        }),
      )
      // Two pictures side by side are half as wide, so the normal size is enough for them.
      expect(widths).toEqual({ task: 2560, runners: 2560, usage: 2560, limits: 1280, 'hold-ups': 1280 })
      await context.close()
    })

    test('loads the pictures of the usage only near them', async ({ page }) => {
      await page.setViewportSize({ width: 1440, height: 900 })
      const requested = requestedPictures(page)
      await page.goto(`/${locale}`, { waitUntil: 'networkidle' })
      expect(requested.filter((url) => /\/(usage|limits|hold-ups)-/.test(url))).toEqual([])
    })

    test('has the head of a page that search engines read', async ({ page }) => {
      await page.goto(`/${locale}`)
      await expect(page).toHaveTitle(/Windkraft/)
      await expect(page.locator('meta[name="description"]')).toHaveAttribute('content', /.{40,}/)
      await expect(page.locator('link[rel="canonical"]')).toHaveAttribute(
        'href',
        `https://windkraft.dev/${locale}`,
      )
      await expect(page.locator('link[rel="alternate"][hreflang]')).toHaveCount(3)
      await expect(page.locator('meta[property="og:image"]')).toHaveAttribute(
        'content',
        `https://windkraft.dev/og/og-${locale}.png`,
      )
      await expect(page.locator('meta[property="og:image:width"]')).toHaveAttribute('content', '1200')
      await expect(page.locator('meta[property="og:image:height"]')).toHaveAttribute('content', '630')
      await expect(page.locator('meta[name="twitter:card"]')).toHaveAttribute(
        'content',
        'summary_large_image',
      )
      // The structured data names the site and the software.
      const data = JSON.parse((await page.locator('script[type="application/ld+json"]').textContent()) ?? '')
      expect(data['@graph'].map((item: { '@type': string }) => item['@type'])).toEqual([
        'WebSite',
        'SoftwareApplication',
      ])
      // The picture is a file of the site.
      const picture = await page.request.get(`/og/og-${locale}.png`)
      expect(picture.status()).toBe(200)
      expect(picture.headers()['content-type']).toBe('image/png')
      // The text is in the HTML of the build, not made by a script.
      const html = await (await page.request.get(`/${locale}`)).text()
      expect(html).toContain(heading)
    })

    test('links to the settings, not to a fixed address', async ({ page }) => {
      await page.goto(`/${locale}`)
      const prefix = locale === 'en-US' ? '' : `/${locale}`
      const start = page
        .getByRole('main')
        .getByRole('link', { name: /Get started|Erste Schritte/ })
        .first()
      await expect(start).toHaveAttribute('href', `${docs}${prefix}/getting-started`)
      await expect(
        page.getByRole('banner').getByRole('link', { name: /Documentation|Dokumentation/ }),
      ).toHaveAttribute('href', `${docs}${prefix}`)
      await expect(page.getByRole('banner').getByRole('link', { name: /GitHub/ })).toHaveAttribute(
        'href',
        repository,
      )
      await expect(
        page.getByRole('main').getByRole('link', { name: /security model|Sicherheitsmodell/i }),
      ).toHaveAttribute('href', `${docs}${prefix}/concepts/security-model`)
      await expect(
        page.getByRole('contentinfo').getByRole('link', { name: /License|Lizenz/ }),
      ).toHaveAttribute('href', `${repository}/blob/main/LICENSE`)
    })

    test('says a hosted service is planned, with no date and no form', async ({ page }) => {
      await page.goto(`/${locale}`)
      await expect(
        page.getByText(/hosted service is planned|gehosteter Dienst ist geplant/).first(),
      ).toBeVisible()
      await expect(page.locator('form, input')).toHaveCount(0)
    })

    for (const scheme of ['light', 'dark'] as const) {
      test(`has no accessibility finding in ${scheme} at desktop and phone width`, async ({ page }) => {
        await page.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' })
        for (const width of [1440, 360]) {
          await page.setViewportSize({ width, height: 900 })
          await page.goto(`/${locale}`)
          await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
          const result = await new AxeBuilder({ page }).analyze()
          expect(
            result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`),
          ).toEqual([])
        }
      })
    }

    test('has no horizontal scroll at 360 pixels', async ({ page }) => {
      await page.setViewportSize({ width: 360, height: 780 })
      await page.goto(`/${locale}`)
      await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
      expect(overflow).toBeLessThanOrEqual(0)
    })

    test('has no horizontal scroll at 360 pixels for every way to run Windkraft', async ({ page }) => {
      await page.setViewportSize({ width: 360, height: 780 })
      await page.goto(`/${locale}`, { waitUntil: 'networkidle' })
      const ways = page
        .locator('section[aria-labelledby="setup"]')
        .getByRole('tablist')
        .first()
        .getByRole('tab')
      await expect(ways).toHaveCount(3)
      await expect(page.locator('body')).not.toContainText(/mise install|task up/)
      for (const way of await ways.all()) {
        await way.click()
        await expect(way).toHaveAttribute('aria-selected', 'true')
        const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
        expect(overflow, (await way.textContent()) ?? '').toBeLessThanOrEqual(0)
      }
    })

    test('sets width and height on every picture, so nothing shifts', async ({ page }) => {
      await page.goto(`/${locale}`)
      const sizes = await page
        .locator('img')
        .evaluateAll((images) =>
          images.map((image) => [
            image.getAttribute('width'),
            image.getAttribute('height'),
            image.getAttribute('alt'),
          ]),
        )
      expect(sizes.length).toBe(2 * pictures)
      for (const [width, height, alt] of sizes) {
        expect(Number(width)).toBeGreaterThan(0)
        expect(Number(height)).toBeGreaterThan(0)
        expect(alt?.length).toBeGreaterThan(20)
      }
    })
  })
}

async function openHydrated(page: Page, url: string) {
  await page.goto(url, { waitUntil: 'networkidle' })
}

const themeButton = (page: Page) =>
  page.getByRole('banner').getByRole('button', { name: 'Theme', exact: true })

async function expectThemeIcon(page: Page, choice: 'light' | 'dark' | 'system') {
  const icon = { light: 'sun', dark: 'moon', system: 'monitor' }[choice]
  const visible = themeButton(page).locator('svg:visible')
  await expect(visible).toHaveCount(1)
  await expect(visible).toHaveClass(new RegExp('lucide-' + icon + '\\b'))
}

test('@footer the language control is the flag named for the current locale and switching keeps the page', async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 780 })
  const warnings: string[] = []
  page.on('console', (message) => {
    if (/hydrat/i.test(message.text())) warnings.push(message.text())
  })
  const run = await holdScripts(page, '/de-DE')
  await expectSiteFooter(page, 'Version der Startseite')
  // Before the application runs: the server rendered the flag and the name of the locale.
  const german = page.getByRole('banner').getByRole('button', { name: 'Sprache: Deutsch' })
  await expect(german).toBeVisible()
  await expect(german.locator('svg[aria-hidden="true"]')).toHaveCount(1)
  await expect(german.locator('svg rect[fill="#dd0000"]')).toHaveCount(1)
  await run()
  await expectSiteFooter(page, 'Version der Startseite')

  await german.click()
  await page.getByRole('menuitemradio', { name: 'English' }).click()
  await expect(page).toHaveURL(/\/en-US$/)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(pages[0]!.heading)
  await expectSiteFooter(page, 'Landing page version')
  const english = page.getByRole('banner').getByRole('button', { name: 'Language: English' })
  await expect(english).toBeVisible()
  await english.click()
  await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
  await expect(page).toHaveURL(/\/de-DE$/)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(pages[1]!.heading)
  await expect(page.getByRole('banner').getByRole('button', { name: 'Sprache: Deutsch' })).toBeVisible()
  await expectSiteFooter(page, 'Version der Startseite')
  expect(warnings).toEqual([])
})

test('the language list marks the current language and names each language in its own words', async ({
  page,
}) => {
  await openHydrated(page, '/en-US')
  await page.getByRole('banner').getByRole('button', { name: 'Language: English' }).click()
  await expect(page.getByRole('menuitemradio', { name: 'English' })).toBeChecked()
  await expect(page.getByRole('menuitemradio', { name: 'Deutsch' })).not.toBeChecked()
})

for (const choice of ['light', 'dark', 'system'] as const) {
  test(`the color mode control shows the icon of the stored choice ${choice} before the first script`, async ({
    page,
  }) => {
    await page.addInitScript(
      ([key, value]) =>
        value === 'system' ? localStorage.removeItem(key!) : localStorage.setItem(key!, value!),
      ['ui-color-mode', choice],
    )
    const run = await holdScripts(page, '/en-US')
    await expectThemeIcon(page, choice)
    await run()
    // The application agrees: same icon and selected menu item.
    await expectThemeIcon(page, choice)
    const name = { light: 'Light', dark: 'Dark', system: 'System' }[choice]
    await themeButton(page).click()
    await expect(page.getByRole('menuitemradio', { name })).toBeChecked()
  })
}

test('the color mode control updates at once, changes the page and the picture, and survives a reload', async ({
  page,
}) => {
  await page.emulateMedia({ colorScheme: 'light' })
  await openHydrated(page, '/en-US')
  const html = page.locator('html')
  // The address in the markup: a lazy picture further down has not been loaded yet.
  const visiblePictures = () =>
    page.locator('img:visible').evaluateAll((images) => images.map((i) => i.getAttribute('src')))
  await expectThemeIcon(page, 'system')
  await expect(html).not.toHaveClass(/dark/)
  const light = await visiblePictures()
  expect(light).toHaveLength(pictures)
  expect(light.every((src) => src?.includes('-light-'))).toBe(true)

  const choose = async (name: string) => {
    await themeButton(page).click()
    await page.getByRole('menuitemradio', { name }).click()
  }

  await choose('Dark')
  await expect(html).toHaveClass(/dark/)
  await expectThemeIcon(page, 'dark')
  const dark = await visiblePictures()
  expect(dark).toHaveLength(pictures)
  expect(dark.every((src) => src?.includes('-dark-'))).toBe(true)

  const run = await holdScripts(page, '/en-US')
  await expectThemeIcon(page, 'dark')
  await run()
  await expect(html).toHaveClass(/dark/)

  await choose('Light')
  await expectThemeIcon(page, 'light')
  await expect(html).not.toHaveClass(/dark/)

  await choose('System')
  await expectThemeIcon(page, 'system')
  await expect(html).not.toHaveClass(/dark/)
})

test('the color mode menu lists light, dark and system and marks the current one', async ({ page }) => {
  await openHydrated(page, '/en-US')
  await themeButton(page).click()
  await expect(page.getByRole('menuitemradio', { name: 'System' })).toBeChecked()
  await expect(page.getByRole('menuitemradio')).toHaveCount(3)
})

async function checkHeader(page: Page, locale: string, width: number) {
  const banner = page.getByRole('banner')
  const english = locale === 'en-US'
  const home = banner.getByRole('link', { name: english ? /to the top/ : /Seitenanfang/ })
  const documentation = banner.getByRole('link', {
    name: english ? 'Documentation' : 'Dokumentation',
    exact: true,
  })
  const language = banner.getByRole('button', { name: english ? 'Language: English' : 'Sprache: Deutsch' })
  const theme = banner.getByRole('button', { name: english ? /^Theme/ : /^Darstellung/ })
  const github = banner.getByRole('link', { name: /GitHub/ })
  await expect(home).toHaveAttribute('href', '/' + locale)
  await expect(documentation).toHaveCount(1)
  await expect(documentation).toHaveAttribute('href', docs + (english ? '' : '/' + locale))
  await expect(github).toHaveAttribute('href', repository)

  const bounds = await home.evaluate((link) => {
    const { left, top, height } = link.getBoundingClientRect()
    return {
      left,
      center: top + height / 2,
      gap: parseFloat(getComputedStyle(link.parentElement!).columnGap),
    }
  })
  await home.focus()
  let right = bounds.left
  for (const item of [home, documentation, language, theme, github]) {
    if (item !== home) await page.keyboard.press('Tab')
    await expect(item).toBeFocused()
    const box = await item.evaluate((element) => {
      const rect = element.getBoundingClientRect()
      return {
        left: rect.left,
        right: rect.right,
        center: rect.top + rect.height / 2,
        clipped: element.scrollWidth > element.clientWidth,
      }
    })
    expect(box.left).toBeGreaterThanOrEqual(right)
    if (item === documentation) expect(box.left - right).toBeLessThanOrEqual(bounds.gap + 1)
    expect(box.center).toBeCloseTo(bounds.center, 0)
    expect(box.clipped).toBe(false)
    right = box.right
  }
  await expect(documentation.locator('svg')).toBeVisible()
  await expect(documentation.locator('span')).toBeVisible({ visible: width > 360 })
  expect(width - right).toBeCloseTo(bounds.left, 0)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
}

for (const { locale } of pages) {
  for (const width of [1440, 360]) {
    for (const colorScheme of ['light', 'dark'] as const) {
      test(`Docs beside Home in ${locale} at ${width} in ${colorScheme}`, async ({ page }) => {
        await page.setViewportSize({ width, height: 800 })
        await page.emulateMedia({ colorScheme })
        await openHydrated(page, '/' + locale)
        await checkHeader(page, locale, width)
      })
    }
  }
}

test('the system theme follows the preference of the browser', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.goto('/de-DE')
  await expect(page.locator('html')).toHaveClass(/dark/)
})

for (const path of ['', '/imprint', '/privacy']) {
  test(`leads ${path || '/'} to the stored language, then that of the browser, else to English`, async ({
    browser,
    baseURL,
  }) => {
    for (const [locale, stored, expected] of [
      ['de-DE', '', 'de-DE'],
      ['fr-FR', '', 'en-US'],
      ['de-DE', 'en-US', 'en-US'],
    ] as const) {
      const context = await browser.newContext({ locale, baseURL })
      const page = await context.newPage()
      if (stored) {
        await page.goto('/robots.txt')
        await page.evaluate((code) => localStorage.setItem('ui-locale', code), stored)
      }
      await page.goto(path || '/')
      await expect(page).toHaveURL(`${baseURL}/${expected}${path}`)
      await context.close()
    }
  })

  test(`${path || '/'} links both languages without a script`, async ({ browser, baseURL }) => {
    const context = await browser.newContext({ javaScriptEnabled: false, baseURL })
    const page = await context.newPage()
    await page.goto(path || '/')
    await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1)
    await expect(page.getByRole('link', { name: 'Deutsch' })).toHaveAttribute('href', `/de-DE${path}`)
    await expect(page.getByRole('link', { name: 'English' })).toHaveAttribute('href', `/en-US${path}`)
    await expect(page.locator('meta[name="robots"]')).toHaveAttribute('content', /noindex/)
    await context.close()
  })
}

const legalPages = [
  {
    locale: 'en-US',
    imprint: 'Imprint',
    privacy: 'Privacy policy',
    dispute: 'dispute resolution proceedings',
    contract: 'A data processing agreement is in place with Cloudflare.',
  },
  {
    locale: 'de-DE',
    imprint: 'Impressum',
    privacy: 'Datenschutzerklärung',
    dispute: 'Streitbeilegungsverfahren',
    contract: 'Mit Cloudflare besteht ein Vertrag über Auftragsverarbeitung.',
  },
]

for (const { locale, dispute, contract, ...titles } of legalPages) {
  test(`the imprint in ${locale} names the operator and holds the note on dispute resolution`, async ({
    page,
  }) => {
    // The text is in the HTML of the build, not made by a script.
    expect(await (await page.request.get(`/${locale}/imprint`)).text()).toContain(dispute)
    await openHydrated(page, `/${locale}/imprint`)
    await expect(page.getByRole('main')).toContainText('Erika Beispiel')
    await expect(page.getByRole('main')).toContainText(dispute)
  })

  test(`the privacy page in ${locale} names the operator, the contract with Cloudflare and no hosting provider`, async ({
    page,
  }) => {
    await openHydrated(page, `/${locale}/privacy`)
    await expect(page.getByRole('main')).toContainText('Erika Beispiel')
    await expect(page.getByRole('main')).toContainText(contract)
    await expect(page.getByRole('main')).not.toContainText('Hetzner')
  })

  for (const path of ['imprint', 'privacy'] as const) {
    test(`${locale}/${path} has its head, no accessibility finding and no horizontal scroll`, async ({
      page,
    }) => {
      for (const colorScheme of ['light', 'dark'] as const) {
        await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' })
        for (const width of [1440, 360]) {
          await page.setViewportSize({ width, height: 800 })
          await openHydrated(page, `/${locale}/${path}`)
          await expect(page.getByRole('heading', { level: 1 })).toHaveText(titles[path])
          await expect(page.locator('link[rel="canonical"]')).toHaveAttribute(
            'href',
            `https://windkraft.dev/${locale}/${path}`,
          )
          expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
          const { violations } = await new AxeBuilder({ page }).analyze()
          expect(violations.map((v) => v.id)).toEqual([])
        }
      }
    })
  }
}

test('the language switch stores the choice, keeps the page and sets no cookie', async ({ page }) => {
  await openHydrated(page, '/en-US/privacy')
  await page.getByRole('banner').getByRole('button', { name: 'Language: English' }).click()
  await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
  await expect(page).toHaveURL(/\/de-DE\/privacy$/)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Datenschutzerklärung')
  expect(await page.evaluate(() => localStorage.getItem('ui-locale'))).toBe('de-DE')
  expect(await page.context().cookies()).toEqual([])
})

test('an unknown address answers 404 with the page of the site', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 780 })
  const response = await page.goto('/no-such-page', { waitUntil: 'networkidle' })
  await checkHeader(page, 'en-US', 360)
  expect(response?.status()).toBe(404)
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
})

test('robots.txt and the sitemap are there', async ({ request }) => {
  const robots = await request.get('/robots.txt')
  expect(await robots.text()).toContain('Sitemap: https://windkraft.dev/sitemap.xml')
  const sitemap = await request.get('/sitemap.xml')
  expect(await sitemap.text()).toContain('<loc>https://windkraft.dev/de-DE</loc>')
})

test('works with the keyboard: the first stop skips to the content', async ({ page }) => {
  // The application writes the address it was loaded with while it starts, so an earlier key
  // press loses the fragment.
  await openHydrated(page, '/en-US')
  await page.keyboard.press('Tab')
  const skip = page.getByRole('link', { name: 'Skip to the content' })
  await expect(skip).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(/#main$/)
})

test('the install switch changes the command and the setup section, and the choice survives a reload', async ({
  page,
}) => {
  await page.goto('/en-US')
  const hero = page.locator('section.hero')
  await expect(hero.getByRole('combobox', { name: 'Way to run Windkraft' })).toHaveValue('helm')
  await expect(hero.locator('pre')).toContainText(
    'helm install windkraft oci://ghcr.io/ostendorf-cloud/charts/windkraft',
  )
  await hero.getByRole('combobox', { name: 'Way to run Windkraft' }).selectOption('runner')
  await expect(hero.locator('pre')).toContainText('windkraft-runner check')
  await expect(page.getByRole('tab', { name: 'Runner binary' })).toHaveAttribute('data-state', 'active')
  await page.reload()
  await expect(hero.getByRole('combobox', { name: 'Way to run Windkraft' })).toHaveValue('runner')
  await expect(hero.locator('pre')).toContainText('windkraft-runner run --server')
})

// The choice is stored once, on a page without the application, so a later load does not write it
// again.
async function storeWay(page: Page, way: string) {
  await page.goto('/robots.txt')
  await page.evaluate((value) => localStorage.setItem('windkraft_install_way', value), way)
}

const storedWay = (page: Page) => page.evaluate(() => localStorage.getItem('windkraft_install_way'))

for (const stored of [undefined, 'brew']) {
  test(`a choice made before the application runs takes effect with ${stored ?? 'nothing'} stored`, async ({
    page,
  }) => {
    if (stored) await storeWay(page, stored)
    const run = await holdScripts(page, '/en-US')
    const hero = page.locator('section.hero')
    const select = hero.getByRole('combobox', { name: 'Way to run Windkraft' })
    await select.selectOption('runner')
    await run()
    await expect(select).toHaveValue('runner')
    await expect(hero.locator('pre')).toContainText('windkraft-runner check')
    await expect(page.getByRole('tab', { name: 'Runner binary' })).toHaveAttribute('data-state', 'active')
    expect(await storedWay(page)).toBe('runner')
  })
}

test('a saved local install falls back to Helm', async ({ page }) => {
  await storeWay(page, 'local')
  await openHydrated(page, '/en-US')
  await expect(page.locator('section.hero').getByRole('combobox')).toHaveValue('helm')
})

test('a switch nobody touched before the application runs keeps the stored choice', async ({ page }) => {
  await storeWay(page, 'brew')
  const run = await holdScripts(page, '/en-US')
  await run()
  await expect(
    page.locator('section.hero').getByRole('combobox', { name: 'Way to run Windkraft' }),
  ).toHaveValue('brew')
  expect(await storedWay(page)).toBe('brew')
})

test('the values file has a variant with a host for each component and one with paths', async ({ page }) => {
  await openHydrated(page, '/en-US')
  const setup = page.locator('section[aria-labelledby="setup"]')
  await expect(setup.locator('pre').filter({ hasText: 'ingressHost: api.example.com' })).toBeVisible()
  await setup.getByRole('tab', { name: 'One host with paths' }).click()
  await expect(setup.locator('pre').filter({ hasText: 'ingressPath: /api' })).toBeVisible()
})

test('the comparison section has no table and links to the page of the documentation', async ({ page }) => {
  await page.goto('/en-US')
  const compare = page.locator('section[aria-labelledby="compare"]')
  await expect(compare.getByRole('table')).toHaveCount(0)
  await expect(compare.getByRole('link', { name: 'Read the comparison' })).toHaveAttribute(
    'href',
    `${docs}/getting-started/comparison`,
  )
  await page.goto('/de-DE')
  await expect(
    page.locator('section[aria-labelledby="compare"]').getByRole('link', { name: 'Zum Vergleich' }),
  ).toHaveAttribute('href', `${docs}/de-DE/getting-started/comparison`)
})
