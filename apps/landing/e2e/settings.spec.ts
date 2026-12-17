import AxeBuilder from '@axe-core/playwright'
import { expect, test } from '@playwright/test'
import { configured, configuredPort } from './configured'

// The settings of the running image: the page reads /site-config.json after it has loaded.

const configuredUrl = `http://127.0.0.1:${configuredPort}`

test.describe('without settings', () => {
  test('shows no imprint and no privacy link and keeps the addresses of the build', async ({ page }) => {
    const problems: string[] = []
    page.on('console', (message) => message.type() === 'error' && problems.push(message.text()))
    // Wait for the request of the settings, so the page had its chance to show a link.
    const settings = page.waitForResponse((response) => response.url().endsWith('/site-config.json'))
    await page.goto('/en-US')
    await settings
    await expect(page.getByRole('contentinfo')).toBeVisible()
    await expect(page.getByRole('navigation', { name: 'Legal' })).toHaveCount(0)
    await expect(page.getByRole('banner').getByRole('link', { name: 'GitHub' })).toHaveAttribute(
      'href',
      'https://github.com/ostendorf-cloud/windkraft',
    )
    expect(problems).toEqual([])
  })
})

for (const [locale, nav, imprint, privacy, docsPath] of [
  ['en-US', 'Legal', 'Imprint', 'Privacy', ''],
  ['de-DE', 'Rechtliches', 'Impressum', 'Datenschutz', '/de-DE'],
] as const) {
  test.describe(`with settings in ${locale}`, () => {
    test.use({ baseURL: configuredUrl })

    test('links the documentation and the repository from the settings and shows the legal links', async ({
      page,
    }) => {
      const problems: string[] = []
      page.on('console', (message) => message.type() === 'error' && problems.push(message.text()))
      await page.goto(`/${locale}`)
      const legal = page.getByRole('navigation', { name: nav })
      for (const [name, href] of [
        [imprint, configured.imprint_url],
        [privacy, configured.privacy_url],
      ] as const) {
        const link = legal.getByRole('link', { name })
        await expect(link).toHaveAttribute('href', href)
        await expect(link).toHaveAttribute('target', '_blank')
        await expect(link).toHaveAttribute('rel', 'noopener noreferrer')
      }
      const start = page.getByRole('main').getByRole('link', { name: /Get started|Erste Schritte/ })
      await expect(start.first()).toHaveAttribute(
        'href',
        `https://docs.example.test${docsPath}/getting-started`,
      )
      await expect(page.getByRole('banner').getByRole('link', { name: 'GitHub' })).toHaveAttribute(
        'href',
        'https://git.example.test/org/windkraft',
      )
      await expect(
        page.getByRole('contentinfo').getByRole('link', { name: /Licence|Lizenz/ }),
      ).toHaveAttribute('href', 'https://git.example.test/org/windkraft/blob/main/LICENSE')
      const result = await new AxeBuilder({ page }).analyze()
      expect(result.violations.map((v) => v.id)).toEqual([])
      expect(problems).toEqual([])
    })

    test('does not move anything above the footer when the settings arrive', async ({ page }) => {
      await page.goto(`/${locale}`)
      const hero = page.getByRole('heading', { level: 1 })
      const before = await hero.boundingBox()
      await expect(page.getByRole('navigation', { name: nav })).toBeVisible()
      expect(await hero.boundingBox()).toEqual(before)
      const shift = await page.evaluate(
        () =>
          new Promise<number>((resolve) => {
            let total = 0
            new PerformanceObserver((list) => {
              for (const entry of list.getEntries() as unknown as {
                value: number
                hadRecentInput: boolean
              }[])
                if (!entry.hadRecentInput) total += entry.value
            }).observe({ type: 'layout-shift', buffered: true })
            setTimeout(() => resolve(total), 300)
          }),
      )
      expect(shift).toBeLessThan(0.01)
    })
  })
}
