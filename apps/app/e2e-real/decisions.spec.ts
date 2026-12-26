// SPDX-License-Identifier: Elastic-2.0

import { createProject, expect, test, unique } from './fixtures'

// No runner is connected here, so no repository is ever read and the database holds no record.
test.describe('decisions', () => {
  test('the page opens from the sidebar with no records, and the global project is saved', async ({
    page,
  }) => {
    const name = unique('rules')
    await createProject(page, name)
    await page
      .getByRole('navigation', { name: 'Main navigation' })
      .getByRole('link', { name: 'Decisions' })
      .click()
    await expect(page.getByText('No decision records yet')).toBeVisible()
    await page.getByRole('combobox', { name: 'Project' }).selectOption({ label: name })
    await expect(page.getByText('Not read yet')).toBeVisible()

    await page.goto('/en-US/settings?tab=work')
    const select = page.getByLabel('Project with the global decisions')
    await select.selectOption({ label: name })
    await page.getByRole('button', { name: 'Save the global project' }).click()
    await expect(page.getByText('Settings saved')).toBeVisible()
    await page.reload()
    await expect(select.locator('option:checked')).toHaveText(name)
    // Other specs count on the default.
    await select.selectOption('')
    await page.getByRole('button', { name: 'Save the global project' }).click()
    await expect(page.getByText('Settings saved').last()).toBeVisible()
    await page.reload()
    await expect(select).toHaveValue('')
  })
})
