// SPDX-License-Identifier: Elastic-2.0

import { createHmac } from 'node:crypto'
import { createProject, expect, test, unique } from './fixtures'

test.describe('a red default branch', () => {
  test('the server sees the failed check, holds the merges and a person lifts the hold', async ({
    page,
    request,
  }) => {
    const project = unique('red')
    await createProject(page, project)

    // The check of the branch fails on the stand-in, and a signed webhook says so.
    const stub = `http://localhost:${process.env.E2E_STUB_PORT}`
    const checks = await request.put(`${stub}/stub/repos/example/${project}/checks`, {
      data: { branch: 'main', runs: [{ name: 'test', conclusion: 'failure' }] },
    })
    expect(checks.status()).toBe(204)
    const body = JSON.stringify({ repository: { name: project, owner: { login: 'example' } } })
    const webhook = await request.post(`${process.env.E2E_API_URL}/v1/hooks/github-checks`, {
      data: body,
      headers: {
        'Content-Type': 'application/json',
        'X-GitHub-Event': 'push',
        'X-Hub-Signature-256': `sha256=${createHmac('sha256', 'windkraft-e2e-webhook').update(body).digest('hex')}`,
      },
    })
    expect(webhook.status()).toBe(202)

    const row = page.getByRole('listitem').filter({ hasText: project }).first()
    await expect(row.getByText('Merges are held since')).toBeVisible()
    await expect(row.getByRole('link', { name: /Repair task/ })).toBeVisible()
    await row.getByRole('button', { name: 'Lift hold' }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Lift hold' }).click()
    await expect(row.getByText('The hold was lifted at')).toBeVisible()
  })
})
