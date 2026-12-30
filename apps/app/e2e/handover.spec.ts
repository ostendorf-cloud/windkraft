// SPDX-License-Identifier: Elastic-2.0

import { accessibilityFindings, expect, signIn, taskId, test } from './fixtures'

const texts = {
  'en-US': {
    title: 'Handover',
    noRunner: 'No runner',
    none: 'None yet',
    lease: 'lease 3',
    notPushed: '(not pushed yet)',
    pullRequest: 'Open the pull request',
    rules: 'revision 3 · release 0.9.0',
    estimated: 'estimated by Windkraft',
  },
  'de-DE': {
    title: 'Übergabe',
    noRunner: 'Kein Runner',
    none: 'Noch nichts',
    lease: 'Lease 3',
    notPushed: '(noch nicht gepusht)',
    pullRequest: 'Pull Request öffnen',
    rules: 'Revision 3 · Release 0.9.0',
    estimated: 'von Windkraft geschätzt',
  },
} as const

const commit = '3f2a9c1d8e7b6a5f4c3d2e1f0a9b8c7d6e5f4a3b'

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

for (const [locale, text] of Object.entries(texts)) {
  for (const colorScheme of ['light', 'dark'] as const) {
    test.describe(`handover, ${locale}, ${colorScheme}`, () => {
      test.use({ colorScheme, viewport: { width: 360, height: 740 } })

      test('shows the reason for completed work without a pull request', async ({ page }) => {
        await page.goto(`/${locale}/tasks/${taskId(6)}`)
        await expect(page.getByText('The requested setting already exists.')).toBeVisible()
        await expect(page.getByRole('link', { name: text.pullRequest })).toHaveCount(0)
      })

      test('shows the full record once and fits at phone width', async ({ page }) => {
        await page.goto(`/${locale}/tasks/${taskId(2)}`)
        const section = page.getByTestId('task-handover')
        await expect(section.getByRole('heading', { name: text.title })).toBeVisible()
        await expect(section.getByText('build-host')).toContainText(text.lease)
        await expect(section.getByText('Implement', { exact: false }).first()).toBeVisible()
        await expect(section.getByText(commit.slice(0, 12), { exact: true })).toHaveAttribute('title', commit)
        await expect(section.getByText('1.25', { exact: false }).or(section.getByText('1,25'))).toBeVisible()
        await expect(section.getByText(text.rules)).toBeVisible()
        await expect(section.getByText(text.estimated)).toBeVisible()
        // Branch and pull request show once on the whole page.
        await expect(page.getByText('fix/login-redirect', { exact: true })).toHaveCount(1)
        await expect(page.getByRole('link', { name: text.pullRequest })).toHaveCount(1)
        const overflow = await page.evaluate(
          () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
        )
        expect(overflow).toBeLessThanOrEqual(0)
        expect(await accessibilityFindings(page, '[data-testid="task-handover"]')).toEqual([])
      })

      test('says what is missing and shows no empty link', async ({ page }) => {
        await page.goto(`/${locale}/tasks/${taskId(1)}`)
        const section = page.getByTestId('task-handover')
        await expect(section.getByText(text.noRunner)).toBeVisible()
        await expect(section.getByText(text.none)).toHaveCount(2)
        await expect(section.getByText(text.notPushed)).toBeVisible()
        await expect(section.getByRole('link')).toHaveCount(0)
        const overflow = await page.evaluate(
          () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
        )
        expect(overflow).toBeLessThanOrEqual(0)
      })
    })
  }
}
