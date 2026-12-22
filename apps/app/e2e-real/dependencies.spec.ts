// SPDX-License-Identifier: Elastic-2.0

import { createProject, createTask, expect, signIn, test, unique } from './fixtures'

test.describe('dependencies', () => {
  // The first request of the sign-in page has no session yet.
  test.use({ allowStatuses: [401] })

  test('a task waits for another one and is then started anyway', async ({ page }) => {
    await signIn(page)
    const project = unique('dependencies')
    const first = unique('Add the column')
    const second = unique('Show the column')
    await createProject(page, project)
    await createTask(page, project, first)
    // A task of the dialog starts at the first step, the planning. This one enters at the queue
    // step before the implementation, where it waits.
    const api = process.env.E2E_API_URL!
    const headers = { Origin: new URL(page.url()).origin }
    const projects = await (await page.request.get(`${api}/v1/projects`)).json()
    const found = projects.items.find((item: { name: string }) => item.name === project)
    const created = await page.request.post(`${api}/v1/tasks`, {
      headers,
      data: { project_id: found.id, title: second, entry_step_key: 'ready' },
    })
    expect(created.status()).toBe(201)
    await page.goto('/en-US/tasks')

    await page.getByRole('link', { name: new RegExp(second) }).click()
    const detail = page.getByRole('region', { name: 'Task details' })
    await detail.getByRole('button', { name: 'Edit the task' }).click()
    const edit = page.getByRole('dialog', { name: 'Edit task' })
    await edit.getByRole('combobox', { name: 'Waits for' }).fill(first)
    await page.getByRole('option', { name: new RegExp(first) }).click()
    await edit.getByRole('button', { name: 'Save' }).click()
    await expect(edit).toBeHidden()

    // No runner is connected: the task stands on the queue step and the server holds it there.
    await expect(detail.getByText('Starts by itself when these tasks are done.')).toBeVisible()
    await expect(page.getByRole('link', { name: new RegExp(second) }).first()).toContainText('Waits for #')

    await detail.getByRole('button', { name: 'Start anyway' }).click()
    await expect(detail.getByText('Started anyway', { exact: true })).toBeVisible()
    await page.reload()
    await expect(detail.getByText('Started anyway', { exact: true })).toBeVisible()
  })
})
