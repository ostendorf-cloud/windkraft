// SPDX-License-Identifier: Elastic-2.0

import type { Page, Request } from '@playwright/test'
import { instanceLabel } from '../e2e/own-server.ts'
import { createProject, createTask, expect, expectUser, signedOut, signIn, test, unique } from './fixtures'

/** Opens what the panel of a task keeps behind "More". */
async function more(page: Page) {
  await page.getByRole('button', { name: 'More', exact: true }).click()
  await expect(page.getByTestId('task-more')).toBeVisible()
}

test.describe('without a session', () => {
  test.use({ storageState: signedOut, allowStatuses: [401] })

  test('a page goes to the login page and keeps the way back', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await expect(page).toHaveURL(/\/en-US\/login\?return_to=(%2F|\/)en-US(%2F|\/)tasks/)
    await expect(page.getByRole('heading', { name: 'Sign in', level: 1 })).toBeVisible()
    await expect(page).toHaveTitle(/Sign in - Windkraft$/)
    const brand = page.getByRole('paragraph').filter({ has: page.getByTestId('instance-badge') })
    await expect(brand).toBeVisible()
    await expect(brand).toContainText('Windkraft')
  })
})

test.describe('with the real sign-in', () => {
  // The session ends in one test, and the app then asks the server once more and gets 401.
  // Signing out of the shared session would end it for every later test.
  test.use({ storageState: signedOut, allowStatuses: [401] })

  test('signing in through the GitHub stand-in leads into the app as octocat', async ({ page, context }) => {
    await page.goto('/en-US/login')
    await expect(page.getByText(/^Server version /)).toHaveCount(0)
    await expect(page.getByTestId('instance-badge')).toHaveText(instanceLabel())
    const me = page.waitForResponse((response) => response.url().endsWith('/v1/me') && response.ok())
    await signIn(page)
    const { server_version } = await (await me).json()
    expect(server_version).toBeTruthy()
    // The hidden phone header holds a second badge, so the one of the sidebar is named.
    const sidebar = page.getByRole('complementary', { name: 'Sidebar' })
    await expect(sidebar.getByTestId('instance-badge')).toHaveText(instanceLabel())
    await expect(sidebar.getByText(`Server version ${server_version}`, { exact: true })).toHaveCount(1)
    await expect(page).not.toHaveURL(/\/login/)
    // The session is the cookie of the real server, not a fake.
    const cookies = await context.cookies()
    expect(cookies.map((cookie) => cookie.name)).not.toContain('mock_session')
    await page.reload()
    await expect(page.getByRole('button', { name: /Account menu/ })).toBeVisible()
    await expectUser(page, 'octocat')
  })

  test('signing out ends the session, also after a reload', async ({ page }) => {
    await signIn(page)
    await page.getByRole('button', { name: /Account menu/ }).click()
    await page.getByRole('menuitem', { name: 'Sign out' }).click()
    await expect(page).toHaveURL(/\/en-US\/login/)
    await page.reload()
    await expect(page).toHaveURL(/\/en-US\/login/)
    await expect(page.getByRole('button', { name: 'Sign in with GitHub' })).toBeVisible()
    await page.goto('/en-US/tasks')
    await expect(page).toHaveURL(/\/en-US\/login/)
  })
})

test.describe('with a session', () => {
  // A chat that the upgrade converted has the ID of its task, so any task stands for one here.
  test('an old link to a chat leads to the task with its ID', async ({ page }) => {
    const project = unique('links')
    const title = unique('Converted chat')
    await createProject(page, project)
    await createTask(page, project, title)
    const tasks = await (await page.request.get(`${process.env.E2E_API_URL}/v1/tasks?q=${title}`)).json()

    await page.goto(`/de-DE/initiatives/${tasks.items[0].id}`)
    await expect(page).toHaveURL(new RegExp(`/de-DE/tasks/${tasks.items[0].id}$`))
    await expect(page.getByRole('heading', { name: title })).toBeVisible()
  })

  test('a task is created, changed and kept by the server', async ({ page }) => {
    const project = unique('shop')
    const title = unique('Export orders')
    await createProject(page, project)
    await createTask(page, project, title)

    await expect(page.getByRole('link', { name: new RegExp(title) })).toBeVisible()
    await page.getByRole('link', { name: new RegExp(title) }).click()
    // The task opens as a side panel of the list.
    const detail = page.getByRole('region', { name: 'Task details' })
    await expect(detail.getByRole('heading', { name: title })).toBeVisible()

    await detail.getByRole('button', { name: 'Change priority' }).click()
    await page.getByRole('menuitemradio', { name: 'Urgent' }).click()
    await expect(page.getByText('Priority changed')).toBeVisible()
    await more(page)
    const comment = unique('Looks good')
    await detail.getByLabel('New comment').fill(comment)
    await detail.getByRole('button', { name: 'Add comment' }).click()
    await expect(detail.getByText(comment)).toBeVisible()

    // The answers come from the server, not from the cache of the app.
    const requests = new Map<Request, string>()
    const apiOrigin = new URL(process.env.E2E_API_URL!).origin
    const note = (request: Request, state: string) => {
      if (new URL(request.url()).origin === apiOrigin) requests.set(request, state)
    }
    const pending = (request: Request) => note(request, 'pending')
    const failed = (request: Request) => note(request, request.failure()?.errorText ?? 'failed')
    page.on('request', pending)
    page.on('requestfailed', failed)
    try {
      await page.reload()
      await expect(detail.getByRole('heading', { name: title })).toBeVisible()
    } catch (error) {
      const shown = (await detail.count()) > 0
      const busy = shown && (await detail.locator('[aria-busy="true"]').count()) > 0
      const panel = shown ? await detail.ariaSnapshot({ timeout: 1000 }).catch(String) : 'missing'
      const network = Array.from(requests, ([request, state]) => {
        const status = state === 'pending' ? (request.existingResponse()?.status() ?? state) : state
        return `${request.method()} ${new URL(request.url()).pathname}: ${status}`
      })
      throw new Error(
        [
          `${error}`,
          `Page: ${await page.title()} (${new URL(page.url()).pathname})`,
          `Task details (busy: ${busy}): ${panel}`,
          'API requests during reload:',
          ...network,
        ].join('\n'),
        { cause: error },
      )
    } finally {
      page.off('request', pending)
      page.off('requestfailed', failed)
    }
    await more(page)
    await expect(detail).toContainText('urgent priority')
    await expect(detail.getByText(comment)).toBeVisible()

    // A second task waits for the first and is then started anyway.
    // A task of the dialog starts at the planning. This one enters at the queue step before
    // the implementation, where it waits.
    const second = unique('Show the export')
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
    await more(page)
    await detail.getByRole('button', { name: 'Edit the task' }).click()
    const edit = page.getByRole('dialog', { name: 'Edit task' })
    const branch = `fix/export-${(await created.json()).number}`
    await expect(edit.getByText(/server uses the task title/)).toBeVisible()
    await edit.getByLabel('Branch').fill(branch)
    await edit.getByRole('combobox', { name: 'Waits for' }).fill(title)
    await page.getByRole('option', { name: new RegExp(title) }).click()
    await edit.getByRole('button', { name: 'Save' }).click()
    await expect(edit).toBeHidden()
    await page.reload()
    await expect(detail.getByText(branch, { exact: true })).toBeVisible()
    await more(page)

    // No runner is connected: the task stands on the queue step and the server holds it there.
    await expect(detail.getByText('Starts by itself when these tasks are done.')).toBeVisible()
    await expect(
      page.getByRole('link', { name: new RegExp(second), includeHidden: true }).first(),
    ).toContainText('Waits for #')
    await detail.getByRole('button', { name: 'Start anyway' }).click()
    await expect(detail.getByText('Started anyway', { exact: true })).toBeVisible()
    await page.reload()
    await more(page)
    await expect(detail.getByText('Started anyway', { exact: true })).toBeVisible()

    // The search runs on the server: by the title without regard to case, then by the number.
    await page.goto('/en-US/tasks')
    const search = page.getByRole('searchbox', { name: 'Search' })
    await search.fill(title.toUpperCase())
    const match = page.getByRole('link', { name: new RegExp(title) })
    await expect(match).toBeVisible()
    const number = /#(\d+)/.exec((await match.textContent()) ?? '')?.[1]
    await search.fill(`#${number}`)
    await expect(page.getByRole('link', { name: /#\d+/ }).first()).toContainText(title)
    await search.fill('no task says this')
    await expect(page.getByText('No matching task')).toBeVisible()
  })

  test('the sessions are filtered by a project of the server', async ({ page }) => {
    const project = unique('billing')
    await createProject(page, project)
    await page.goto('/en-US/sessions')
    // The stack has no runner, so no session exists: the server accepts the filter and answers an empty page.
    const answer = page.waitForResponse((response) => response.url().includes('project_id='))
    await page.getByLabel('Project').selectOption({ label: project })
    expect((await answer).status()).toBe(200)
    await expect(page).toHaveURL(/project=/)
    await expect(page.getByText('No sessions found')).toBeVisible()
  })

  test('the Activity page reads both run reports', async ({ page }) => {
    await page.goto('/en-US/activity')
    await expect(page.getByRole('heading', { name: 'Activity', level: 1 })).toBeVisible()
    await expect(page.getByTestId('activity-live')).toContainText(
      /No run was live in this range\.|Slots today|Runner/,
    )
    await expect(page.getByTestId('activity-endings')).toBeVisible()
    await expect(page.getByRole('alert')).toHaveCount(0)
  })

  test('the view Hold-ups reads all four activity operations', async ({ page }) => {
    const answers = ['today', 'tasks', 'resources', 'reading'].map((name) =>
      page.waitForResponse((r) => new URL(r.url()).pathname.endsWith(`/v1/activity/${name}`)),
    )
    await page.goto('/en-US/activity?view=hold-ups')
    for (const answer of answers) expect((await answer).status()).toBe(200)
    await expect(page.getByTestId('activity-reading-findings')).toBeVisible()
    await expect(page.getByTestId('today-open')).toBeVisible()
    await expect(page.getByRole('alert')).toHaveCount(0)
  })

  test('the view Orchestrator reads its report', async ({ page }) => {
    const answer = page.waitForResponse((r) =>
      new URL(r.url()).pathname.endsWith('/v1/activity/orchestrator'),
    )
    await page.goto('/en-US/activity?view=orchestrator')
    expect((await answer).status()).toBe(200)
    await expect(
      page.getByText('No work of the orchestrator').or(page.getByTestId('orchestrator-turns')),
    ).toBeVisible()
    await expect(page.getByRole('alert')).toHaveCount(0)
  })

  test('the view "Results" reads the statistics and lists tasks', async ({ page }) => {
    await page.goto('/en-US/activity?view=results')
    await expect(page.getByTestId('results-returns')).toContainText('All returns')
    await expect(page.getByTestId('results-returns')).toContainText('Automatic returns before review · 0')
    await expect(page.getByTestId('results-findings')).toContainText('Filed')
    await page.goto('/en-US/activity/tasks?metric=returned')
    await expect(page.getByRole('heading', { name: 'Tasks behind the number', level: 1 })).toBeVisible()
    await expect(page.getByRole('alert')).toHaveCount(0)
  })
})

test.describe('a concept task', () => {
  test('is created with the workflow Concept and names it', async ({ page }) => {
    const project = unique('idea')
    const title = unique('Page the list')
    await createProject(page, project)
    await page.goto('/en-US/tasks')
    await page
      .getByRole('button', { name: /New task/ })
      .first()
      .click()
    const dialog = page.getByRole('dialog', { name: 'New task' })
    await dialog.getByLabel('Project').selectOption({ label: project })
    await dialog.getByLabel('Workflow').selectOption({ label: 'Concept' })
    await dialog.getByLabel('Title').fill(title)
    await dialog.getByRole('button', { name: 'Create task' }).click()
    await expect(page.getByText(/Task \d+ created/)).toBeVisible()

    // The server keeps the workflow of the task.
    const api = process.env.E2E_API_URL!
    const list = await (await page.request.get(`${api}/v1/tasks?q=${title}`)).json()
    const task = await (await page.request.get(`${api}/v1/tasks/${list.items[0].id}`)).json()
    const workflows = await (await page.request.get(`${api}/v1/workflows`)).json()
    const concept = workflows.items.find((item: { name: string }) => item.name === 'Concept')
    expect(task.workflow_id).toBe(concept.id)
    expect(task.description_locked).toBe(false)
  })
})

for (const saving of [false, true]) {
  test(`Back isolates the task editor with a ${saving ? 'pending save' : 'draft'}`, async ({ page }) => {
    const project = unique('history')
    const first = unique('First')
    const second = unique('Second')
    await createProject(page, project)
    await createTask(page, project, first)
    await createTask(page, project, second)
    const select = async (title: string) => {
      await page.getByRole('link', { name: new RegExp(title) }).click()
      await expect(page.getByRole('heading', { name: title })).toBeVisible()
      return new URL(page.url()).searchParams.get('task')
    }
    const a = await select(first)
    await page.keyboard.press('Escape')
    await expect(page.getByTestId('side-panel')).toHaveCount(0)
    const b = await select(second)
    const edit = page.getByRole('button', { name: 'Edit the task' })
    const dialog = page.getByRole('dialog', { name: 'Edit task' })
    await more(page)
    await edit.click()
    const draft = unique('Changed')
    await dialog.getByLabel('Title').fill(draft)
    await dialog.getByLabel('Branch').fill('')
    const url = (id: string | null) => `${process.env.E2E_API_URL}/v1/tasks/${id}`
    const gate = Promise.withResolvers<boolean>()
    if (saving) {
      await page.route(url(b), async (route) => {
        if (route.request().method() === 'PATCH') await gate.promise
        await route.continue()
      })
      const patch = page.waitForRequest((r) => r.method() === 'PATCH')
      await dialog.getByRole('button', { name: 'Save' }).click()
      expect((await patch).url()).toBe(url(b))
    }
    await page.goBack()
    await expect(dialog).toBeHidden()
    await select(first)
    await more(page)
    await edit.click()
    await expect(dialog.getByLabel('Title')).toHaveValue(first)
    if (saving) {
      const response = page.waitForResponse((r) => r.request().method() === 'PATCH')
      gate.resolve(true)
      expect((await response).ok()).toBe(true)
    }
    expect(await (await page.request.get(url(a))).json()).toMatchObject({ title: first })
    expect(await (await page.request.get(url(b))).json()).toMatchObject({ title: saving ? draft : second })
    await expect(dialog.getByLabel('Title')).toHaveValue(first)
  })
}

test('two task editors preserve unrelated edits after reload', async ({ page, context }) => {
  const project = unique('tabs')
  const title = unique('Initial')
  await createProject(page, project)
  await createTask(page, project, title)
  await page.getByRole('link', { name: new RegExp(title) }).click()
  await expect(page.getByRole('heading', { name: title })).toBeVisible()
  const other = await context.newPage()
  await other.goto(page.url())
  for (const tab of [page, other]) {
    await more(tab)
    await tab.getByRole('button', { name: 'Edit the task' }).click()
  }
  const changed = unique('Revised')
  const description = unique('Details')
  for (const [tab, field, value] of [
    [page, 'Title', changed],
    [other, 'Description', description],
  ] as const) {
    const dialog = tab.getByRole('dialog', { name: 'Edit task' })
    await dialog.getByLabel(field).fill(value)
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog).toBeHidden()
  }
  const id = new URL(page.url()).searchParams.get('task')
  expect(await (await page.request.get(`${process.env.E2E_API_URL}/v1/tasks/${id}`)).json()).toMatchObject({
    title: changed,
    description,
  })
  await page.reload()
  await expect(page.getByRole('heading', { name: changed })).toBeVisible()
  await page.getByRole('button', { name: 'Description', exact: true }).click()
  await expect(page.getByText(description, { exact: true })).toBeVisible()
})
