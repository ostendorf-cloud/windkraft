// SPDX-License-Identifier: Elastic-2.0

import { createProject, createTask, expect, signIn, test, unique } from './fixtures'

test.describe('without a session', () => {
  test.use({ allowStatuses: [401] })

  test('a page goes to the login page and keeps the way back', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await expect(page).toHaveURL(/\/en-US\/login\?return_to=(%2F|\/)en-US(%2F|\/)tasks/)
    await expect(page.getByRole('heading', { name: 'Sign in', level: 1 })).toBeVisible()
  })
})

test.describe('with the real sign-in', () => {
  // The session ends in one test, and the app then asks the server once more and gets 401.
  test.use({ allowStatuses: [401] })

  test('signing in through the GitHub stand-in leads into the app as octocat', async ({ page, context }) => {
    await signIn(page)
    await expect(page).not.toHaveURL(/\/login/)
    // The session is the cookie of the real server, not a fake.
    const cookies = await context.cookies()
    expect(cookies.map((cookie) => cookie.name)).not.toContain('mock_session')
    await page.reload()
    await expect(page.getByRole('button', { name: /octocat/ })).toBeVisible()
  })

  test('a task is created, changed and kept by the server', async ({ page }) => {
    await signIn(page)
    const project = unique('shop')
    const title = unique('Export orders')
    await createProject(page, project)
    await createTask(page, project, title)

    await expect(page.getByRole('link', { name: new RegExp(title) })).toBeVisible()
    await page.getByRole('link', { name: new RegExp(title) }).click()
    await expect(page.getByRole('heading', { name: title, level: 1 })).toBeVisible()

    await page.getByLabel('Priority').selectOption('urgent')
    await expect(page.getByText('Priority changed')).toBeVisible()
    const comment = unique('Looks good')
    await page.getByLabel('New comment').fill(comment)
    await page.getByRole('button', { name: 'Add comment' }).click()
    await expect(page.getByText(comment)).toBeVisible()

    // The answers come from the server, not from the cache of the app.
    await page.reload()
    await expect(page.getByRole('heading', { name: title, level: 1 })).toBeVisible()
    await expect(page.getByLabel('Priority')).toHaveValue('urgent')
    await expect(page.getByText(comment)).toBeVisible()
  })

  test('signing out ends the session, also after a reload', async ({ page }) => {
    await signIn(page)
    await page.getByRole('button', { name: /octocat/ }).click()
    await page.getByRole('menuitem', { name: 'Sign out' }).click()
    await expect(page).toHaveURL(/\/en-US\/login/)
    await page.reload()
    await expect(page).toHaveURL(/\/en-US\/login/)
    await expect(page.getByRole('button', { name: 'Sign in with GitHub' })).toBeVisible()
    await page.goto('/en-US/tasks')
    await expect(page).toHaveURL(/\/en-US\/login/)
  })
})
