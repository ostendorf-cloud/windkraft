import AxeBuilder from '@axe-core/playwright'
import { apiOrigin, expect, signIn, taskId, test } from './fixtures'

const defaultWorkflow = '0192f0a0-0000-7000-8000-000000000020'

// The server answers 409 and 422 on purpose. The browser logs them.
test.use({ allowStatuses: [409, 422] })

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

test.describe('projects', () => {
  test('a project is created, and the errors of the fields show next to them', async ({ page }) => {
    await page.goto('/en-US/projects')
    await page.getByRole('button', { name: 'New project' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'New project' })

    await dialog.getByRole('button', { name: 'Create project' }).click()
    await expect(dialog.getByText('This field is required.').first()).toBeVisible()
    await expect(dialog.getByLabel('Name')).toBeFocused()

    await dialog.getByLabel('Name').fill('docs')
    await dialog.getByLabel('Repository').fill('gitlab.com/example/docs')
    await dialog.getByRole('button', { name: 'Create project' }).click()
    await expect(dialog.getByText('The format is not valid.')).toBeVisible()
    await expect(dialog.getByText(/git@github.com:owner\/name.git/)).toBeVisible()

    await dialog.getByLabel('Repository').fill('git@github.com:example/docs.git')
    await dialog.getByRole('button', { name: 'Create project' }).click()
    await expect(page.getByText('Project created')).toBeVisible()
    await expect(page.getByText('git@github.com:example/docs.git')).toBeVisible()
  })

  test('a project is edited and the runners are chosen', async ({ page }) => {
    await page.goto('/en-US/projects')
    await page.getByRole('button', { name: 'Edit' }).click()
    const dialog = page.getByRole('dialog', { name: 'Edit project' })
    await expect(dialog.getByLabel('Every runner')).toBeChecked()
    await dialog.getByLabel('workstation').check()
    await expect(dialog.getByLabel('Every runner')).not.toBeChecked()
    await dialog.getByLabel('Default branch').fill('trunk')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Project saved')).toBeVisible()
    await expect(page.getByText(/trunk/)).toBeVisible()
  })

  test('the repository cannot change while tasks are open', async ({ page }) => {
    await page.goto('/en-US/projects')
    await page.getByRole('button', { name: 'Edit' }).click()
    const dialog = page.getByRole('dialog', { name: 'Edit project' })
    await dialog.getByLabel('Repository').fill('git@github.com:example/other.git')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog.getByText('This is in use and cannot change.')).toBeVisible()
    await expect(dialog.getByLabel('Repository')).toBeFocused()
  })

  test('archive asks first, refuses a project with open tasks and restores', async ({ page }) => {
    await page.goto('/en-US/projects')
    await page.getByRole('button', { name: 'Archive' }).click()
    const dialog = page.getByRole('alertdialog', { name: 'Archive shop-api?' })
    await expect(dialog).toContainText('disappears from the lists')
    await dialog.getByRole('button', { name: 'Archive project' }).click()
    await expect(
      page.getByText('cannot be archived while a task of it is not done or canceled.'),
    ).toBeVisible()

    // A project without tasks can go and come back.
    await page.getByRole('button', { name: 'New project' }).first().click()
    const create = page.getByRole('dialog', { name: 'New project' })
    await create.getByLabel('Name').fill('docs')
    await create.getByLabel('Repository').fill('git@github.com:example/docs.git')
    await create.getByRole('button', { name: 'Create project' }).click()
    await expect(page.getByText('Project created')).toBeVisible()
    const row = page.getByRole('listitem').filter({ hasText: 'docs' })
    await row.getByRole('button', { name: 'Archive' }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Archive project' }).click()
    await expect(page.getByText('Project archived')).toBeVisible()
    await page.getByLabel('Show').selectOption('archived')
    await expect(page).toHaveURL(/scope=archived/)
    await page.getByRole('button', { name: 'Restore' }).click()
    await expect(page.getByText('Project restored')).toBeVisible()
  })
})

test.describe('workflows', () => {
  test('a workflow with a jump back is built and saved', async ({ page }) => {
    await page.goto('/en-US/workflows/new')
    await page.getByLabel('Name', { exact: true }).first().fill('Review loop')

    await page.getByRole('button', { name: 'Add step' }).click()
    const first = page.getByRole('group', { name: /^Step 1:/ })
    await first.getByLabel('Name').fill('Write')
    await first.getByLabel('Agent profile').selectOption('claude-sonnet')
    await first.getByLabel('Prompt').fill('Write the change.')
    await expect(first.getByText('17 of 20000 characters')).toBeVisible()

    await page.getByLabel('Type of the new step').selectOption('human')
    await page.getByRole('button', { name: 'Add step' }).click()
    const second = page.getByRole('group', { name: /^Step 2:/ })
    await second.getByLabel('Name').fill('Review')
    // The keys of an approval are fixed. Only the targets change.
    await expect(second.getByText('approve', { exact: true })).toBeVisible()
    await expect(second.getByText('reject', { exact: true })).toBeVisible()
    const rejectTarget = second.getByLabel('Leads to').nth(1)
    await rejectTarget.selectOption({ label: 'Write' })

    // The flow list shows the jump back.
    const flow = page.getByRole('region', { name: 'Flow' })
    await expect(flow).toContainText('jumps back')

    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(page.getByText('Workflow created')).toBeVisible()
    await expect(page).toHaveURL(/\/en-US\/workflows\/0192f0a0/)
    await expect(page.getByRole('heading', { name: 'Review loop', level: 1 })).toBeVisible()
    // The key of a saved step is fixed.
    await expect(page.getByRole('group', { name: /^Step 1:/ }).getByLabel('Key')).toBeDisabled()
  })

  test('steps are reordered with the keyboard', async ({ page }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    const down = page.getByRole('button', { name: 'Move Plan down' })
    await down.focus()
    await page.keyboard.press('Enter')
    await expect(page.getByRole('group', { name: /^Step 2: Plan/ })).toBeVisible()
    // The focus stays on a button of the moved step, so that it can move on.
    await expect(page.getByRole('button', { name: 'Move Plan down' })).toBeFocused()
    await page.keyboard.press('Enter')
    await expect(page.getByRole('group', { name: /^Step 3: Plan/ })).toBeVisible()
    // At the end only "up" remains and has the focus.
    await expect(page.getByRole('button', { name: 'Move Plan up' })).toBeFocused()
    await expect(page.getByText('Unsaved changes')).toBeVisible()
  })

  test('removing a step sends the outcomes that led to it to the next step', async ({ page }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await page.getByRole('button', { name: 'Remove Plan', exact: true }).click()
    const flow = page.getByRole('region', { name: 'Flow' })
    // Plan is gone. Plan approval is the first step now, and its reject no longer jumps back.
    await expect(page.getByRole('group', { name: /^Step 1: Plan approval/ })).toBeVisible()
    await expect(flow).not.toContainText('jumps back')
  })

  test('unsaved changes are guarded with a dialog of the app', async ({ page }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await page.getByLabel('Name', { exact: true }).first().fill('Changed')
    await page.getByRole('link', { name: 'Tasks' }).click()
    const dialog = page.getByRole('alertdialog', { name: 'Leave without saving?' })
    await expect(dialog).toBeVisible()
    await dialog.getByRole('button', { name: 'Stay and keep editing' }).click()
    await expect(page).toHaveURL(/\/workflows\//)
    await expect(page.getByLabel('Name', { exact: true }).first()).toHaveValue('Changed')

    await page.getByRole('link', { name: 'Tasks' }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Leave without saving' }).click()
    await expect(page).toHaveURL(/\/en-US\/tasks/)
  })

  test('a conflict on save keeps the unsaved state and offers to reload', async ({ page, request }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    const name = page.getByLabel('Name', { exact: true }).first()
    await name.fill('My version')
    await request.post(`${apiOrigin}/__mock/bump-workflow/${defaultWorkflow}`)
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(page.getByText('The workflow changed in the meantime')).toBeVisible()
    await expect(name).toHaveValue('My version')

    await page.getByRole('button', { name: 'Reload and discard my changes' }).click()
    await expect(page.getByText('Workflow reloaded')).toBeVisible()
    await expect(name).toHaveValue('Default')
    await expect(page.getByText('Unsaved changes')).toBeHidden()
  })

  test('server errors show at the right step and field', async ({ page }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await page
      .getByRole('group', { name: /^Step 2:/ })
      .getByLabel('Name')
      .fill('Refuse me')
    await page.getByRole('button', { name: 'Save workflow' }).click()
    const second = page.getByRole('group', { name: /^Step 2:/ })
    await expect(second.getByText('The text is too long.')).toBeVisible()
    await expect(second.getByLabel('Name')).toBeFocused()
    await expect(
      page.getByRole('group', { name: /^Step 1:/ }).getByText('The text is too long.'),
    ).toHaveCount(0)
  })

  test('the problems a person can see are shown before the request', async ({ page }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await page.getByRole('button', { name: 'Add step' }).click()
    const added = page.getByRole('group', { name: /^Step 4:/ })
    await added.getByLabel('Name').fill('Extra')
    await added.getByLabel('Key').fill('done')
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(added.getByText('This key is reserved.')).toBeVisible()
    await expect(added.getByLabel('Key')).toBeFocused()
  })

  test('a YAML with an error shows its errors, a good one is imported', async ({ page }) => {
    await page.goto('/en-US/workflows')
    await page.getByRole('button', { name: 'Import' }).click()
    const dialog = page.getByRole('dialog', { name: 'Import a workflow' })
    await dialog.getByLabel('Or paste the YAML').fill('name: Broken\nunknown_target')
    await dialog.getByRole('button', { name: 'Import workflow' }).click()
    await expect(dialog.getByText('steps[1].outcomes[0].to')).toBeVisible()
    await expect(dialog.getByText('The step does not exist.')).toBeVisible()

    await dialog.getByLabel('Or paste the YAML').fill('name: From YAML\nsteps: []')
    await dialog.getByRole('button', { name: 'Import workflow' }).click()
    await expect(page.getByText('Workflow imported')).toBeVisible()
    await expect(page.getByRole('heading', { name: 'From YAML', level: 1 })).toBeVisible()
  })

  test('a workflow is exported as YAML', async ({ page }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    const download = page.waitForEvent('download')
    await page.getByRole('button', { name: 'Export as YAML' }).click()
    expect((await download).suggestedFilename()).toBe('default.yaml')
  })
})

test.describe('runners', () => {
  test('a runner is created and its token shows once', async ({ page }) => {
    await page.goto('/en-US/runners')
    await page.getByRole('button', { name: 'New runner' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'New runner' })
    await expect(dialog.getByText(/share a pause after a usage limit/)).toBeVisible()
    await dialog.getByLabel('Name').fill('build-box')
    await dialog.getByLabel('Account').fill('work')
    await dialog.getByLabel('Slots for claude').fill('3')
    await dialog.getByRole('button', { name: 'Create runner' }).click()

    const token = page.getByRole('dialog', { name: 'Token of the new runner' })
    await expect(token).toContainText('You will not see this token again')
    await expect(token.getByLabel('Token')).toHaveValue(/^wkr_mock_token_/)
    await token.getByRole('button', { name: 'I have copied it' }).click()
    await expect(token).toBeHidden()
    // The token is gone from the page and from the form of the runner.
    await expect(page.locator('input[value^="wkr_"]')).toHaveCount(0)
    expect(await page.content()).not.toContain('wkr_mock_token_')
    await expect(page.getByText('build-box')).toBeVisible()
    await expect(page.getByText('claude: 3 slots')).toBeVisible()
  })

  test('the token is replaced after a question and shows once', async ({ page }) => {
    await page.goto('/en-US/runners')
    await page.getByRole('button', { name: 'Replace token' }).click()
    const confirm = page.getByRole('alertdialog', { name: 'Replace the token of workstation?' })
    await expect(confirm).toContainText('stops working at once')
    await confirm.getByRole('button', { name: 'Replace token' }).click()
    const token = page.getByRole('dialog', { name: 'New token of workstation' })
    await expect(token.getByLabel('Token')).toHaveValue(/^wkr_rotated_token_/)
    await token.getByRole('button', { name: 'I have copied it' }).click()
    expect(await page.content()).not.toContain('wkr_rotated_token_')
  })

  test('a runner is disabled and enabled', async ({ page }) => {
    await page.goto('/en-US/runners')
    await page.getByRole('switch', { name: 'Enabled' }).click()
    await expect(page.getByText('Runner disabled')).toBeVisible()
    await expect(page.getByText('Disabled', { exact: true })).toBeVisible()
    await page.getByRole('switch', { name: 'Enabled' }).click()
    await expect(page.getByText('Runner enabled')).toBeVisible()
  })

  test('the box tells how to start the runner', async ({ page }) => {
    await page.goto('/en-US/runners')
    await expect(page.getByText('runner run --server http://127.0.0.1:8787')).toBeVisible()
    await expect(page.getByRole('link', { name: 'Read the runner documentation' })).toHaveAttribute(
      'href',
      /docs\.windkraft\.dev/,
    )
  })
})

test.describe('settings', () => {
  test('the scheduler is paused after a question and resumed', async ({ page }) => {
    await page.goto('/en-US/settings')
    await expect(page.getByText('The scheduler is running.')).toBeVisible()
    await expect(page.getByText('1 of 2 running')).toBeVisible()
    await expect(page.getByText('personal paused claude until')).toBeVisible()
    await page.getByRole('button', { name: 'Pause' }).click()
    const dialog = page.getByRole('alertdialog', { name: 'Pause the scheduler?' })
    await expect(dialog).toContainText('Runs that are running finish')
    await dialog.getByRole('button', { name: 'Pause' }).click()
    await expect(page.getByText('Scheduler paused')).toBeVisible()
    await expect(page.getByText('The scheduler is paused.')).toBeVisible()
    await page.getByRole('button', { name: 'Resume' }).click()
    await expect(page.getByText('Scheduler resumed')).toBeVisible()
  })

  test('the project for suggestions is chosen', async ({ page }) => {
    await page.goto('/en-US/settings')
    await page.getByLabel('Tool').selectOption({ label: 'shop-api' })
    await page.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Settings saved')).toBeVisible()
    await page.reload()
    await expect(page.getByLabel('Tool')).toHaveValue(/0192f0a0/)
    await expect(page.getByLabel('Skill')).toHaveValue('')
  })

  test('an agent profile is created and edited, with its arguments as rows', async ({ page }) => {
    await page.goto('/en-US/settings?tab=profiles')
    await expect(page.getByText('claude-sonnet')).toBeVisible()
    await page.getByRole('button', { name: 'New profile' }).click()
    const dialog = page.getByRole('dialog', { name: 'New agent profile' })
    await expect(dialog.getByText(/allow list/)).toBeVisible()
    await dialog.getByLabel('Name').fill('claude-opus')
    await dialog.getByLabel('Model').fill('opus')
    await dialog.getByRole('button', { name: 'Add argument' }).click()
    await dialog.getByLabel('Argument 1', { exact: true }).fill('--max-turns')
    await dialog.getByRole('button', { name: 'Create profile' }).click()
    await expect(page.getByText('Profile created')).toBeVisible()
    await expect(page.getByText('claude · opus · --max-turns')).toBeVisible()

    // A name that exists is refused next to its field.
    await page.getByRole('button', { name: 'New profile' }).click()
    const again = page.getByRole('dialog', { name: 'New agent profile' })
    await again.getByLabel('Name').fill('claude-opus')
    await again.getByLabel('Model').fill('opus')
    await again.getByRole('button', { name: 'Create profile' }).click()
    await expect(again.getByText('This value is already in use.')).toBeVisible()
    await expect(again.getByLabel('Name')).toBeFocused()
  })
})

test.describe('a blocked agent', () => {
  test('the explanation wraps at phone width', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 })
    await page.goto(`/en-US/tasks/${taskId(5)}`)
    await expect(page.getByRole('alert').filter({ hasText: 'The agent cannot go on' })).toBeVisible()
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)
  })
})

test.describe('accessibility of the admin views', () => {
  const views = [
    ['projects', '/en-US/projects'],
    ['workflows', '/en-US/workflows'],
    ['workflow editor', `/en-US/workflows/${defaultWorkflow}`],
    ['runners', '/en-US/runners'],
    ['settings', '/en-US/settings'],
    ['agent profiles', '/en-US/settings?tab=profiles'],
  ] as const

  for (const scheme of ['light', 'dark'] as const) {
    for (const [name, path] of views) {
      test(`${name} has no finding in ${scheme} mode`, async ({ page }) => {
        await page.emulateMedia({ colorScheme: scheme })
        await page.goto(path)
        await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
        if (name === 'workflow editor')
          await expect(page.getByRole('group', { name: /^Step 1:/ })).toBeVisible()
        if (name === 'settings') await expect(page.getByText('1 of 2 running')).toBeVisible()
        if (name === 'agent profiles') await expect(page.getByText('claude-sonnet')).toBeVisible()
        if (name === 'runners') await expect(page.getByText('workstation')).toBeVisible()
        const result = await new AxeBuilder({ page }).analyze()
        expect(
          result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`),
        ).toEqual([])
      })
    }
  }

  test('the dialogs have no finding', async ({ page }) => {
    await page.goto('/en-US/projects')
    await page.getByRole('button', { name: 'New project' }).first().click()
    await expect(page.getByRole('dialog', { name: 'New project' })).toBeVisible()
    // The dialog fades in. The colours are final after that.
    await page.waitForTimeout(500)
    const result = await new AxeBuilder({ page }).analyze()
    expect(
      result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`),
    ).toEqual([])
  })
})
