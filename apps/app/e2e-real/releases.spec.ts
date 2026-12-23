// SPDX-License-Identifier: Elastic-2.0

import { createProject, expect, test, unique } from './fixtures'

test.describe('releases', () => {
  test('a task is planned for a release, the release is published and the rest moves to next', async ({
    page,
  }) => {
    const project = unique('releases')
    const title = unique('Export orders')
    await createProject(page, project)

    await page.goto('/en-US/tasks')
    await page
      .getByRole('button', { name: /New task/ })
      .first()
      .click()
    const create = page.getByRole('dialog', { name: 'New task' })
    await create.getByLabel('Project').selectOption({ label: project })
    await create.getByLabel('Title').fill(title)
    await create.getByRole('combobox', { name: 'Release' }).selectOption('other')
    await create.getByRole('textbox', { name: 'Version' }).fill('v0.1.0')
    await create.getByRole('button', { name: 'Create task' }).click()
    await expect(create).toBeHidden()

    await page.goto('/en-US/releases')
    await page.getByRole('combobox', { name: 'Project' }).selectOption({ label: project })
    await page.getByRole('link', { name: 'Release 0.1.0', exact: true }).click()
    await expect(page.getByText('0 of 1 done')).toBeVisible()

    await page.getByRole('button', { name: 'Mark as published' }).click()
    const publish = page.getByRole('dialog', { name: 'Mark a version as published' })
    await publish.getByRole('button', { name: 'Mark as published' }).click()
    await expect(publish).toBeHidden()

    await page.getByRole('checkbox', { name: /Choose task/ }).check()
    await page.getByRole('button', { name: 'Move to next' }).click()
    await expect(page.getByText('No task belongs to this release.')).toBeVisible()

    // The answer comes from the server, not from the cache of the app.
    await page.getByRole('link', { name: 'All releases' }).click()
    // The open release still names the project: the filter changes only once the list is there.
    await expect(page).toHaveURL(/\/releases$/)
    // Other tests may have a Next too.
    await page.getByRole('combobox', { name: 'Project' }).selectOption({ label: project })
    await page.getByRole('link', { name: 'Next', exact: true }).click()
    await expect(page).toHaveURL(/release=next/)
    await page.reload()
    await expect(page.getByRole('link', { name: new RegExp(title) })).toBeVisible()
  })
})
