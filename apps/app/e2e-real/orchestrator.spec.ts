// SPDX-License-Identifier: Elastic-2.0

import { createProject, expect, test, unique } from './fixtures'

// The real server of this suite, see playwright.real.config.ts.
const apiUrl = process.env.E2E_API_URL!

test.describe('orchestrator', () => {
  test('a session proposes a task with its token, a person accepts it and takes it back', async ({
    page,
  }) => {
    const project = unique('orchestrator')
    const title = unique('Export invoices')
    await createProject(page, project)

    await page.goto('/en-US/settings')
    await page.getByLabel('Mode').selectOption('external')
    await expect(page.getByText('Orchestrator saved').first()).toBeVisible()
    await page.getByLabel('Create and change tasks, comment and set target releases').selectOption('ask')
    await page.getByRole('button', { name: /^(Create|Replace) token$/ }).click()
    const confirm = page.getByRole('alertdialog')
    if (await confirm.isVisible()) await confirm.getByRole('button', { name: 'Replace token' }).click()
    const token = await page.getByRole('textbox', { name: 'Token' }).inputValue()
    await page.getByRole('button', { name: 'I have copied it' }).click()

    // The outside session: no cookie, only the token and a reason.
    const call = (path: string, init?: RequestInit) =>
      fetch(`${apiUrl}/v1${path}`, {
        ...init,
        headers: {
          Authorization: `Bearer ${token}`,
          'Windkraft-Log-Reason': 'The customer asked for it.',
          'Content-Type': 'application/json',
        },
      })
    const projects = (await (await call('/projects?limit=200')).json()) as {
      items: { id: string; name: string }[]
    }
    const projectId = projects.items.find((p) => p.name === project)?.id
    const answer = await call('/tasks', {
      method: 'POST',
      body: JSON.stringify({ project_id: projectId, title, state: 'backlog' }),
    })
    expect(answer.status).toBe(202)

    await page.goto('/en-US/orchestrator')
    const proposal = page
      .getByRole('region', { name: 'Waiting for you' })
      .getByRole('article')
      .filter({ hasText: title })
    await expect(proposal).toContainText('The customer asked for it.')
    await proposal.getByRole('button', { name: 'Accept proposal' }).click()

    const done = page.getByRole('region', { name: 'Log' }).getByRole('article').filter({ hasText: title })
    await done.getByRole('button', { name: 'Take back action' }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Take back action' }).click()
    await expect(done).toContainText('Taken back')

    // The answer comes from the server: the created task is canceled.
    await done.getByRole('link', { name: new RegExp(title) }).click()
    await expect(page).toHaveURL(/\/tasks\//)
    await page.reload()
    await expect(page.getByText('Canceled').first()).toBeVisible()

    // The other tests find the orchestrator as they expect it: off.
    await page.goto('/en-US/settings')
    await page.getByLabel('Mode').selectOption('off')
    await expect(page.getByText('Orchestrator saved').first()).toBeVisible()
  })
})
