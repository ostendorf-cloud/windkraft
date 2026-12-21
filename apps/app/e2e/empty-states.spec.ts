// SPDX-License-Identifier: Elastic-2.0

import { apiOrigin, expect, signIn, test } from './fixtures'

// A fresh installation has no project, no runner and no agent profile. Every list says what to do and
// has a primary button that does it, in the empty state and in the header. The dialogs are there in the
// empty state too.
test.beforeEach(async ({ page: _page, context, request }) => {
  await signIn(context)
  await request.post(`${apiOrigin}/__mock/empty`)
})

const main = (page: import('@playwright/test').Page) => page.locator('#main')

test('projects: the empty state creates a project and mentions no API', async ({ page }) => {
  await page.goto('/en-US/projects')
  await expect(page.getByText('No projects found')).toBeVisible()
  await expect(main(page)).not.toContainText(/\bAPI\b/)
  // One button in the header, one in the empty state.
  await expect(page.getByRole('button', { name: 'New project' })).toHaveCount(2)
  await page.getByRole('button', { name: 'New project' }).last().click()
  await expect(page.getByRole('dialog', { name: 'New project' })).toBeVisible()
})

test('projects: the button in the header opens the dialog too', async ({ page }) => {
  await page.goto('/en-US/projects')
  await page.getByRole('button', { name: 'New project' }).first().click()
  await expect(page.getByRole('dialog', { name: 'New project' })).toBeVisible()
})

test('runners: the empty state registers a runner and mentions no API', async ({ page }) => {
  await page.goto('/en-US/runners')
  await expect(page.getByText('No runners found')).toBeVisible()
  await expect(main(page)).not.toContainText(/\bAPI\b/)
  await expect(page.getByRole('button', { name: 'New runner' })).toHaveCount(2)
  await page.getByRole('button', { name: 'New runner' }).last().click()
  await expect(page.getByRole('dialog', { name: 'New runner' })).toBeVisible()
})

test('workflows: the empty state leads to the editor and mentions no API', async ({ page }) => {
  await page.goto('/en-US/workflows')
  await expect(page.getByText('No workflows found')).toBeVisible()
  await expect(main(page)).not.toContainText(/\bAPI\b/)
  await expect(page.getByRole('link', { name: 'New workflow' })).toHaveCount(2)
  await page.getByRole('link', { name: 'New workflow' }).last().click()
  await expect(page).toHaveURL(/\/en-US\/workflows\/new/)
})

test('agent profiles: the empty state creates a profile', async ({ page }) => {
  await page.goto('/en-US/settings?tab=profiles')
  await expect(page.getByText('No agent profiles')).toBeVisible()
  await expect(page.getByRole('button', { name: 'New profile' })).toHaveCount(2)
  await page.getByRole('button', { name: 'New profile' }).last().click()
  await expect(page.getByRole('dialog', { name: 'New agent profile' })).toBeVisible()
})

test('overview: an installation without runners links to the runners', async ({ page }) => {
  await page.goto('/en-US')
  await expect(page.getByRole('heading', { name: 'Overview', level: 1 })).toBeVisible()
  await expect(page.getByText('No runners found')).toBeVisible()
  await expect(page.getByRole('link', { name: 'Open the runners' })).toBeVisible()
  await expect(main(page)).not.toContainText(/\bAPI\b/)
})

test('the same pages in German say what to do', async ({ page }) => {
  await page.goto('/de-DE/projects')
  await expect(page.getByText('Keine Projekte gefunden')).toBeVisible()
  await expect(main(page)).toContainText('Aufgaben gehören zu einem Projekt')
  await expect(main(page)).not.toContainText(/\bAPI\b/)
})
