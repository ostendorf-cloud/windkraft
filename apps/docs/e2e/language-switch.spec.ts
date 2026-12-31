// SPDX-License-Identifier: Elastic-2.0

import { expect, test, type Page } from '@playwright/test'

const article = '/getting-started/quick-start'

async function switchLanguage(page: Page, german: boolean) {
  await page.getByRole('button', { name: german ? 'Change language' : 'Sprache wechseln' }).click()
  await page.getByRole('menuitem', { name: german ? /Deutsch/ : /English/ }).click()
  await expect(page).toHaveURL((url) => url.pathname === (german ? '/de-DE' : '') + article)
}

async function checkNavigation(page: Page, german: boolean) {
  const prefix = german ? '/de-DE' : ''
  const title = german ? 'Schnellstart' : 'Quick start'
  await expect(page.locator('h1')).toHaveText(title)
  const current = page.locator('[data-duxt-sidebar] a[aria-current="page"]:visible')
  await expect(current).toHaveText(title)
  await expect(current).toHaveAttribute('href', prefix + article)
  const breadcrumb = page.getByRole('navigation', { name: german ? 'Navigationspfad' : 'Breadcrumb' })
  await expect(breadcrumb.locator('a')).toHaveText(german ? 'Erste Schritte' : 'Getting started')
  await expect(breadcrumb.locator('a')).toHaveAttribute('href', prefix + '/getting-started/what-is-windkraft')
  await expect(breadcrumb.locator('[aria-current="page"]')).toHaveText(title)

  const links = page
    .getByRole('navigation', { name: german ? 'Seitennavigation' : 'Page navigation' })
    .locator('a')
  await expect(links).toHaveCount(2)
  await expect(links.first()).toContainText(german ? 'Was ist Windkraft' : 'What is Windkraft')
  await expect(links.first()).toHaveAttribute('href', prefix + '/getting-started/what-is-windkraft')
  await expect(links.last()).toContainText(
    german ? 'Erster Lauf auf deinem Rechner' : 'First run on your machine',
  )
  await expect(links.last()).toHaveAttribute('href', prefix + '/getting-started/first-run')
}

test('navigation follows three language switches in the same document', async ({ page }) => {
  const version = process.env.VERSION ?? 'dev'
  const warnings: string[] = []
  page.on('console', (message) => {
    if (/hydrat/i.test(message.text())) warnings.push(message.text())
  })
  const footer = page.locator('footer').filter({ hasText: version })
  const html = await (await page.request.get(article)).text()
  expect(html).toContain(`Documentation version ${version}`)
  const legal = ['https://example.test/imprint', 'https://example.test/privacy']
  const configured = process.env.E2E_LEGAL_LINKS === '1'
  for (const url of legal) expect(html.includes(url)).toBe(configured)
  await page.goto(article)
  await expect(footer.getByText(`Documentation version ${version}`, { exact: true })).toHaveCount(1)
  await checkNavigation(page, false)
  await page.evaluate(() => (document.documentElement.dataset.original = 'yes'))
  for (const german of [true, false, true]) {
    await switchLanguage(page, german)
    await expect(page.locator('html')).toHaveAttribute('data-original', 'yes')
    await checkNavigation(page, german)
    await expect(
      footer.getByText(`${german ? 'Version der Dokumentation' : 'Documentation version'} ${version}`, {
        exact: true,
      }),
    ).toHaveCount(1)
  }
  for (const url of legal) await expect(footer.locator(`a[href="${url}"]`)).toHaveCount(configured ? 1 : 0)
  expect(warnings).toEqual([])
})

for (const path of ['/en-US', '/en-US/']) {
  test(`${path} opens the English home page`, async ({ page }) => {
    await page.goto(path)
    await expect(page).toHaveURL('/getting-started/what-is-windkraft')
    await expect(page.locator('h1')).toHaveText('What is Windkraft')
  })
}

test('the English fallback keeps the query and fragment and allows switching both ways', async ({ page }) => {
  const path = article + '?from=test#intro'
  await page.goto('/en-US' + path)
  await expect(page).toHaveURL(path)
  await expect(page.locator('h1')).toHaveText('Quick start')
  for (const german of [true, false]) {
    await switchLanguage(page, german)
    await checkNavigation(page, german)
  }
})
