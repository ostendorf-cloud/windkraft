import AxeBuilder from '@axe-core/playwright'
import { apiOrigin, expect, signIn, taskId, test } from './fixtures'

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
    await expect(page.getByRole('heading', { name: 'Inbox (3)', level: 1 })).toBeVisible()
  })

  test('the language switch on the login page keeps the page', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 640 })
    await page.goto('/en-US/login')
    await page.getByRole('combobox', { name: 'Language' }).click()
    await page.getByRole('option', { name: 'Deutsch' }).click()
    await expect(page).toHaveURL(/\/de-DE\/login/)
    await expect(page.getByRole('heading', { name: 'Anmelden', level: 1 })).toBeVisible()
  })
})

test.describe('with a session', () => {
  test.beforeEach(async ({ context }) => {
    await signIn(context)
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

    await expect(page.getByText('Task 5 created')).toBeVisible()
    await expect(page.getByRole('link', { name: /Export the orders/ })).toBeVisible()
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
    await page.getByLabel('Priority').selectOption('urgent')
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

  test('an edit that fails keeps the input', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(1)}`)
    await page.getByRole('button', { name: 'Edit the task' }).click()
    const dialog = page.getByRole('dialog', { name: 'Edit task' })
    await dialog.getByLabel('Title').fill('   ')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog.getByText('This field is required.')).toBeVisible()
    await dialog.getByLabel('Description').fill('Kept text')
    await expect(dialog.getByLabel('Description')).toHaveValue('Kept text')
  })

  test('a plan is approved and the next item is selected', async ({ page }) => {
    await page.goto(`/en-US/inbox?task=${taskId(3)}`)
    await expect(page.getByText('Waiting for your response')).toBeVisible()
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
    await page.getByRole('button', { name: 'Use this answer' }).click()
    await expect(page.getByLabel('Pagination')).toHaveValue('Cursor pagination.')

    // The second question has no answer yet.
    await page.getByRole('button', { name: 'Send answers' }).click()
    await expect(page.getByText('This field is required.')).toBeVisible()
    await expect(page.getByText('Response sent')).toBeHidden()

    await page.getByLabel('Page size').fill('50')
    await page.getByRole('button', { name: 'Send answers' }).click()
    await expect(page.getByText('Response sent')).toBeVisible()
  })

  test('cancel asks first and names what is lost', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(2)}`)
    await page.getByRole('button', { name: 'Cancel task', exact: true }).click()
    const dialog = page.getByRole('alertdialog', { name: 'Cancel task 2?' })
    await expect(dialog).toContainText('workspace on the runner is removed')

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

    await page.getByRole('link', { name: 'Open in full view' }).click()
    await expect(page.getByRole('heading', { name: 'Add cursor pagination', level: 1 })).toBeVisible()
  })

  test('the phone navigation opens as a sheet and closes with Escape', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 })
    await page.goto('/en-US/tasks')
    const toggle = page.getByRole('button', { name: 'Open or close the navigation' })
    await toggle.click()
    await expect(page.getByRole('link', { name: 'Inbox' })).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(page.getByRole('link', { name: 'Inbox' })).toBeHidden()
  })

  test('the inbox count shows in the navigation', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await expect(page.getByLabel('3 items wait for you')).toBeVisible()
  })

  test('the board shows the columns of the project', async ({ page }) => {
    await page.goto('/en-US/board')
    await expect(page.getByRole('region', { name: 'Plan' })).toBeVisible()
    await expect(page.getByRole('region', { name: 'Needs attention' })).toBeVisible()
  })

  test('a workflow opens as a disclosure button', async ({ page }) => {
    await page.goto('/en-US/workflows')
    const button = page.getByRole('button', { name: /Default/ })
    await expect(button).toHaveAttribute('aria-expanded', 'false')
    await button.click()
    await expect(button).toHaveAttribute('aria-expanded', 'true')
    await expect(page.getByText('Plan approval')).toBeVisible()
  })

  test('the user menu holds language, theme, settings and sign out', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await page.getByRole('button', { name: 'Account menu' }).click()
    await expect(page.getByRole('menuitem', { name: 'Language' })).toBeVisible()
    await expect(page.getByRole('menuitem', { name: 'Theme' })).toBeVisible()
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

  test('an answer to a request that changed is refused and the task loads again', async ({
    page,
    request,
  }) => {
    await page.goto(`/en-US/inbox?task=${taskId(3)}`)
    await expect(page.getByRole('button', { name: 'Approve' })).toBeVisible()
    await request.post(`${apiOrigin}/__mock/new-request/${taskId(3)}`)
    await page.getByRole('button', { name: 'Approve' }).click()
    await expect(page.getByText('The task changed in the meantime')).toBeVisible()
    // The form is there again for the new request.
    await page.getByRole('button', { name: 'Approve' }).click()
    await expect(page.getByText('Response sent')).toBeVisible()
  })
})

test.describe('accessibility', () => {
  test.use({ allowStatuses: [401] })

  const views = [
    ['login', '/en-US/login', false],
    ['tasks', '/en-US/tasks', true],
    ['board', '/en-US/board', true],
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
        const result = await new AxeBuilder({ page }).analyze()
        expect(
          result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`),
        ).toEqual([])
      })
    }
  }
})
