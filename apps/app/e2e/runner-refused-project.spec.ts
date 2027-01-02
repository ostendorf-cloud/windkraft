// SPDX-License-Identifier: Elastic-2.0

import { apiOrigin, chooseFromMenu, expect, signIn, test } from './fixtures'

const project = `project-${'x'.repeat(100)}`
const reason = `mise install failed in the repository: ${'y'.repeat(200)}`

const cases = [
  { locale: 'en-US', line: `Refuses runs of ${project} until `, details: 'Show details' },
  { locale: 'de-DE', line: `keine Läufe für das Projekt ${project} an`, details: 'Details zeigen' },
]

for (const text of cases) {
  for (const colorScheme of ['light', 'dark'] as const) {
    test(`a runner that holds a project off, ${text.locale}, ${colorScheme}`, async ({ context, page }) => {
      await signIn(context)
      // The mock data holds no project off: the answer of the API is changed on the way.
      await page.route(`${apiOrigin}/v1/runners?*`, async (route) => {
        const response = await route.fetch()
        const body = await response.json()
        const until = new Date(Date.now() + 10 * 60_000).toISOString()
        body.items[0].refused_projects = [
          { project_id: body.items[0].id, project_name: project, reason, until },
        ]
        await route.fulfill({ response, json: body })
      })
      await page.emulateMedia({ colorScheme })
      await page.setViewportSize({ width: 360, height: 740 })
      await page.goto(`/${text.locale}/runners`)

      const line = page.getByTestId('runner-refused-project')
      await expect(line).toContainText(text.line)
      // The long name wraps inside the card.
      expect(await line.evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(0)
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)

      await chooseFromMenu(page.getByRole('main').getByRole('listitem').first(), text.details)
      await expect(page.getByTestId('runner-details')).toContainText(reason)
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
    })
  }
}
