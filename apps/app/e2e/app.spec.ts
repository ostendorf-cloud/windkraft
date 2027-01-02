// SPDX-License-Identifier: Elastic-2.0

import type { BrowserContext, Page } from '@playwright/test'
import {
  accessibilityFindings,
  apiOrigin,
  expect,
  expectFormFits,
  expectPending,
  expectRetryWithEnter,
  holdRequests,
  openStream,
  readable,
  serverError,
  signIn,
  taskId,
  test,
} from './fixtures'

test.describe('without a session', () => {
  test.use({ allowStatuses: [401] })

  test('a page goes to the login page and keeps the way back', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await expect(page).toHaveURL(/\/en-US\/login\?return_to=(%2F|\/)en-US(%2F|\/)tasks/)
    await expect(page.getByRole('heading', { name: 'Sign in', level: 1 })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Sign in with GitHub' })).toBeVisible()
  })

  test('the login page speaks German under /de-DE', async ({ page }) => {
    await page.goto('/de-DE/login')
    await expect(page.getByRole('heading', { name: 'Anmelden', level: 1 })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Mit GitHub anmelden' })).toBeVisible()
  })

  test('the login page has no imprint and no privacy link when the settings name none', async ({ page }) => {
    await page.goto('/en-US/login')
    await expect(page.getByRole('heading', { name: 'Sign in', level: 1 })).toBeVisible()
    await expect(page.getByRole('navigation', { name: 'Legal' })).toHaveCount(0)
  })

  for (const [locale, nav, imprint, privacy] of [
    ['en-US', 'Legal', 'Imprint', 'Privacy policy'],
    ['de-DE', 'Rechtliches', 'Impressum', 'Datenschutz'],
  ] as const) {
    test(`the login page links the imprint and the privacy policy in ${locale}`, async ({ page }) => {
      await page.route('**/config.json', (route) =>
        route.fulfill({
          json: {
            api_url: apiOrigin,
            imprint_url: 'https://legal.example.test/imprint',
            privacy_url: 'https://legal.example.test/privacy',
          },
        }),
      )
      await page.goto(`/${locale}/login`)
      const links = page.getByRole('navigation', { name: nav })
      for (const [name, href] of [
        [imprint, 'https://legal.example.test/imprint'],
        [privacy, 'https://legal.example.test/privacy'],
      ] as const) {
        const link = links.getByRole('link', { name })
        await expect(link).toHaveAttribute('href', href)
        await expect(link).toHaveAttribute('target', '_blank')
        await expect(link).toHaveAttribute('rel', 'noopener noreferrer')
      }
      expect(await accessibilityFindings(page)).toEqual([])
    })
  }

  test('the error of a failed sign-in shows on the login page, from any path', async ({ page }) => {
    await page.goto('/en-US/tasks?error=login_not_allowed')
    await expect(page.getByRole('alert')).toHaveText('This GitHub account is not allowed to sign in.')
    expect(page.url()).not.toMatch(/return_to=[^&]*error/)

    await page.goto('/?error=login_not_allowed')
    await expect(page.getByRole('alert')).toHaveText('This GitHub account is not allowed to sign in.')
  })

  test('signing in leads back into the app', async ({ page }) => {
    await page.goto('/en-US/login')
    await page.getByRole('button', { name: 'Sign in with GitHub' }).click()
    await expect(page).toHaveURL(/\/en-US\/inbox/)
    await expect(page.getByRole('heading', { name: 'Needs you (2)', level: 1 })).toBeVisible()
  })

  test('the language switch on the login page keeps the page', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 640 })
    await page.goto('/en-US/login')
    await page.getByRole('button', { name: 'Language: English' }).click()
    await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
    await expect(page).toHaveURL(/\/de-DE\/login/)
    await expect(page.getByRole('heading', { name: 'Anmelden', level: 1 })).toBeVisible()
  })
})

test.describe('with a session', () => {
  test.beforeEach(async ({ context }) => {
    await signIn(context)
  })

  test.describe('signing out', () => {
    test.use({ allowStatuses: [401] })
    test('the server version stands alone and disappears on sign out', async ({ page }) => {
      await page.goto('/en-US/tasks')
      const row = page.getByRole('navigation', { name: 'Legal' })
      await expect(row.getByText('Server version 1.2.3')).toHaveCount(1)
      await expect(row.getByText('v1.2.3', { exact: true })).toBeVisible()
      await expect(row.getByRole('link')).toHaveCount(0)
      await page.getByRole('button', { name: 'Account menu' }).click()
      await page.getByRole('menuitem', { name: 'Sign out' }).click()
      await expect(page).toHaveURL(/\/login/)
      await expect(page.getByText('v1.2.3')).toHaveCount(0)
      await expect(row).toHaveCount(0)
    })
  })
  for (const [imprint, privacy, version, text] of [
    [false, false, undefined, ''],
    [true, false, undefined, ''],
    [false, true, 'v1.2.3', 'v1.2.3'],
    [true, true, '1.2.3-rc.1', 'v1.2.3-rc.1'],
    [false, false, '0.7.2-main.42.g45f9680', '0.7.2-main.42.g45f9680'],
    [false, false, 'dev', 'dev'],
    [false, false, '  ', ''],
  ] as const) {
    test(`German footer with imprint ${imprint}, privacy ${privacy} and version "${version}"`, async ({
      page,
    }) => {
      await page.route('**/v1/me', async (route) => {
        const response = await route.fetch()
        await route.fulfill({ response, json: { ...(await response.json()), server_version: version } })
      })
      await page.route('**/config.json', (route) =>
        route.fulfill({
          json: {
            api_url: apiOrigin,
            imprint_url: imprint ? 'https://legal.example.test/imprint' : null,
            privacy_url: privacy ? 'https://legal.example.test/privacy' : null,
          },
        }),
      )
      await page.goto('/de-DE/tasks')
      await expect(page.getByRole('heading', { name: 'Aufgaben', exact: true })).toBeVisible()
      const row = page.getByRole('navigation', { name: 'Rechtliches' })
      await expect(row).toHaveCount(imprint || privacy || text ? 1 : 0)
      await expect(row.getByRole('link')).toHaveCount(Number(imprint) + Number(privacy))
      if (text) {
        await expect(row.getByText(text, { exact: true })).toBeVisible()
        await expect(row.getByText(`Serverversion ${version}`)).toHaveCount(1)
      }
    })
  }
  test('the shell links the imprint and the privacy policy only when they are set', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeVisible()
    await expect(page.getByRole('navigation', { name: 'Legal' }).getByRole('link')).toHaveCount(0)

    await page.route('**/config.json', (route) =>
      route.fulfill({
        json: { api_url: apiOrigin, imprint_url: 'https://legal.example.test/imprint' },
      }),
    )
    await page.goto('/en-US/tasks')
    const legal = page.getByRole('navigation', { name: 'Legal' })
    await expect(legal.getByRole('link', { name: 'Imprint' })).toHaveAttribute(
      'href',
      'https://legal.example.test/imprint',
    )
    await expect(legal.getByRole('link', { name: 'Privacy policy' })).toHaveCount(0)
  })

  test('the task list shows the tasks, the suggestion marker and the shortcut', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeVisible()
    await expect(page.getByRole('link', { name: /Fix login redirect/ })).toBeVisible()
    await expect(page.getByText('Suggestion: Skill')).toBeVisible()
    await expect(page.getByRole('button', { name: /New task/ })).toContainText('C')
  })

  test('a filter lives in the URL', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await page.getByLabel('State').selectOption('needs_attention')
    await expect(page).toHaveURL(/state=needs_attention/)
    await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeHidden()
    await page.reload()
    await expect(page.getByLabel('State')).toHaveValue('needs_attention')
  })

  test('the filter "All except canceled/done" hides finished tasks', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await expect(page.getByRole('link', { name: /Ship the release/ })).toBeVisible()
    await page.getByLabel('State').selectOption({ label: 'All except canceled/done' })
    await expect(page).toHaveURL(/state=open/)
    await expect(page.getByRole('link', { name: /Ship the release/ })).toBeHidden()
    await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeVisible()
    await page.reload()
    await expect(page.getByLabel('State')).toHaveValue('open')
  })

  test('a task is created with the keyboard shortcut', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeVisible()
    await page.keyboard.press('c')
    const dialog = page.getByRole('dialog', { name: 'New task' })
    await expect(dialog).toBeVisible()

    // An empty title is refused next to its field, without a request.
    await dialog.getByRole('button', { name: 'Create task' }).click()
    await expect(dialog.getByText('This field is required.')).toBeVisible()

    await dialog.getByLabel('Title').fill('Export the orders')
    await dialog.getByLabel('Description').fill('Write **CSV**.')
    await dialog.getByRole('tab', { name: 'Preview' }).click()
    await expect(dialog.locator('strong')).toHaveText('CSV')
    await dialog.getByRole('tab', { name: 'Write' }).click()
    await dialog.getByLabel('Priority').selectOption('high')
    await dialog.getByRole('button', { name: 'Create task' }).click()

    await expect(page.getByText('Task 7 created')).toBeVisible()
    await expect(page.getByRole('link', { name: /Export the orders/ })).toBeVisible()
  })

  for (const [locale, note] of [
    ['en-US', /GitHub's API limit is reached\. The check goes on by itself at .*10.*\./],
    ['de-DE', /Das API-Limit von GitHub ist erreicht\. Die Prüfung läuft um .*:10 von selbst weiter\./],
  ] as const) {
    test(`a check that waits for the limit of GitHub says so at phone width, ${locale}`, async ({ page }) => {
      await page.setViewportSize({ width: 360, height: 740 })
      await page.route(`**/tasks/${taskId(1)}`, async (route) => {
        if (route.request().resourceType() === 'document') return route.fallback()
        const response = await route.fetch()
        const task = await response.json()
        await route.fulfill({
          response,
          json: { ...task, step_status: 'checking', check_limited_until: '2026-12-22T11:10:00Z' },
        })
      })
      await page.goto(`/${locale}/tasks/${taskId(1)}`)
      await expect(page.getByRole('status').filter({ hasText: note })).toBeVisible()
      const overflow = await page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
      )
      expect(overflow).toBeLessThanOrEqual(0)
    })
  }

  test('the task detail names the branch and says it is not pushed yet', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(1)}`)
    await expect(page.getByTestId('task-facts')).toContainText('windkraft/1')
    await expect(page.getByTestId('task-handover')).toContainText('not pushed yet')
  })

  test('a task is created with a branch name', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeVisible()
    await page.keyboard.press('c')
    const dialog = page.getByRole('dialog', { name: 'New task' })
    await dialog.getByLabel('Title').fill('Export the orders')
    await dialog.getByLabel('Branch').fill('feat/export-orders')
    await dialog.getByRole('button', { name: 'Create task' }).click()
    await expect(page.getByText('Task 7 created')).toBeVisible()
    await page.getByRole('link', { name: /Export the orders/ }).click()
    await expect(page.getByText('feat/export-orders', { exact: true })).toBeVisible()
  })

  test('a branch with a bad name is refused next to the field', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeVisible()
    await page.keyboard.press('c')
    const dialog = page.getByRole('dialog', { name: 'New task' })
    await dialog.getByLabel('Title').fill('Export the orders')
    await dialog.getByLabel('Branch').fill('Bad Name')
    await dialog.getByRole('button', { name: 'Create task' }).click()
    await expect(dialog.getByText('The format is not valid.')).toBeVisible()
  })

  test('the edit dialog locks the branch while a run uses it', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(1)}`)
    await page.getByRole('button', { name: 'Edit the task' }).click()
    const dialog = page.getByRole('dialog', { name: 'Edit task' })
    await expect(dialog.getByLabel('Branch')).toBeDisabled()
    await expect(dialog.getByText('The branch is in use by a run.')).toBeVisible()
  })

  for (const locale of ['en-US', 'de-DE']) {
    for (const colorScheme of ['light', 'dark'] as const) {
      test(`branch collision on a phone (${locale}, ${colorScheme})`, async ({ page }) => {
        await page.setViewportSize({ width: 375, height: 780 })
        await page.emulateMedia({ colorScheme })
        const session = '0192f0a0-0000-7000-8000-000000000600'
        const guidance =
          'The branch feat/export exists on the remote and does not belong to this task; wait until the run ends, open Edit task, set Branch to an unused name, save and retry'
        await page.route(`**/v1/sessions/${session}`, async (route) => {
          const response = await route.fetch()
          const json = await response.json()
          json.runs[0].failure_detail = guidance
          await route.fulfill({ response, json })
        })
        await page.goto(`/${locale}/sessions/${session}`)
        await expect(page.getByText(guidance)).toBeVisible()
        const german = locale === 'de-DE'
        for (const n of [1, 2, 3]) {
          await page.goto(`/${locale}/tasks/${taskId(n)}`)
          await page.getByRole('button', { name: german ? 'Aufgabe bearbeiten' : 'Edit the task' }).click()
          const dialog = page.getByRole('dialog', { name: german ? 'Aufgabe bearbeiten' : 'Edit task' })
          const field = dialog.getByLabel('Branch')
          if (n !== 3) {
            await expect(field).toBeDisabled()
            continue
          }
          await expect(
            dialog.getByText(german ? /nimmt der Server den Aufgabentitel/ : /server uses the task title/),
          ).toBeVisible()
          await field.fill('fix/free-name')
          await dialog.getByRole('button', { name: german ? 'Speichern' : 'Save' }).click()
          await expect(page.getByText('fix/free-name', { exact: true })).toBeVisible()
        }
      })
    }
  }

  test('the editor sends only edited fields', async ({ page }) => {
    await page.request.patch(`${apiOrigin}/v1/tasks/${taskId(3)}`, {
      data: { limits: { cost_usd: 2, runs: 5, run_seconds: 61 }, blocked_by: [taskId(2)] },
    })
    await page.goto(`/en-US/tasks/${taskId(3)}`)
    for (const description of ['Updated text', '']) {
      await page.getByRole('button', { name: 'Edit the task' }).click()
      const dialog = page.getByRole('dialog', { name: 'Edit task' })
      await dialog.getByLabel('Description').fill(description)
      await dialog.getByLabel('Branch').fill('')
      const patch = page.waitForRequest((r) => r.method() === 'PATCH')
      await dialog.getByRole('button', { name: 'Save' }).click()
      expect((await patch).postDataJSON()).toEqual({ description })
      await expect(dialog).toBeHidden()
    }

    await page.getByRole('button', { name: 'Edit the task' }).click()
    const dialog = page.getByRole('dialog', { name: 'Edit task' })
    await expect(dialog.getByLabel('Run time (minutes)')).toHaveValue('1.02')
    await dialog.getByLabel('Runs', { exact: true }).fill('')
    await dialog.getByRole('button', { name: 'Remove the dependency on task 2' }).click()
    const patch = page.waitForRequest((r) => r.method() === 'PATCH')
    await dialog.getByRole('button', { name: 'Save' }).click()
    expect((await patch).postDataJSON()).toEqual({
      limits: { cost_usd: 2, runs: null, run_seconds: 61 },
      blocked_by: [],
    })
    await expect(dialog).toBeHidden()
  })

  test('the branch can change in the edit dialog until it is pushed', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(3)}`)
    await page.getByRole('button', { name: 'Edit the task' }).click()
    const dialog = page.getByRole('dialog', { name: 'Edit task' })
    await expect(dialog.getByLabel('Branch')).toBeEnabled()
    await dialog.getByLabel('Branch').fill('fix/cursor')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('fix/cursor', { exact: true })).toBeVisible()
  })

  test('the edit dialog locks the branch once it is pushed', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(2)}`)
    await page.getByRole('button', { name: 'Edit the task' }).click()
    const dialog = page.getByRole('dialog', { name: 'Edit task' })
    await expect(dialog.getByLabel('Branch')).toBeDisabled()
    await expect(
      dialog.getByText('The branch is on the remote. Its name cannot change any more.'),
    ).toBeVisible()
  })

  test('the level of a new task starts at the default of its project and can change', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await page.getByRole('button', { name: /New task/ }).click()
    const dialog = page.getByRole('dialog', { name: 'New task' })
    const level = dialog.getByLabel('How much the agent asks')
    await expect(level).toHaveValue('owner_decisions')
    await dialog.getByLabel('Title').fill('Ask less')
    await level.selectOption('everything')
    const request = page.waitForRequest((r) => r.url().endsWith('/v1/tasks') && r.method() === 'POST')
    await dialog.getByRole('button', { name: 'Create task' }).click()
    expect(((await request).postDataJSON() as { ask_level: string }).ask_level).toBe('everything')
    await expect(page.getByText('Task 7 created')).toBeVisible()
  })

  test('a new task can name its workflow', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await page.getByRole('button', { name: /New task/ }).click()
    const dialog = page.getByRole('dialog', { name: 'New task' })
    const workflow = dialog.getByLabel('Workflow')
    await expect(workflow.locator('option').first()).toHaveText('Workflow of the project (Default)')
    await dialog.getByLabel('Title').fill('A concept')
    await workflow.selectOption({ label: 'Default' })
    const request = page.waitForRequest((r) => r.method() === 'POST' && r.url().endsWith('/v1/tasks'))
    await dialog.getByRole('button', { name: 'Create task' }).click()
    expect(((await request).postDataJSON() as { workflow_id?: string }).workflow_id).toBeTruthy()
  })

  test('the edit dialog locks a description that waits for approval', async ({ page, request }) => {
    await request.post(`${apiOrigin}/__mock/lock-description/${taskId(3)}`)
    await page.goto(`/en-US/tasks/${taskId(3)}`)
    await page.getByRole('button', { name: 'Edit the task' }).click()
    const dialog = page.getByRole('dialog', { name: 'Edit task' })
    await expect(dialog.getByLabel('Description')).toBeDisabled()
    await expect(dialog.getByText('The description waits for approval and cannot change.')).toBeVisible()
    await dialog.getByLabel('Title').fill('A new title')
    const patch = page.waitForRequest((r) => r.method() === 'PATCH')
    await dialog.getByRole('button', { name: 'Save' }).click()
    expect((await patch).postDataJSON()).not.toHaveProperty('description')
    await expect(page.getByRole('heading', { name: 'A new title', level: 1 })).toBeVisible()
  })

  test('a task can start in the backlog', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await page.getByRole('button', { name: /New task/ }).click()
    const dialog = page.getByRole('dialog', { name: 'New task' })
    await dialog.getByLabel('Title').fill('Later')
    await dialog.getByLabel('Start in the backlog').click()
    await dialog.getByRole('button', { name: 'Create task' }).click()
    await expect(page.getByRole('link', { name: /Later/ })).toContainText('Backlog')
  })

  test('the full view shows the task, the workflow and safe Markdown', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(1)}`)
    await expect(page.getByRole('heading', { name: 'Add cursor pagination', level: 1 })).toBeVisible()
    await expect(page.getByRole('list', { name: 'Steps of the workflow' })).toBeVisible()
    await expect(page.locator('[aria-current="step"]')).toContainText('Implement')
    await expect(page.getByText('The order list needs a cursor.')).toBeVisible()
    // Raw HTML in the text is shown as text. It is not part of the page.
    await expect(page.locator('img[src="x"]')).toHaveCount(0)
    await expect(page.getByText('<img src=x onerror=alert(1)>')).toBeVisible()
  })

  test('the priority and the title can change, a comment can be added', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(1)}`)
    await page.getByRole('button', { name: 'Change priority' }).click()
    await page.getByRole('menuitemradio', { name: 'Urgent' }).click()
    await expect(page.getByText('Priority changed')).toBeVisible()

    await page.getByRole('button', { name: 'Edit the task' }).click()
    const dialog = page.getByRole('dialog', { name: 'Edit task' })
    await dialog.getByLabel('Title').fill('Add cursor pagination to the list')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(
      page.getByRole('heading', { name: 'Add cursor pagination to the list', level: 1 }),
    ).toBeVisible()

    await page.getByLabel('New comment').fill('Looks good.')
    await page.getByRole('button', { name: 'Add comment' }).click()
    await expect(page.getByText('Looks good.')).toBeVisible()
  })

  test('an edit with an empty title is refused next to the field and focuses it', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(1)}`)
    await page.getByRole('button', { name: 'Edit the task' }).click()
    const dialog = page.getByRole('dialog', { name: 'Edit task' })
    await dialog.getByLabel('Title').fill('   ')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog.getByText('This field is required.')).toBeVisible()
    await expect(dialog.getByLabel('Title')).toBeFocused()
    await dialog.getByLabel('Description').fill('Kept text')
    await expect(dialog.getByLabel('Description')).toHaveValue('Kept text')
  })

  test('a priority change shows a toast inside the window', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(1)}`)
    await page.getByRole('button', { name: 'Change priority' }).click()
    await page.getByRole('menuitemradio', { name: 'Urgent' }).click()
    const toast = page.getByText('Priority changed')
    await expect(toast).toBeVisible()
    // The toast slides in. It ends inside the window, not below it.
    await expect
      .poll(async () => {
        const box = await toast.boundingBox()
        const viewport = page.viewportSize()
        if (!box || !viewport) return false
        return (
          box.x >= 0 &&
          box.y >= 0 &&
          box.x + box.width <= viewport.width &&
          box.y + box.height <= viewport.height
        )
      })
      .toBe(true)
  })

  test.describe('with live events', () => {
    test.use({ liveEvents: true })

    test('the focus stays in the comment field while a live event reads the task again', async ({
      page,
      request,
    }) => {
      await page.goto(`/en-US/tasks/${taskId(1)}`)
      const field = page.getByLabel('New comment')
      await field.click()
      await field.pressSequentially('first ')
      const reread = page.waitForResponse((response) => response.url().endsWith(`/tasks/${taskId(1)}`))
      await request.post(`${apiOrigin}/__mock/emit/task`)
      await reread
      await field.pressSequentially('second')
      await expect(field).toBeFocused()
      await expect(field).toHaveValue('first second')
    })

    test('a page in the back/forward cache closes its stream and opens it again', async ({
      page,
      request,
    }) => {
      const open = async () =>
        ((await (await request.get(`${apiOrigin}/__mock/streams`)).json()) as { open: number }).open
      await page.goto('/en-US/tasks')
      await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeVisible()
      await expect.poll(open).toBe(1)
      await page.evaluate(() =>
        window.dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true })),
      )
      await expect.poll(open).toBe(0)
      await page.evaluate(() =>
        window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true })),
      )
      await expect.poll(open).toBe(1)
    })
  })

  test('the key C opens New task, but not while a menu is open', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeVisible()
    await page.getByRole('button', { name: 'Account menu' }).click()
    await expect(page.getByRole('menuitem', { name: 'Settings' })).toBeVisible()
    await page.keyboard.press('c')
    await expect(page.getByRole('dialog', { name: 'New task' })).toHaveCount(0)
    await page.keyboard.press('Escape')
    await expect(page.getByRole('menuitem', { name: 'Settings' })).toBeHidden()
    await page.keyboard.press('c')
    await expect(page.getByRole('dialog', { name: 'New task' })).toBeVisible()
  })

  test('the pages load data across eight different addresses', async ({ page }) => {
    const views = [
      ['/en-US/tasks', 'Add cursor pagination'],
      ['/en-US/inbox', 'Plan the export'],
      ['/en-US/tasks?view=board', 'Plan'],
      ['/en-US/sessions', 'Fix login redirect'],
      ['/en-US/projects', 'shop-api'],
      ['/en-US/workflows', 'Default'],
      ['/en-US/runners', 'workstation'],
      [`/en-US/tasks/${taskId(2)}`, 'Fix login redirect'],
    ] as const
    for (const [path, text] of views) {
      await page.goto(path)
      await expect(page.getByText(text).first()).toBeVisible()
    }
    await page.goBack()
    await expect(page.getByText('workstation').first()).toBeVisible()
  })

  test('a plan is approved and the next item is selected', async ({ page }) => {
    await page.goto(`/en-US/inbox?task=${taskId(3)}`)
    await expect(page.getByRole('heading', { name: 'Approve the plan' })).toBeVisible()
    await page.getByRole('button', { name: 'Approve' }).click()
    await expect(page.getByText('Response sent')).toBeVisible()
    await expect(page).toHaveURL(new RegExp(`task=${taskId(4)}`))
    await expect(page.getByRole('heading', { name: 'Choose the pagination' })).toBeVisible()
  })

  test('a rejection without a comment is blocked', async ({ page }) => {
    await page.goto(`/en-US/inbox?task=${taskId(3)}`)
    await page.getByRole('button', { name: 'Reject' }).click()
    await expect(page.getByText('This field is required.')).toBeVisible()
    await expect(page.getByLabel('Comment (required to reject)')).toBeFocused()
    await expect(page.getByText('Response sent')).toBeHidden()

    await page.getByLabel('Comment (required to reject)').fill('The plan misses the tests.')
    await page.getByRole('button', { name: 'Reject' }).click()
    await expect(page.getByText('Response sent')).toBeVisible()
  })

  test('questions are answered, one with the recommendation', async ({ page }) => {
    await page.goto(`/en-US/inbox?task=${taskId(4)}`)
    await page.getByRole('button', { name: 'Use this answer' }).first().click()
    await expect(page.getByRole('textbox', { name: 'Pagination' })).toHaveValue('Cursor pagination.')

    // The second question has no answer yet.
    await page.getByRole('button', { name: 'Send answers' }).click()
    await expect(page.getByText('This field is required.')).toBeVisible()
    await expect(page.getByText('Response sent')).toBeHidden()

    await page.getByLabel('Page size').fill('50')
    // The choice question needs an option.
    await page.getByRole('button', { name: 'Send answers' }).click()
    await expect(page.getByText('Choose an option.')).toBeVisible()
    await expect(page.getByText('Response sent')).toBeHidden()

    await page.getByRole('radio', { name: 'CSV' }).click()
    await page.getByRole('button', { name: 'Send answers' }).click()
    await expect(page.getByText('Response sent')).toBeVisible()
  })

  for (const [text, description] of [
    ['one line', 'Fix the typo in the footer.'],
    ['no text', ''],
  ] as const) {
    test(`an approval with ${text} shows the instruction of its step`, async ({ page }) => {
      await page.route(`${apiOrigin}/v1/tasks/${taskId(3)}`, async (route) => {
        const response = await route.fetch()
        await route.fulfill({ response, json: { ...(await response.json()), description } })
      })
      await page.goto(`/en-US/inbox?task=${taskId(3)}`)
      const form = page.getByTestId('respond')
      await expect(form).toContainText('Read the plan and decide.')
      if (description) await expect(form).toContainText(description)
      // Nothing is left to open.
      await expect(form.getByRole('button', { expanded: false })).toHaveCount(0)
      await expect(form.getByRole('button', { name: 'Approve' })).toBeVisible()
    })
  }

  test('every question is left to the agent with "Decide all open questions"', async ({ page }) => {
    await page.goto(`/en-US/inbox?task=${taskId(4)}`)
    // One answer is given, the others stay open: nothing blocks the button.
    await page.getByLabel('Page size').fill('50')
    const request = page.waitForRequest((r) => r.url().endsWith('/respond') && r.method() === 'POST')
    await page.getByRole('button', { name: 'Decide all open questions' }).click()
    const body = (await request).postDataJSON() as {
      decide_all_open?: boolean
      answers: Record<string, unknown>[]
    }
    expect(body.decide_all_open).toBe(true)
    expect(body.answers).toEqual([{ question_id: 'q2', answer: '50' }])
    await expect(page.getByText('Response sent')).toBeVisible()
  })

  test('a single question is left to the agent and its inputs are disabled', async ({ page }) => {
    await page.goto(`/en-US/inbox?task=${taskId(4)}`)
    const group = page.getByRole('group', { name: 'Export format' })
    await page.getByRole('textbox', { name: 'Pagination' }).fill('Cursor pagination.')
    await page.getByLabel('Page size').fill('50')
    await group.getByRole('radio', { name: 'CSV' }).click()
    await group.getByLabel('Note (optional)').fill('A note.')
    await group.getByLabel('Decide yourself').check()
    // The choice and the note are cleared, and the inputs of the question are off.
    await expect(group.getByRole('radio', { name: 'CSV' })).toBeDisabled()
    await expect(group.getByRole('radio', { name: 'CSV' })).not.toBeChecked()
    await expect(group.getByLabel('Note (optional)')).toBeDisabled()
    await expect(group.getByLabel('Note (optional)')).toHaveValue('')

    const request = page.waitForRequest((r) => r.url().endsWith('/respond') && r.method() === 'POST')
    await page.getByRole('button', { name: 'Send answers' }).click()
    const body = (await request).postDataJSON() as {
      decide_all_open?: boolean
      answers: Record<string, unknown>[]
    }
    expect(body.decide_all_open).toBeUndefined()
    expect(body.answers).toContainEqual({ question_id: 'q3', decide_yourself: true })
    await expect(page.getByText('Response sent')).toBeVisible()
  })

  test('at phone width an option is answered with a tap on its description', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 })
    // A long label with an unbroken word and a long description: neither may widen the page.
    const label = `CSV with the column ${'averyveryunbrokenword'.repeat(5)}`
    const description = 'Opens in every spreadsheet and keeps one row for each entry of the export. '.repeat(
      4,
    )
    await page.route(`**/tasks/${taskId(4)}`, async (route) => {
      if (route.request().resourceType() === 'document') return route.fallback()
      const response = await route.fetch()
      const task = await response.json()
      for (const question of task.pending_request.questions) {
        if (question.id === 'q3') question.options[0] = { label, description }
      }
      await route.fulfill({ response, json: task })
    })
    await page.goto(`/en-US/inbox?task=${taskId(4)}`)
    const group = page.getByRole('group', { name: 'Export format' })
    await group.getByText(description.trim()).click()
    await expect(group.getByRole('radio', { name: label })).toBeChecked()
    const options = group.locator('[data-slot="field-label"]:has([role="radio"])')
    await expect(options).toHaveCount(2)
    for (const option of await options.all()) {
      expect((await option.boundingBox())?.height).toBeGreaterThanOrEqual(44)
    }
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)
  })

  test('none of the options of a multiple question is an answer', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 })
    await page.route(`**/tasks/${taskId(4)}`, async (route) => {
      if (route.request().resourceType() === 'document') return route.fallback()
      const response = await route.fetch()
      const task = await response.json()
      for (const question of task.pending_request.questions) {
        if (question.id === 'q3') question.kind = 'multiple'
      }
      await route.fulfill({ response, json: task })
    })
    await page.goto(`/en-US/inbox?task=${taskId(4)}`)
    const group = page.getByRole('group', { name: 'Export format' })
    await page.getByRole('textbox', { name: 'Pagination' }).fill('Cursor pagination.')
    await page.getByLabel('Page size').fill('50')
    await page.getByRole('button', { name: 'Send answers' }).click()
    await expect(page.getByText('Choose an option.')).toBeVisible()

    const none = group.getByRole('checkbox', { name: 'None of these' })
    const csv = group.getByRole('checkbox', { name: 'CSV' })
    await csv.check()
    await none.check()
    await expect(csv).not.toBeChecked()
    await csv.check()
    await expect(none).not.toBeChecked()
    await none.check()
    const tile = group.locator('[data-slot="field-label"]:has([role="checkbox"])', {
      hasText: 'None of these',
    })
    expect((await tile.boundingBox())?.height).toBeGreaterThanOrEqual(44)
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)

    // The mock server still holds a single choice and would refuse the answer, so the test gives it:
    // the task as the mock holds it.
    await page.route(`**/tasks/${taskId(4)}/respond`, async (route) => {
      if (route.request().method() !== 'POST') return route.fallback()
      const url = route
        .request()
        .url()
        .replace(/\/respond$/, '')
      await route.fulfill({ response: await route.fetch({ url, method: 'GET' }) })
    })
    const request = page.waitForRequest((r) => r.url().endsWith('/respond') && r.method() === 'POST')
    await page.getByRole('button', { name: 'Send answers' }).click()
    const body = (await request).postDataJSON() as { answers: Record<string, unknown>[] }
    expect(body.answers).toContainEqual({ question_id: 'q3', none_selected: true })
    await expect(page.getByText('Response sent')).toBeVisible()
  })

  test('the app can be added to the Home Screen: the manifest and its icons load', async ({ page }) => {
    await page.goto('/en-US/inbox')
    const address = await page.locator('link[rel="manifest"]').getAttribute('href')
    const url = new URL(address ?? '', page.url())
    const response = await page.request.get(url.href)
    expect(response.ok()).toBe(true)
    const manifest = (await response.json()) as { display: string; icons: { src: string }[] }
    expect(manifest.display).toBe('standalone')
    const touch = await page.locator('link[rel="apple-touch-icon"]').getAttribute('href')
    for (const icon of [...manifest.icons.map((item) => item.src), touch ?? '']) {
      const image = await page.request.get(new URL(icon, url).href)
      expect(image.headers()['content-type']).toContain('image/png')
    }
  })

  test('a choice question shows its options and takes the recommended one', async ({ page }) => {
    await page.goto(`/en-US/inbox?task=${taskId(4)}`)
    const group = page.getByRole('group', { name: 'Export format' })
    await expect(group.getByRole('radio')).toHaveCount(2)
    await expect(group.getByText('Opens in every spreadsheet.')).toBeVisible()
    // The badge marks the recommended option only.
    await expect(group.getByText('Recommended', { exact: true })).toHaveCount(1)
    await expect(group.getByRole('radio', { name: 'JSON Recommended' })).not.toBeChecked()

    await page.getByRole('button', { name: 'Use all recommendations' }).click()
    await expect(group.getByRole('radio', { name: 'JSON Recommended' })).toBeChecked()
    await expect(group.getByRole('radio', { name: 'CSV' })).not.toBeChecked()

    await group.getByLabel('Note (optional)').fill('For the new clients.')
    await page.getByLabel('Page size').fill('50')
    const request = page.waitForRequest((r) => r.url().endsWith('/respond') && r.method() === 'POST')
    await page.getByRole('button', { name: 'Send answers' }).click()
    const body = (await request).postDataJSON() as { answers: Record<string, unknown>[] }
    expect(body.answers).toContainEqual({
      question_id: 'q3',
      selected: ['JSON'],
      answer: 'For the new clients.',
    })
    await expect(page.getByText('Response sent')).toBeVisible()
  })

  test('a blocked agent shows its explanation prominently', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(5)}`)
    const alert = page.getByRole('alert').filter({ hasText: 'The agent cannot go on' })
    await expect(alert).toBeVisible()
    await expect(alert.locator('strong')).toHaveText('tests')
    await expect(alert).toContainText('does not have')
  })

  test('cancel asks first and names what is lost', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(2)}`)
    await page.getByRole('button', { name: 'Cancel task', exact: true }).click()
    const dialog = page.getByRole('alertdialog', { name: 'Cancel task 2?' })
    await expect(dialog).toContainText('workspace is removed on every runner that has one')
    await expect(dialog).toContainText('You can reopen a canceled task.')

    await dialog.getByRole('button', { name: 'Keep the task' }).click()
    await expect(dialog).toBeHidden()
    await expect(page.getByText('Task canceled')).toBeHidden()

    await page.getByRole('button', { name: 'Cancel task', exact: true }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Cancel the task' }).click()
    await expect(page.getByText('Task canceled')).toBeVisible()
    await expect(page.getByRole('button', { name: 'Cancel task', exact: true })).toBeHidden()
  })

  test('only the actions of the task are offered, and a task can move to a step', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(2)}`)
    await expect(page.getByRole('button', { name: 'Retry' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Activate' })).toHaveCount(0)
    await page.getByRole('button', { name: 'Move to a step' }).click()
    const dialog = page.getByRole('dialog', { name: 'Move the task' })
    await dialog.getByLabel('Step').selectOption('implement')
    await dialog.getByRole('button', { name: 'Move', exact: true }).click()
    await expect(page.getByText('Task moved')).toBeVisible()
    await expect(page.getByRole('button', { name: 'Retry' })).toBeHidden()
  })

  test('selecting a task at phone width opens the detail in place of the list', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 })
    await page.goto('/en-US/tasks')
    await page.getByRole('link', { name: /Add cursor pagination/ }).click()
    await expect(page).toHaveURL(/task=/)
    const heading = page.getByRole('heading', { name: 'Add cursor pagination', level: 2 })
    await expect(heading).toBeVisible()
    await expect(heading).toBeFocused()
    await expect(page.getByRole('link', { name: /Fix login redirect/ })).toBeHidden()
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)

    await page.getByRole('button', { name: 'More', exact: true }).click()
    await page.getByRole('link', { name: 'Open in full view' }).click()
    await expect(page.getByRole('heading', { name: 'Add cursor pagination', level: 1 })).toBeVisible()
  })

  for (const [locale, text] of [
    ['en-US', 'Failed checks run again: build, end-to-end-'],
    ['de-DE', 'Fehlgeschlagene Checks laufen noch einmal: build, end-to-end-'],
  ] as const) {
    test(`the task detail shows the checks that run again, in ${locale}`, async ({
      page,
      context,
      request,
    }) => {
      await signIn(context)
      await request.post(`${apiOrigin}/__mock/repeat-checks/${taskId(1)}`)
      await page.setViewportSize({ width: 360, height: 740 })
      await page.goto(`/${locale}/tasks/${taskId(1)}`)
      await expect(page.getByRole('status').filter({ hasText: text })).toBeVisible()
      const overflow = await page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
      )
      expect(overflow).toBeLessThanOrEqual(0)
    })
  }

  for (const [locale, decideAll] of [
    ['en-US', 'Decide all open questions'],
    ['de-DE', 'Alle offenen Fragen dem Agenten überlassen'],
  ] as const) {
    for (const [view, path] of [
      ['task page', `/tasks/${taskId(4)}`],
      ['inbox', `/inbox?task=${taskId(4)}`],
    ] as const) {
      test(`the question form of the ${view} fits 320 px, in ${locale}`, async ({ page }) => {
        await page.setViewportSize({ width: 320, height: 740 })
        await page.goto(`/${locale}${path}`)
        await expectFormFits(page, decideAll)
      })
    }
  }

  test('the phone navigation opens as a sheet and closes with Escape', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 })
    await page.goto('/en-US/tasks')
    const toggle = page.getByRole('button', { name: 'Open or close the navigation' })
    await toggle.click()
    await expect(page.getByRole('link', { name: /^Inbox/ })).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(page.getByRole('link', { name: /^Inbox/ })).toBeHidden()
  })

  test('the inbox count shows in the navigation', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await expect(
      page.getByRole('link', { name: /^Inbox.*2 items wait for you/, includeHidden: true }),
    ).toBeVisible()
  })

  test('what is with the orchestrator stays collapsed and can be passed to a person', async ({ page }) => {
    await page.goto('/en-US/inbox')
    const item = page.getByRole('link', { name: /Fix login redirect/ })
    await expect(page.getByText('With the orchestrator (2)')).toBeVisible()
    await expect(item).toBeHidden()
    await page.getByText('With the orchestrator (2)').click()
    // The row says what it waits for: the fault.
    await expect(item).toContainText('A run failed twice.')
    await item.click()
    await page.getByRole('button', { name: 'More', exact: true }).click()
    await page.getByRole('button', { name: 'Pass to a person' }).click()
    const dialog = page.getByRole('dialog')
    const send = dialog.getByRole('button', { name: 'Pass to a person' })
    await expect(send).toBeDisabled()
    await dialog.getByLabel('Reason').fill('Sign in on the runner.')
    await send.click()
    await expect(dialog.getByRole('button', { name: 'Pass to a person' })).toHaveCount(0)
    await page.keyboard.press('Escape')
    await expect(page.getByRole('heading', { name: 'Needs you (3)' })).toBeVisible()
    await expect(item).toContainText('Sign in on the runner.')
    await expect(page.getByText('With the orchestrator (1)')).toBeVisible()
  })

  test('with the orchestrator off there is one list, faults included', async ({ page, request }) => {
    await request.post(`${apiOrigin}/__mock/orchestrator-off`)
    for (const [locale, needs, other] of [
      ['en-US', 'Needs you (4)', /With the orchestrator/],
      ['de-DE', 'Braucht dich (4)', /Beim Orchestrator/],
    ] as const) {
      await page.goto(`/${locale}/inbox`)
      await expect(page.getByRole('heading', { name: needs, level: 1 })).toBeVisible()
      await expect(page.getByRole('link', { name: /Fix login redirect/ })).toBeVisible()
      await expect(page.getByText(other)).toHaveCount(0)
    }
  })

  test('a proposal is accepted from the inbox and the next item is selected', async ({ page, request }) => {
    await request.post(`${apiOrigin}/__mock/propose?task=1&reason=The+limit+is+too+low.`)
    await request.post(`${apiOrigin}/__mock/propose?reason=A+budget+runs+out.`)
    await page.goto('/en-US/inbox')
    await expect(page.getByRole('heading', { name: 'Needs you (4)', level: 1 })).toBeVisible()
    await expect(
      page.getByRole('link', { name: /^Inbox.*4 items wait for you/, includeHidden: true }),
    ).toBeVisible()
    const row = page.getByRole('link', { name: /The limit is too low/ })
    await expect(row).toContainText('The orchestrator proposes: Change a task')
    await expect(row).toContainText('#1 Add cursor pagination')
    await row.click()
    const detail = page.getByRole('region', { name: 'Proposal of the orchestrator' })
    await expect(detail.getByRole('button', { name: 'Decline proposal' })).toBeVisible()
    await detail.getByRole('button', { name: 'Accept proposal' }).click()
    await expect(
      page.getByRole('heading', { name: 'Needs you (3)', level: 1, includeHidden: true }),
    ).toBeVisible()
    await expect(page).toHaveURL(/proposal=/)
    await expect(detail).toContainText('A budget runs out.')
  })

  test('a task with a proposal says so and offers the decision above its form', async ({ page, request }) => {
    await request.post(`${apiOrigin}/__mock/propose?task=3`)
    await page.goto('/en-US/inbox')
    // The entry of the proposal links its task too: the row is the item of the list.
    const row = page
      .getByRole('main')
      .getByRole('listitem')
      .getByRole('link', { name: /Plan the export/ })
    await expect(row).toContainText('The orchestrator proposes something')
    await row.click()
    const proposals = page.getByRole('region', { name: 'Waiting for you' })
    await proposals.getByRole('button', { name: 'Decline proposal' }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Decline proposal' }).click()
    await expect(proposals).toHaveCount(0)
    await page.getByRole('button', { name: 'Close the details' }).click()
    await expect(row).toBeVisible()
    await expect(row).not.toContainText('The orchestrator proposes something')
  })

  for (const [locale, heading, proposes] of [
    ['en-US', 'Needs you (3)', 'The orchestrator proposes: Change a task'],
    ['de-DE', 'Braucht dich (3)', 'Der Orchestrator schlägt vor: Aufgabe ändern'],
  ] as const) {
    test(`long titles and reasons stay in their row on a phone (${locale})`, async ({ page, request }) => {
      const long = 'Unbroken'.repeat(24)
      await request.post(`${apiOrigin}/__mock/propose?reason=${long}`)
      await page.emulateMedia({ colorScheme: locale === 'de-DE' ? 'dark' : 'light' })
      await page.setViewportSize({ width: 360, height: 740 })
      await page.goto(`/${locale}/inbox`)
      await expect(page.getByRole('heading', { name: heading, level: 1 })).toBeVisible()
      const row = page.getByRole('link', { name: new RegExp(long) })
      await expect(row).toContainText(proposes)
      const overflow = () =>
        page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
      expect(await overflow()).toBe(0)
      const box = (await row.boundingBox())!
      for (const part of await row.locator('[data-slot=item-description]').all()) {
        const inner = (await part.boundingBox())!
        expect(inner.x + inner.width).toBeLessThanOrEqual(box.x + box.width + 0.5)
      }
      expect(await accessibilityFindings(page)).toEqual([])
      await row.click()
      await expect(page.getByRole('article')).toContainText(long)
      expect(await overflow()).toBe(0)
    })
  }

  test('the inbox lists the finished tasks apart from the waiting ones', async ({ page }) => {
    await page.goto('/en-US/inbox')
    await expect(page.getByRole('heading', { name: 'Needs you (2)', level: 1 })).toBeVisible()
    await expect(page.getByRole('heading', { name: 'Done (2)', level: 2 })).toBeVisible()
    const done = page.getByRole('region', { name: 'Done (2)' })
    await expect(done.getByRole('link')).toHaveText([/Update the changelog/, /Ship the release/])
    await expect(
      page.getByRole('link', { name: /^Inbox.*2 items wait for you/, includeHidden: true }),
    ).toBeVisible()
  })

  test('a finished task is marked as seen and leaves the section', async ({ page }) => {
    await page.goto('/en-US/inbox')
    const done = page.getByRole('region', { name: 'Done (2)' })
    await done.getByRole('button', { name: 'Mark as seen' }).first().click()
    await expect(page.getByRole('heading', { name: 'Done (1)', level: 2 })).toBeVisible()
    await expect(page.getByRole('link', { name: /Update the changelog/ })).toBeHidden()
    await expect(page.getByRole('link', { name: /Ship the release/ })).toBeVisible()
    await expect(page.getByRole('heading', { name: 'Needs you (2)', level: 1 })).toBeVisible()
  })

  test('all finished tasks are marked as seen at once', async ({ page }) => {
    await page.goto('/en-US/inbox')
    await page.getByRole('button', { name: 'Mark all as seen' }).click()
    await expect(page.getByRole('heading', { name: /^Done/, level: 2 })).toBeHidden()
    await expect(page.getByRole('link', { name: /Ship the release/ })).toBeHidden()
    await expect(page.getByRole('heading', { name: 'Needs you (2)', level: 1 })).toBeVisible()
  })

  test.describe('the focus after a finished task is marked as seen', () => {
    test.use({ allowStatuses: [500], liveEvents: true })

    /** An Inbox with the finished tasks A, B and so on. The requests and the later reads of the list wait. */
    async function finished(page: Page, names: string[]) {
      const left = new Set(names)
      let hold = false
      const waiting: (() => void)[] = []
      let reads = 0
      await page.route(/\/v1\/inbox\/done(\?|$)/, async (route) => {
        const response = await route.fetch()
        const body = (await response.json()) as { items: { task: object }[] }
        if (hold) {
          reads++
          await new Promise<void>((resolve) => waiting.push(resolve))
        }
        const items = names
          .filter((name) => left.has(name))
          .map((name) => ({
            ...body.items[0]!,
            task: { ...body.items[0]!.task, id: taskId(900 + names.indexOf(name)), title: `Task ${name}` },
          }))
        await route.fulfill({ response, json: { items, total: items.length, next_cursor: null } })
      })
      let sent = 0
      const answers: ((ok: boolean) => void)[] = []
      await page.route(/\/acknowledge$/, async (route) => {
        if (route.request().method() !== 'POST') return route.fallback()
        sent++
        const ok = await new Promise<boolean>((resolve) => answers.push(resolve))
        if (ok) await route.fulfill({ status: 204, headers: readable(page) })
        else
          await route.fulfill({
            status: serverError.status,
            contentType: 'application/problem+json',
            headers: readable(page),
            json: serverError.body,
          })
      })
      await page.goto('/en-US/inbox')
      await expect(page.getByRole('heading', { name: `Done (${names.length})` })).toBeVisible()
      hold = true
      return {
        sent: () => sent,
        reads: () => reads,
        answer: (ok: boolean) => answers.shift()!(ok),
        remove: (...gone: string[]) => gone.forEach((name) => left.delete(name)),
        /** Lets every read go, those that wait and those that come. */
        refresh: () => {
          hold = false
          waiting.splice(0).forEach((resolve) => resolve())
        },
      }
    }
    const seen = (page: Page, name: string) =>
      page
        .getByRole('listitem')
        .filter({ hasText: `Task ${name}` })
        .getByRole('button', { name: 'Mark as seen' })
    const heading = (page: Page) => page.getByRole('heading', { level: 1 })

    for (const { place, names, from, to } of [
      { place: 'a middle row goes to the next one', names: ['A', 'B', 'C'], from: 'B', to: 'C' },
      { place: 'the last row goes to the one before', names: ['A', 'B', 'C'], from: 'C', to: 'B' },
      { place: 'the only row goes to the page heading', names: ['A'], from: 'A', to: null },
    ]) {
      test(place, async ({ page }) => {
        const list = await finished(page, names)
        await seen(page, from).press('Enter')
        await expect.poll(list.sent).toBe(1)
        await expectPending(seen(page, from))
        // A second press asks for nothing.
        await page.keyboard.press('Enter')
        list.remove(from)
        list.answer(true)
        await expect.poll(list.reads).toBeGreaterThan(0)
        await expect(seen(page, from)).toBeFocused()
        list.refresh()
        await expect(seen(page, from)).toBeHidden()
        await expect(to ? seen(page, to) : heading(page)).toBeFocused()
        expect(list.sent()).toBe(1)
      })
    }

    test('a removal that shows before the answer moves it too', async ({ page, request }) => {
      const list = await finished(page, ['A', 'B', 'C'])
      await openStream(request)
      await seen(page, 'A').press('Enter')
      await expect.poll(list.sent).toBe(1)
      list.remove('A')
      list.refresh()
      await request.post(`${apiOrigin}/__mock/emit/inbox`)
      await expect(seen(page, 'A')).toBeHidden()
      await expect(seen(page, 'B')).toBeFocused()
      list.answer(true)
      await expect(seen(page, 'B')).not.toHaveAttribute('aria-disabled', 'true')
      await expect(seen(page, 'B')).toBeFocused()
    })

    test('Mark all as seen goes to the page heading', async ({ page }) => {
      const list = await finished(page, ['A', 'B', 'C'])
      const all = page.getByRole('button', { name: 'Mark all as seen' })
      await all.press('Enter')
      await expect.poll(list.sent).toBe(1)
      await expectPending(all)
      list.remove('A', 'B', 'C')
      list.answer(true)
      await expect.poll(list.reads).toBeGreaterThan(0)
      await expect(all).toBeFocused()
      list.refresh()
      await expect(all).toBeHidden()
      await expect(heading(page)).toBeFocused()
    })

    test('after a failure it stays, also through a refresh, and the Enter key sends it again', async ({
      page,
    }) => {
      const list = await finished(page, ['A', 'B', 'C'])
      for (const button of [seen(page, 'B'), page.getByRole('button', { name: 'Mark all as seen' })]) {
        const before = list.sent()
        await button.press('Enter')
        await expect.poll(list.sent).toBe(before + 1)
        list.answer(false)
        await expect(button).not.toHaveAttribute('aria-disabled', 'true')
        list.refresh()
        await expect(button).toBeFocused()
        await page.keyboard.press('Enter')
        await expect.poll(list.sent).toBe(before + 2)
        list.answer(false)
        await expect(button).not.toHaveAttribute('aria-disabled', 'true')
        await expect(button).toBeFocused()
      }
    })

    test('a person who moved on with Tab stays there', async ({ page }) => {
      const list = await finished(page, ['A', 'B', 'C'])
      await seen(page, 'A').press('Enter')
      await expect.poll(list.sent).toBe(1)
      list.remove('A')
      list.answer(true)
      await expect.poll(list.reads).toBeGreaterThan(0)
      await page.keyboard.press('Tab')
      const next = page.getByRole('link', { name: /Task B/ })
      await expect(next).toBeFocused()
      list.refresh()
      await expect(seen(page, 'A')).toBeHidden()
      await expect(next).toBeFocused()
    })
  })

  test('the board shows the columns of the project', async ({ page }) => {
    await page.goto('/en-US/tasks?view=board')
    await expect(page.getByRole('region', { name: 'Plan' })).toBeVisible()
    await expect(page.getByRole('region', { name: 'Needs attention' })).toBeVisible()
  })

  test('a workflow opens with its steps', async ({ page }) => {
    await page.goto('/en-US/workflows')
    await page.getByRole('link', { name: /Default/ }).click()
    await expect(page.getByRole('heading', { name: 'Default', level: 1 })).toBeVisible()
    await expect(page.getByRole('region', { name: 'Flow' }).getByText('Plan approval')).toBeVisible()
  })

  test('the user menu holds language, theme, settings and sign out', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await page.getByRole('button', { name: 'Account menu' }).click()
    await expect(page.getByRole('menuitem', { name: 'Language' })).toBeVisible()
    await expect(page.getByRole('menuitem', { name: 'Color mode' })).toBeVisible()
    await expect(page.getByRole('menuitem', { name: 'Settings' })).toBeVisible()
    await expect(page.getByRole('menuitem', { name: 'Sign out' })).toBeVisible()
  })
})

test.describe('a conflict', () => {
  // The server answers 409 on purpose. The browser logs it.
  test.use({ allowStatuses: [409] })

  test.beforeEach(async ({ context }) => {
    await signIn(context)
  })

  const approve = (page: Page) => page.getByRole('button', { name: 'Approve' })
  const comment = (page: Page) => page.getByLabel('Comment (required to reject)')
  const changedNotice = (page: Page) =>
    page.getByRole('alert').filter({ hasText: 'This task changed while you had it open.' })
  const loadNewVersion = (page: Page) => page.getByRole('button', { name: 'Show the new version' }).click()
  const sentRequest = async (page: Page) => {
    const sent = page.waitForRequest((r) => r.method() === 'POST' && r.url().endsWith('/respond'))
    await approve(page).click()
    return ((await sent).postDataJSON() as { request_id: string }).request_id
  }
  const pendingRequest = async (context: BrowserContext, task: string) => {
    const read = await context.request.get(`${apiOrigin}/v1/tasks/${task}`)
    return ((await read.json()) as { pending_request: { id: string } }).pending_request.id
  }

  test('an answer to a request that changed is refused and the new version has to be loaded', async ({
    page,
    context,
    request,
  }) => {
    const old = await pendingRequest(context, taskId(3))
    await page.goto(`/en-US/inbox?task=${taskId(3)}`)
    await expect(approve(page)).toBeVisible()
    await comment(page).fill('Looks fine to me.')
    await request.post(`${apiOrigin}/__mock/replace-text/${taskId(3)}`)

    expect(await sentRequest(page)).toBe(old)
    await expect(page.getByText('Your answer was not sent')).toBeVisible()
    await expect(changedNotice(page)).toBeVisible()
    await expect(page.getByText('Another plan.')).toBeHidden()
    await expect(approve(page)).toBeDisabled()

    await loadNewVersion(page)
    await expect(page.getByText('Another plan.')).toBeVisible()
    await expect(changedNotice(page)).toBeHidden()
    await expect(comment(page)).toHaveValue('Looks fine to me.')
    await expect(page.locator('h2[tabindex="-1"]')).toBeFocused()
    await approve(page).click()
    await expect(page.getByText('Response sent')).toBeVisible()
  })

  test.describe('with live events', () => {
    test.use({ liveEvents: true })

    test('a text that changes under the open form stays until the person loads the new one', async ({
      page,
      context,
      request,
    }) => {
      await page.goto(`/en-US/tasks/${taskId(3)}`)
      await expect(approve(page)).toBeEnabled()
      await expect
        .poll(async () => (await (await request.get(`${apiOrigin}/__mock/streams`)).json()).open)
        .toBe(1)
      await request.post(`${apiOrigin}/__mock/replace-text/${taskId(3)}`)
      await request.post(`${apiOrigin}/__mock/emit/task`)

      await expect(changedNotice(page)).toBeVisible()
      await expect(page.getByText('Another plan.')).toBeHidden()
      await expect(approve(page)).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Reject' })).toBeDisabled()
      for (const scheme of ['light', 'dark'] as const) {
        await page.emulateMedia({ colorScheme: scheme })
        expect(await accessibilityFindings(page)).toEqual([])
      }

      await loadNewVersion(page)
      await expect(page.getByText('Another plan.')).toBeVisible()
      await expect(page.getByRole('heading', { level: 1 })).toBeFocused()
      const current = await pendingRequest(context, taskId(3))
      expect(await sentRequest(page)).toBe(current)
      await expect(page.getByText('Response sent')).toBeVisible()
    })

    test('a proposal to approve a text that is not shown yet cannot be accepted', async ({
      page,
      request,
    }) => {
      await page.goto(`/en-US/tasks/${taskId(3)}`)
      await expect(approve(page)).toBeEnabled()
      await expect
        .poll(async () => (await (await request.get(`${apiOrigin}/__mock/streams`)).json()).open)
        .toBe(1)
      await request.post(`${apiOrigin}/__mock/replace-text/${taskId(3)}`)
      await request.post(`${apiOrigin}/__mock/propose?task=3&approve`)
      await request.post(`${apiOrigin}/__mock/emit/task`)
      await request.post(`${apiOrigin}/__mock/emit/orchestrator`)

      const accept = page.getByRole('button', { name: 'Accept proposal' })
      await expect(changedNotice(page)).toBeVisible()
      await expect(accept).toBeDisabled()
      await expect(page.getByRole('button', { name: 'Decline proposal' })).toBeEnabled()

      await loadNewVersion(page)
      await expect(page.getByText('Another plan.')).toBeVisible()
      await expect(accept).toBeEnabled()
    })

    test('other questions under the same IDs do not get the old answers', async ({ page, request }) => {
      await page.goto(`/en-US/tasks/${taskId(4)}`)
      const send = page.getByRole('button', { name: 'Send answers' })
      const decideAll = page.getByRole('button', { name: 'Decide all open questions' })
      await expect(send).toBeEnabled()
      const answer = page.getByRole('textbox', { name: 'Pagination' })
      await answer.fill('Cursor.')
      await page.getByLabel('Comment (optional)').fill('See the guide.')
      await expect
        .poll(async () => (await (await request.get(`${apiOrigin}/__mock/streams`)).json()).open)
        .toBe(1)
      await request.post(`${apiOrigin}/__mock/replace-questions/${taskId(4)}`)
      await request.post(`${apiOrigin}/__mock/emit/task`)

      await expect(changedNotice(page)).toBeVisible()
      await expect(send).toBeDisabled()
      await expect(decideAll).toBeDisabled()
      await loadNewVersion(page)
      await expect(page.getByRole('textbox', { name: 'Other Pagination' })).toHaveValue('')
      await expect(page.getByLabel('Comment (optional)')).toHaveValue('See the guide.')
      await expect(send).toBeEnabled()
    })

    test('the own edit of a waiting approval needs no notice', async ({ page }) => {
      await page.goto(`/en-US/tasks/${taskId(3)}`)
      await expect(approve(page)).toBeEnabled()
      await page.getByRole('button', { name: 'Edit the task' }).click()
      const dialog = page.getByRole('dialog', { name: 'Edit task' })
      await dialog.getByLabel('Description').fill('My own plan.')
      await dialog.getByRole('button', { name: 'Save' }).click()
      await expect(dialog).toBeHidden()
      await expect(page.getByText('My own plan.')).toBeVisible()
      await expect(changedNotice(page)).toBeHidden()
      await approve(page).click()
      await expect(page.getByText('Response sent')).toBeVisible()
    })
  })

  test('the notice fits a phone', async ({ page, request }) => {
    await page.setViewportSize({ width: 360, height: 800 })
    await page.goto(`/de-DE/tasks/${taskId(3)}`)
    await expect(page.getByRole('button', { name: 'Freigeben' })).toBeVisible()
    await request.post(`${apiOrigin}/__mock/replace-text/${taskId(3)}`)
    await page.getByRole('button', { name: 'Freigeben' }).click()
    await expect(page.getByRole('button', { name: 'Neuen Stand anzeigen' })).toBeVisible()
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth),
    ).toBe(0)
  })
})

test.describe('a server failure', () => {
  test.use({ allowStatuses: [500] })

  test.beforeEach(async ({ context }) => {
    await signIn(context)
  })

  test('an edit that the server refuses keeps the input and shows the message', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(1)}`)
    await page.getByRole('button', { name: 'Edit the task' }).click()
    const dialog = page.getByRole('dialog', { name: 'Edit task' })
    await dialog.getByLabel('Title').fill('Break the server')
    await dialog.getByLabel('Description').fill('Kept text')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog.getByText('The server had an error. Try again later.')).toBeVisible()
    await expect(dialog.getByLabel('Title')).toHaveValue('Break the server')
    await expect(dialog.getByLabel('Description')).toHaveValue('Kept text')
    await dialog.getByLabel('Title').fill('Retry')
    const patch = page.waitForRequest((r) => r.method() === 'PATCH')
    await dialog.getByRole('button', { name: 'Save' }).click()
    expect((await patch).postDataJSON()).toEqual({ title: 'Retry', description: 'Kept text' })
    await expect(dialog).toBeHidden()
  })

  test('a new task is sent again with the Enter key after a failure', async ({ page }) => {
    await page.goto('/en-US/tasks')
    const requests = await holdRequests(page, 'POST', /\/v1\/tasks$/)
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
    await page.keyboard.press('c')
    const dialog = page.getByRole('dialog', { name: 'New task' })
    await dialog.getByLabel('Title').fill('Kept title')
    await dialog.getByLabel('Description').fill('Kept text')
    await dialog.getByRole('button', { name: 'Create task' }).press('Enter')
    await expectRetryWithEnter(dialog.getByRole('button', { name: 'Create task' }), requests)
    await expect(dialog).toBeHidden()
    await expect(page.getByText(/Task \d+ created/)).toBeVisible()
    expect(requests.count()).toBe(2)
  })

  test('an approval is sent again with the Enter key after a failure', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(3)}`)
    const requests = await holdRequests(page, 'POST', /\/respond$/)
    const approve = page.getByRole('button', { name: 'Approve' })
    await page.getByLabel('Comment (required to reject)').fill('Kept comment')
    await approve.press('Enter')
    // Every answer waits for the one that is on its way.
    await expect(page.getByRole('button', { name: 'Reject' })).toHaveAttribute('aria-disabled', 'true')
    await expectRetryWithEnter(approve, requests)
    await expect(page.getByText('Response sent')).toBeVisible()
    expect(requests.count()).toBe(2)
  })

  test('two presses before the page renders send one request', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(3)}`)
    const requests = await holdRequests(page, 'POST', /\/respond$/)
    await page.getByRole('button', { name: 'Approve' }).evaluate((button: HTMLElement) => {
      button.click()
      button.click()
    })
    await expect.poll(requests.count).toBe(1)
    requests.release()
    await expect(page.getByText('Response sent')).toBeVisible()
    expect(requests.count()).toBe(1)
  })
})

test.describe('accessibility', () => {
  test.use({ allowStatuses: [401] })

  const views = [
    ['login', '/en-US/login', false],
    ['tasks', '/en-US/tasks', true],
    ['board', '/en-US/tasks?view=board', true],
    ['task detail', `/en-US/tasks/${taskId(1)}`, true],
    ['inbox with a form', `/en-US/inbox?task=${taskId(4)}`, true],
  ] as const

  for (const scheme of ['light', 'dark'] as const) {
    for (const [name, path, signedIn] of views) {
      test(`${name} has no finding in ${scheme} mode`, async ({ page, context }) => {
        if (signedIn) await signIn(context)
        await page.emulateMedia({ colorScheme: scheme })
        await page.goto(path)
        await expect(
          page
            .getByRole('heading', { level: 1 })
            .or(page.getByRole('heading', { level: 2 }))
            .first(),
        ).toBeVisible()
        if (path.includes('/tasks/'))
          await expect(page.getByText('The order list needs a cursor.')).toBeVisible()
        if (path.includes('inbox'))
          await expect(page.getByRole('button', { name: 'Send answers' })).toBeVisible()
        if (path.endsWith('/board')) await expect(page.getByRole('region', { name: 'Plan' })).toBeVisible()
        expect(await accessibilityFindings(page)).toEqual([])
      })
    }
  }
})

test.describe('other tasks of the project', () => {
  test.beforeEach(async ({ context }) => {
    await signIn(context)
  })

  const long = 'overlapping'.repeat(20)

  const overflow = () => document.documentElement.scrollWidth - document.documentElement.clientWidth

  for (const [section, shown] of [
    [`- Task 29, ${long}: changes the same file.`, true],
    ['None.', false],
  ] as const) {
    test(`a plan that waits ${shown ? 'shows its overlap above the plan' : 'without overlap has no callout'}`, async ({
      page,
      context,
    }) => {
      const description = `## Goal\n\nExport.\n\n## Overlap with other tasks\n\n${section}\n\n## Assumptions\n\nNone.`
      const patched = await context.request.patch(`${apiOrigin}/v1/tasks/${taskId(3)}`, {
        data: { description },
      })
      expect(patched.ok()).toBe(true)
      await page.setViewportSize({ width: 320, height: 740 })
      await page.goto(`/en-US/tasks/${taskId(3)}`)
      await expect(page.getByText('Export.', { exact: true }).first()).toBeVisible()
      const callout = page.getByRole('note').filter({ hasText: 'Overlap with other tasks' })
      await expect(callout).toHaveCount(shown ? 1 : 0)
      if (shown) await expect(callout).toContainText(long)
      expect(await page.evaluate(overflow)).toBeLessThanOrEqual(0)
    })
  }

  test('the message after creating a likely duplicate names it and opens it', async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 740 })
    await page.goto('/en-US/tasks')
    await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeVisible()
    for (const message of ['Task 7 created', 'Task #8 is created. It may be a duplicate of task #7.']) {
      await page.keyboard.press('c')
      const dialog = page.getByRole('dialog', { name: 'New task' })
      await dialog.getByLabel('Title').fill(long.slice(0, 200))
      await dialog.getByRole('button', { name: 'Create task' }).click()
      await expect(page.getByText(message)).toBeVisible()
      await expect(dialog).toHaveCount(0)
    }
    await page.getByRole('button', { name: 'Open #7' }).click()
    await expect(page).toHaveURL(new RegExp('/tasks/'))
    await expect(page.getByRole('heading', { name: long.slice(0, 200), level: 1 })).toBeVisible()
    await expect(page.getByText('windkraft/7', { exact: true })).toBeVisible()
    expect(await page.evaluate(overflow)).toBeLessThanOrEqual(0)
  })
})
