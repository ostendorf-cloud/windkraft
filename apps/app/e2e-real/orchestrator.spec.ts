// SPDX-License-Identifier: Elastic-2.0

import type { Page } from '@playwright/test'
import { createProject, expect, test, unique } from './fixtures'

// The real server of this suite, see playwright.real.config.ts.
const apiUrl = process.env.E2E_API_URL!

/** A task that waits on the approval of a plan: no runner is needed to get there. */
async function createPlanApproval(page: Page, project: string, title: string) {
  // The page sends the requests, so that they have the session and the origin of the app.
  const status = await page.evaluate(
    async ([api, name, taskTitle, projectName]) => {
      const send = (path: string, body?: unknown) =>
        fetch(`${api}/v1${path}`, {
          method: body ? 'POST' : 'GET',
          credentials: 'include',
          headers: { 'Content-Type': 'application/json' },
          ...(body ? { body: JSON.stringify(body) } : {}),
        })
      const workflow = await (
        await send('/workflows', {
          name,
          steps: [
            {
              key: 'plan_approval',
              name: 'Plan approval',
              type: 'human',
              human: { kind: 'approval', instruction: 'Read the plan and decide.' },
              outcomes: [
                { key: 'approve', to: 'done' },
                { key: 'reject', to: 'canceled' },
              ],
            },
          ],
        })
      ).json()
      const projects = await (await send('/projects?limit=200')).json()
      const found = projects.items.find((item: { name: string }) => item.name === projectName)
      const task = await send('/tasks', {
        project_id: found.id,
        title: taskTitle,
        workflow_id: workflow.id,
      })
      return task.status
    },
    [apiUrl, unique('approval'), title, project] as const,
  )
  expect(status).toBe(201)
}

/** Runs an action that saves the orchestrator, and waits for the answer to it: every save shows the same toast. */
async function saveOrchestrator(page: Page, action: () => Promise<unknown>) {
  const saved = page.waitForResponse(
    (r) => r.url().endsWith('/v1/orchestrator') && r.request().method() === 'PATCH',
  )
  await action()
  expect((await saved).status()).toBe(200)
}

// The orchestrator is one row for the whole server. Off, and the keys these tests change at their defaults.
async function resetOrchestrator({ page, baseURL }: { page: Page; baseURL: string | undefined }) {
  const response = await page.request.patch(`${apiUrl}/v1/orchestrator`, {
    headers: { Origin: baseURL! },
    data: {
      mode: 'off',
      sort_run: null,
      decide_run: null,
      authority: [
        { key: 'tasks', mode: 'alone' },
        { key: 'plan', mode: 'alone' },
        { key: 'opinions', mode: 'ask' },
      ],
    },
  })
  expect(response.status()).toBe(200)
}

test.describe('orchestrator', () => {
  // Before each test for the test itself, after it for the files that run later, also when it failed.
  test.beforeEach(({ page, baseURL }) => resetOrchestrator({ page, baseURL }))
  test.afterEach(({ page, baseURL }) => resetOrchestrator({ page, baseURL }))
  test('each orchestrator model stays with its role after reload', async ({ page }) => {
    await page.goto('/en-US/settings?tab=orchestrator')
    const choices = [
      ['small', 'haiku'],
      ['strong', 'opus'],
    ] as const
    for (const [role, model] of choices) {
      const name = 'Own choice for the ' + role + ' model'
      await saveOrchestrator(page, () => page.getByRole('switch', { name }).click())
      const input = page.getByRole('group', { name, exact: true }).getByLabel('Model', { exact: true })
      await input.fill(model)
      await saveOrchestrator(page, () => input.blur())
    }
    await page.reload()
    for (const [role, model] of choices) {
      const name = 'Own choice for the ' + role + ' model'
      await expect(
        page.getByRole('group', { name, exact: true }).getByLabel('Model', { exact: true }),
      ).toHaveValue(model)
      await saveOrchestrator(page, () => page.getByRole('switch', { name }).click())
    }
  })

  test('a session proposes a task with its token, a person accepts it and takes it back', async ({
    page,
  }) => {
    const project = unique('orchestrator')
    const title = unique('Export invoices')
    await createProject(page, project)

    await page.goto('/en-US/settings?tab=orchestrator')
    await saveOrchestrator(page, () => page.getByLabel('Mode', { exact: true }).selectOption('external'))
    await saveOrchestrator(page, () =>
      page
        .getByLabel('Create, change, park and start tasks, comment and set target releases')
        .selectOption('ask'),
    )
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
  })

  test('a person holds a task of the backlog, and the orchestrator cannot start it', async ({ page }) => {
    const project = unique('backlog')
    const title = unique('Not yet')
    await createProject(page, project)

    await page.goto('/en-US/settings?tab=orchestrator')
    await saveOrchestrator(page, () => page.getByLabel('Mode', { exact: true }).selectOption('external'))
    await page.getByRole('button', { name: /^(Create|Replace) token$/ }).click()
    const confirm = page.getByRole('alertdialog')
    if (await confirm.isVisible()) await confirm.getByRole('button', { name: 'Replace token' }).click()
    const token = await page.getByRole('textbox', { name: 'Token' }).inputValue()
    await page.getByRole('button', { name: 'I have copied it' }).click()

    const id = await page.evaluate(
      async ([api, name, taskTitle]) => {
        const projects = await (
          await fetch(`${api}/v1/projects?limit=200`, { credentials: 'include' })
        ).json()
        const found = projects.items.find((item: { name: string }) => item.name === name)
        const task = await fetch(`${api}/v1/tasks`, {
          method: 'POST',
          credentials: 'include',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ project_id: found.id, title: taskTitle, state: 'backlog' }),
        })
        return (await task.json()).id as string
      },
      [apiUrl, project, title] as const,
    )

    await page.goto(`/en-US/tasks/${id}`)
    await page.getByRole('button', { name: 'Hold', exact: true }).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByLabel('Reason').fill('Waits for the release.')
    await dialog.getByRole('button', { name: 'Hold', exact: true }).click()
    await expect(page.getByTestId('task-hold')).toContainText('Waits for the release.')

    const start = await fetch(`${apiUrl}/v1/tasks/${id}/activate`, {
      method: 'POST',
      headers: { Authorization: `Bearer ${token}`, 'Windkraft-Log-Reason': 'A slot is free.' },
    })
    expect(start.status).toBe(409)
    expect(((await start.json()) as { detail: string }).detail).toContain('A person holds this task')
  })

  test('the token pauses a runner once a person accepts, and the person takes it back', async ({ page }) => {
    const name = unique('steered')
    await page.goto('/en-US/settings?tab=orchestrator')
    await saveOrchestrator(page, () => page.getByLabel('Mode', { exact: true }).selectOption('external'))
    await page.getByRole('button', { name: /^(Create|Replace) token$/ }).click()
    const confirm = page.getByRole('alertdialog')
    if (await confirm.isVisible()) await confirm.getByRole('button', { name: 'Replace token' }).click()
    const token = await page.getByRole('textbox', { name: 'Token' }).inputValue()
    await page.getByRole('button', { name: 'I have copied it' }).click()

    const origin = new URL(page.url()).origin
    const runner = { name, enabled: true, read_access: true, capacity: [{ agent_type: 'claude', slots: 1 }] }
    const created = await page.request.post(`${apiUrl}/v1/runners`, {
      headers: { Origin: origin },
      data: runner,
    })
    expect(created.status()).toBe(201)
    const { id } = ((await created.json()) as { runner: { id: string } }).runner
    const enabled = async () =>
      ((await (await page.request.get(`${apiUrl}/v1/runners/${id}`)).json()) as { enabled: boolean }).enabled

    try {
      const answer = await fetch(`${apiUrl}/v1/runners/${id}`, {
        method: 'PUT',
        headers: {
          Authorization: `Bearer ${token}`,
          'Windkraft-Log-Reason': 'It is behind the server.',
          'Content-Type': 'application/json',
        },
        body: JSON.stringify({ ...runner, enabled: false }),
      })
      expect(answer.status).toBe(202)
      expect(await enabled()).toBe(true)

      await page.goto('/en-US/orchestrator')
      const proposal = page
        .getByRole('region', { name: 'Waiting for you' })
        .getByRole('article')
        .filter({ hasText: name })
      await expect(proposal).toContainText('Takes work')
      await proposal.getByRole('button', { name: 'Accept proposal' }).click()
      const done = page.getByRole('region', { name: 'Log' }).getByRole('article').filter({ hasText: name })
      await expect(done.getByRole('button', { name: 'Take back action' })).toBeVisible()
      expect(await enabled()).toBe(false)

      await done.getByRole('button', { name: 'Take back action' }).click()
      await page.getByRole('dialog').getByRole('button', { name: 'Take back action' }).click()
      await expect(done).toContainText('Taken back')
      expect(await enabled()).toBe(true)
    } finally {
      // The other tests share the server: a runner is paused before it is deleted.
      await page.request.put(`${apiUrl}/v1/runners/${id}`, {
        headers: { Origin: origin },
        data: { ...runner, enabled: false },
      })
      await page.request.delete(`${apiUrl}/v1/runners/${id}`, { headers: { Origin: origin } })
    }
  })

  test('a person sets whether the orchestrator may ask several models', async ({ page }) => {
    await page.goto('/en-US/settings?tab=work#orchestrator-authority')
    const opinions = page.locator('#orchestrator-authority').getByLabel('Ask several models for their view')
    await expect(opinions).toHaveValue('ask')
    await saveOrchestrator(page, () => opinions.selectOption('never'))
    await page.reload()
    await expect(opinions).toHaveValue('never')
  })

  test('a plan approval waits with the orchestrator until the key asks first', async ({ page }) => {
    const project = unique('next-actor')
    const title = unique('Approve the import plan')
    await createProject(page, project)
    await page.goto('/en-US/settings?tab=orchestrator')
    await saveOrchestrator(page, () => page.getByLabel('Mode', { exact: true }).selectOption('external'))
    const plan = page.getByLabel('Approve plans and send them back')

    await createPlanApproval(page, project, title)

    const row = page.getByRole('link', { name: new RegExp(title) })
    const needs = page.getByRole('heading', { name: /^Needs you/, level: 1 })
    await page.goto('/en-US/inbox')
    await expect(needs).toBeVisible()
    await expect(row).toBeHidden()
    await page.getByRole('heading', { name: /^With the orchestrator/ }).click()
    await expect(row).toContainText('Plan approval')

    // A person holds the waiting item and ends the hold.
    await row.click()
    const behind = page.getByRole('link', { name: new RegExp(title), includeHidden: true })
    await page.getByRole('button', { name: 'More', exact: true }).click()
    await page.getByRole('button', { name: 'Hold', exact: true }).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByLabel('Reason').fill('Waits for the release.')
    await dialog.getByRole('button', { name: 'Hold', exact: true }).click()
    await expect(behind).toContainText('Held: Waits for the release.')
    await page.getByRole('button', { name: 'End hold' }).click()
    await expect(behind).not.toContainText('Held:')

    await page.goto('/en-US/settings?tab=orchestrator')
    await saveOrchestrator(page, () => plan.selectOption('ask'))
    await page.goto('/en-US/inbox')
    await expect(row).toBeVisible()
    await expect(row).toContainText('The orchestrator may not decide this alone')
  })

  test('with the orchestrator off the chat creates a task in the picked project', async ({ page }) => {
    const project = unique('chat-off')
    const title = unique('Fix the export')
    await createProject(page, project)

    await page.goto('/en-US/chat')
    await page.getByRole('textbox', { name: 'What should happen?' }).fill(`${title}\nIt drops the last row.`)
    await page.getByLabel('Project', { exact: true }).selectOption({ label: project })
    await page.getByRole('button', { name: 'Create task' }).first().click()
    await expect(page.getByText(/Task \d+ created/)).toBeVisible()
    await page.goto('/en-US/tasks')
    await expect(page.getByRole('link', { name: new RegExp(title) }).first()).toBeVisible()
  })

  // The stack has no runner, so no turn runs here: the answer of a turn is tested with the fake agent
  // in `internal/e2e`.
  test('built in, a message is kept in the conversation and the page waits', async ({ page }) => {
    const text = unique('The login page shows a typo')
    await page.goto('/en-US/settings?tab=orchestrator')
    await saveOrchestrator(page, () => page.getByLabel('Mode', { exact: true }).selectOption('built-in'))

    await page.goto('/en-US/chat')
    await page.getByRole('textbox', { name: 'What should happen?' }).fill(text)
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByRole('article').filter({ hasText: text })).toBeVisible()
    await page.reload()
    await expect(page.getByRole('article').filter({ hasText: text })).toBeVisible()
    await expect(page.getByTestId('chat-state')).toContainText('The orchestrator waits.')
  })

  test('a level the session sets with its token shows in the inbox', async ({ page }) => {
    const project = unique('levels')
    const title = unique('Approve the export plan')
    await createProject(page, project)
    await page.goto('/en-US/settings?tab=orchestrator')
    await saveOrchestrator(page, () => page.getByLabel('Mode', { exact: true }).selectOption('external'))
    await page.getByRole('button', { name: /^(Create|Replace) token$/ }).click()
    const confirm = page.getByRole('alertdialog')
    if (await confirm.isVisible()) await confirm.getByRole('button', { name: 'Replace token' }).click()
    const token = await page.getByRole('textbox', { name: 'Token' }).inputValue()
    await page.getByRole('button', { name: 'I have copied it' }).click()
    await createPlanApproval(page, project, title)

    const call = (path: string, init?: RequestInit) =>
      fetch(`${apiUrl}/v1${path}`, {
        ...init,
        headers: {
          Authorization: `Bearer ${token}`,
          'Windkraft-Log-Reason': 'Three tasks wait for the plan.',
          'Content-Type': 'application/json',
        },
      })
    // The server takes a new task to its step after the answer to the request.
    let id: string | undefined
    await expect
      .poll(async () => {
        const inbox = (await (await call('/inbox?audience=orchestrator&limit=200')).json()) as {
          items: { id: string; task: { title: string } | null }[]
        }
        id = inbox.items.find((item) => item.task?.title === title)?.id
        return id
      })
      .toBeDefined()
    const passed = await call(`/tasks/${id}/pass-on`, {
      method: 'POST',
      body: JSON.stringify({ reason: 'Decide the plan.' }),
    })
    expect(passed.status).toBe(200)
    const row = page.getByRole('link', { name: new RegExp(title) })
    await page.goto('/en-US/inbox')
    await expect(row).toBeVisible()
    await expect(row.getByTestId('item-level')).toHaveCount(0)

    const set = await call(`/tasks/${id}/level`, {
      method: 'PUT',
      body: JSON.stringify({ level: 'important' }),
    })
    expect(set.status).toBe(200)
    await expect(row.getByTestId('item-level')).toContainText('Notification: important')
  })

  test('a session with the token answers a message, and the chat shows what it did', async ({ page }) => {
    const project = unique('session')
    const text = unique('Fix the login typo')
    const reply = unique('I filed it')
    await createProject(page, project)
    await page.goto('/en-US/settings?tab=orchestrator')
    await saveOrchestrator(page, () => page.getByLabel('Mode', { exact: true }).selectOption('external'))
    await page.getByRole('button', { name: /^(Create|Replace) token$/ }).click()
    const confirm = page.getByRole('alertdialog')
    if (await confirm.isVisible()) await confirm.getByRole('button', { name: 'Replace token' }).click()
    const token = await page.getByRole('textbox', { name: 'Token' }).inputValue()
    await page.getByRole('button', { name: 'I have copied it' }).click()

    await page.goto('/en-US/chat')
    await expect(page.getByTestId('chat-state')).toContainText(
      /No session outside of Windkraft (waits yet|has waited since)/,
    )
    await page.getByRole('textbox', { name: 'What should happen?' }).fill(text)
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await expect(page.getByRole('article').filter({ hasText: text })).toBeVisible()

    const call = async (path: string, body?: unknown, message?: string, method = body ? 'POST' : 'GET') => {
      const response = await fetch(`${apiUrl}/v1${path}`, {
        method,
        headers: {
          Authorization: `Bearer ${token}`,
          'Windkraft-Log-Reason': 'The person asked for it.',
          'Content-Type': 'application/json',
          ...(message ? { 'Windkraft-Message': message } : {}),
        },
        ...(body ? { body: JSON.stringify(body) } : {}),
      })
      expect(response.ok, `${method} ${path}: ${response.status}`).toBe(true)
      return response.json()
    }
    type Delivery = {
      wait_id: string
      turn: { id: string; events: { message_id: string | null }[] } | null
    }
    const first = (await call('/orchestrator/turns', {})) as Delivery
    const { turn } = (await call('/orchestrator/turns', { wait_id: first.wait_id })) as Delivery
    const message = turn?.events.find((event) => event.message_id)?.message_id
    expect(message).toBeTruthy()
    const projects = (await call('/projects?limit=200')) as { items: { id: string; name: string }[] }
    const projectId = projects.items.find((p) => p.name === project)?.id
    await call('/tasks', { project_id: projectId, title: text, state: 'backlog' }, message!)
    await call(`/orchestrator/turns/${turn!.id}/message`, { body: reply })

    await page.reload()
    await expect(page.getByTestId('chat-state')).toContainText('has worked on what is new since')
    await expect(page.getByRole('article').filter({ hasText: reply })).toBeVisible()
    const asked = page.getByRole('article').filter({ hasText: text }).first()
    await expect(asked.getByRole('list', { name: 'What came of it' })).toContainText(text)
  })

  test('rules pasted at once come out of the export as the same text', async ({ page }) => {
    const project = unique('rules')
    await createProject(page, project)
    await page.goto('/en-US/projects')
    const listed = await page.request.get(`${apiUrl}/v1/projects?limit=200`)
    const { items } = (await listed.json()) as { items: { name: string; repository_url: string }[] }
    const address = items.find((item) => item.name === project)!.repository_url
    const text = [
      `- ${unique('Ask before you cancel a task')}`,
      `- ${unique('Never stop a run at night')}`,
      '',
      `## ${address}`,
      `- ${unique('Releases wait for a person')}`,
      '',
    ].join('\n')

    try {
      await page.goto('/en-US/settings?tab=orchestrator')
      const rules = page.getByRole('region', { name: 'Your rules' })
      await rules.getByRole('button', { name: 'Add several rules' }).click()
      const dialog = page.getByRole('dialog')
      await dialog.getByLabel('Rules', { exact: true }).fill(text)
      await dialog.getByRole('button', { name: 'Save rules' }).click()
      await expect(dialog).toHaveCount(0)
      await page.reload()
      await expect(rules.getByRole('listitem')).toHaveCount(3)
      await rules.getByRole('button', { name: 'Export', exact: true }).click()
      await expect(dialog.getByTestId('rules-export')).toContainText(address)
      expect(await dialog.getByTestId('rules-export').textContent()).toBe(text)
    } finally {
      // The rules are one list for the whole server, and other files run on it.
      const response = await page.request.get(`${apiUrl}/v1/orchestrator/rules`)
      const all = (await response.json()) as { items: { id: string }[] }
      for (const rule of all.items) {
        await page.request.delete(`${apiUrl}/v1/orchestrator/rules/${rule.id}`, {
          headers: { Origin: new URL(page.url()).origin },
        })
      }
    }
  })
})
