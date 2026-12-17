import AxeBuilder from '@axe-core/playwright'
import { expect, test as base } from '@playwright/test'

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

const pages = [
  { locale: 'en-US', heading: 'Coding agents that work through your task list' },
  { locale: 'de-DE', heading: 'Coding-Agenten, die deine Aufgabenliste abarbeiten' },
]

for (const { locale, heading } of pages) {
  test.describe(locale, () => {
    test('renders one h1, the landmarks and the sections', async ({ page }) => {
      await page.goto(`/${locale}`)
      await expect(page.locator('html')).toHaveAttribute('lang', locale)
      await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1)
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(heading)
      await expect(page.getByRole('banner')).toBeVisible()
      await expect(page.getByRole('main')).toBeVisible()
      await expect(page.getByRole('contentinfo')).toBeVisible()
      // Features, how it works, self hosting and the closing call to action.
      await expect(page.getByRole('heading', { level: 2 })).toHaveCount(4)
      await expect(
        page.getByRole('listitem').filter({ has: page.getByRole('heading', { level: 3 }) }),
      ).not.toHaveCount(0)
    })

    test('has the head of a page that search engines read', async ({ page }) => {
      await page.goto(`/${locale}`)
      await expect(page).toHaveTitle(/windkraft/)
      await expect(page.locator('meta[name="description"]')).toHaveAttribute('content', /.{40,}/)
      await expect(page.locator('link[rel="canonical"]')).toHaveAttribute(
        'href',
        `https://windkraft.dev/${locale}`,
      )
      await expect(page.locator('link[rel="alternate"][hreflang]')).toHaveCount(3)
      await expect(page.locator('meta[property="og:image"]')).toHaveAttribute(
        'content',
        /^https:\/\/windkraft\.dev\/screenshots\/.*\.webp$/,
      )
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
      await expect(page.getByRole('banner').getByRole('link', { name: 'GitHub' })).toHaveAttribute(
        'href',
        repository,
      )
      await expect(
        page.getByRole('main').getByRole('link', { name: /security model|Sicherheitsmodell/i }),
      ).toHaveAttribute('href', `${docs}${prefix}/concepts/security-model`)
      await expect(
        page.getByRole('contentinfo').getByRole('link', { name: /Licence|Lizenz/ }),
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
      expect(sizes.length).toBe(2)
      for (const [width, height, alt] of sizes) {
        expect(Number(width)).toBeGreaterThan(0)
        expect(Number(height)).toBeGreaterThan(0)
        expect(alt?.length).toBeGreaterThan(20)
      }
    })
  })
}

test('the language switch keeps the page and follows the language', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 780 })
  await page.goto('/en-US')
  await page.getByRole('combobox', { name: 'Language' }).click()
  await page.getByRole('option', { name: 'Deutsch' }).click()
  await expect(page).toHaveURL(/\/de-DE$/)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(pages[1]!.heading)
  await page.getByRole('combobox', { name: 'Sprache' }).click()
  await page.getByRole('option', { name: 'English' }).click()
  await expect(page).toHaveURL(/\/en-US$/)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(pages[0]!.heading)
})

test('the theme switch changes the page and the picture, and is kept after a reload', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'light' })
  await page.goto('/en-US')
  const html = page.locator('html')
  const visiblePictures = () =>
    page.locator('img:visible').evaluateAll((images) => images.map((i) => (i as HTMLImageElement).currentSrc))
  await expect(html).not.toHaveClass(/dark/)
  const light = await visiblePictures()
  expect(light).toHaveLength(1)
  expect(light[0]).toContain('-light-')

  await page.getByRole('group', { name: 'Theme' }).getByLabel('Dark').click()
  await expect(html).toHaveClass(/dark/)
  const dark = await visiblePictures()
  expect(dark).toHaveLength(1)
  expect(dark[0]).toContain('-dark-')

  await page.reload()
  await expect(html).toHaveClass(/dark/)
  await page.getByRole('group', { name: 'Theme' }).getByLabel('System').click()
  await expect(html).not.toHaveClass(/dark/)
})

test('the system theme follows the preference of the browser', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.goto('/de-DE')
  await expect(page.locator('html')).toHaveClass(/dark/)
})

test.describe('the root address', () => {
  test.use({ locale: 'de-DE' })

  test('sends a browser in German to the German page', async ({ page }) => {
    await page.goto('/')
    await expect(page).toHaveURL(/\/de-DE$/)
  })
})

test.describe('the root address in another language', () => {
  test.use({ locale: 'fr-FR' })

  test('sends the rest to English', async ({ page }) => {
    await page.goto('/')
    await expect(page).toHaveURL(/\/en-US$/)
  })
})

test('the root page links both languages without a script', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ javaScriptEnabled: false, baseURL })
  const page = await context.newPage()
  await page.goto('/')
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('windkraft')
  await expect(page.getByRole('link', { name: 'Deutsch' })).toHaveAttribute('href', '/de-DE')
  await expect(page.getByRole('link', { name: 'English' })).toHaveAttribute('href', '/en-US')
  // The page is parsed by the browser: no inline script, no inline style, no style attribute.
  await expect(page.locator('script:not([src]), style, [style]')).toHaveCount(0)
  await expect(page.locator('meta[name="robots"]')).toHaveAttribute('content', /noindex/)
  await context.close()
})

test('an unknown address answers 404 with the page of the site', async ({ page }) => {
  const response = await page.goto('/no-such-page')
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
  await page.goto('/en-US')
  await page.keyboard.press('Tab')
  const skip = page.getByRole('link', { name: 'Skip to the content' })
  await expect(skip).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(/#main$/)
})
