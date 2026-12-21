// SPDX-License-Identifier: Elastic-2.0

import AxeBuilder from '@axe-core/playwright'
import type { Page } from '@playwright/test'
import { apiOrigin, expect, signIn, taskId, test } from './fixtures'

const defaultWorkflow = '0192f0a0-0000-7000-8000-000000000020'

// The server answers 409 and 422 on purpose. The browser logs them.
// 404: the settings page asks for a webhook the person does not have yet.
test.use({ allowStatuses: [404, 409, 422] })

/** Everything the app holds in Pinia and in the cache of the query library, as text. */
async function appState(page: Page): Promise<string> {
  return page.evaluate(() => {
    const root = document.querySelector('#__nuxt') as unknown as {
      __vue_app__: {
        config: {
          globalProperties: { $pinia: { state: { value: unknown }; _s: Map<string, { $state: unknown }> } }
        }
      }
    }
    const pinia = root.__vue_app__.config.globalProperties.$pinia
    const seen = new WeakSet<object>()
    const walk = (value: unknown): unknown => {
      if (value === null || typeof value !== 'object') return value
      const object = value as Record<string, unknown> & { __v_isRef?: boolean; value?: unknown }
      if (seen.has(object)) return '[seen]'
      seen.add(object)
      if (object.__v_isRef) return walk(object.value)
      if (value instanceof Map) return [...value.entries()].map(([key, item]) => [walk(key), walk(item)])
      if (Array.isArray(value)) return value.map(walk)
      const result: Record<string, unknown> = {}
      for (const key of Object.keys(object)) {
        try {
          result[key] = walk(object[key])
        } catch {
          result[key] = '[unreadable]'
        }
      }
      return result
    }
    const stores: unknown[] = []
    for (const store of pinia._s.values()) stores.push(walk(store))
    return JSON.stringify([walk(pinia.state.value), stores])
  })
}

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
    await dialog.getByLabel('Repository', { exact: true }).fill('gitlab.com/example/docs')
    await dialog.getByRole('button', { name: 'Create project' }).click()
    await expect(dialog.getByText('The format is not valid.')).toBeVisible()
    await expect(dialog.getByText(/git@github.com:owner\/name.git/)).toBeVisible()

    await dialog.getByLabel('Repository', { exact: true }).fill('git@github.com:example/docs.git')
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
    await dialog.getByLabel('Repository', { exact: true }).fill('git@github.com:example/other.git')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog.getByText('This is in use and cannot change.')).toBeVisible()
    await expect(dialog.getByLabel('Repository', { exact: true })).toBeFocused()
  })

  test('archive asks first, refuses a project with open tasks and restores', async ({ page }) => {
    await page.goto('/en-US/projects')
    await page.getByRole('button', { name: 'Archive' }).click()
    const dialog = page.getByRole('alertdialog', { name: 'Archive shop-api?' })
    await expect(dialog).toContainText('disappears from the lists')
    await dialog.getByRole('button', { name: 'Archive project' }).click()
    await expect(page.getByText('This project still has open tasks.')).toBeVisible()

    // A project without tasks can go and come back.
    await page.getByRole('button', { name: 'New project' }).first().click()
    const create = page.getByRole('dialog', { name: 'New project' })
    await create.getByLabel('Name').fill('docs')
    await create.getByLabel('Repository', { exact: true }).fill('git@github.com:example/docs.git')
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
    await page
      .getByRole('group', { name: /^Step 1:/ })
      .getByRole('button', { expanded: false })
      .click()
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

  test('the guard also asks when another workflow opens under the same page', async ({ page }) => {
    await page.goto('/en-US/workflows')
    await page.getByRole('button', { name: 'Import' }).click()
    await page.getByRole('dialog').getByLabel('Or paste the YAML').fill('name: Other\nsteps: []')
    await page.getByRole('dialog').getByRole('button', { name: 'Import workflow' }).click()
    await expect(page.getByRole('heading', { name: 'Other', level: 1 })).toBeVisible()
    const other = new URL(page.url()).pathname

    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await page.getByLabel('Name', { exact: true }).first().fill('Changed')
    await page.evaluate((path) => {
      const root = document.querySelector('#__nuxt') as unknown as {
        __vue_app__: { config: { globalProperties: { $router: { push: (to: string) => void } } } }
      }
      root.__vue_app__.config.globalProperties.$router.push(path)
    }, other)
    const dialog = page.getByRole('alertdialog', { name: 'Leave without saving?' })
    await expect(dialog).toBeVisible()
    await dialog.getByRole('button', { name: 'Stay and keep editing' }).click()
    await expect(page).toHaveURL(new RegExp(defaultWorkflow))
    await expect(page.getByLabel('Name', { exact: true }).first()).toHaveValue('Changed')
  })

  test('a refused Back leaves the history where it was', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await page.getByRole('link', { name: 'Workflows' }).click()
    await page.getByRole('link', { name: /Default/ }).click()
    await expect(page).toHaveURL(new RegExp(defaultWorkflow))
    await page.getByLabel('Name', { exact: true }).first().fill('Changed')
    await page.goBack()
    const dialog = page.getByRole('alertdialog', { name: 'Leave without saving?' })
    await expect(dialog).toBeVisible()
    await dialog.getByRole('button', { name: 'Stay and keep editing' }).click()
    await expect(page).toHaveURL(new RegExp(defaultWorkflow))
    // One step back still goes to the list of workflows.
    await page.getByLabel('Name', { exact: true }).first().fill('Default')
    await page.goBack()
    await expect(page).toHaveURL(/\/en-US\/workflows$/)
  })

  test('a conflict on save keeps the unsaved state and offers to reload', async ({ page, request }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    const name = page.getByLabel('Name', { exact: true }).first()
    await name.fill('My version')
    await request.post(`${apiOrigin}/__mock/bump-workflow/${defaultWorkflow}`)
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(page.getByText('The workflow changed in the meantime')).toBeVisible()
    await expect(name).toHaveValue('My version')

    // Reload asks first: the draft is lost.
    await page.getByRole('button', { name: 'Reload', exact: true }).click()
    const dialog = page.getByRole('alertdialog', { name: 'Reload and drop your changes?' })
    await expect(dialog).toContainText('unsaved changes')
    await dialog.getByRole('button', { name: 'Reload and drop my changes' }).click()
    await expect(page.getByText('Workflow reloaded')).toBeVisible()
    await expect(name).toHaveValue('Default')
    await expect(page.getByText('Unsaved changes')).toBeHidden()
  })

  test('a conflict can be overwritten with the own version', async ({ page, request }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await page.getByLabel('Name', { exact: true }).first().fill('My version')
    await request.post(`${apiOrigin}/__mock/bump-workflow/${defaultWorkflow}`)
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(page.getByText('The workflow changed in the meantime')).toBeVisible()
    await page.getByRole('button', { name: 'Overwrite with my version' }).click()
    await expect(page.getByText('Workflow saved')).toBeVisible()
    await expect(page.getByText('The workflow changed in the meantime')).toBeHidden()
    const sent = (await (await request.get(`${apiOrigin}/__mock/last-workflow`)).json()) as {
      name: string
      version: number
    }
    expect(sent.name).toBe('My version')
    expect(sent.version).toBe(2)
  })

  test('server errors show at the right step and field', async ({ page }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await page
      .getByRole('group', { name: /^Step 2:/ })
      .getByRole('button', { expanded: false })
      .click()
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

test.describe('the editor', () => {
  const step = (page: Page, position: number) =>
    page.getByRole('group', { name: new RegExp(`^Step ${position}:`) })
  const lastBody = async (request: import('@playwright/test').APIRequestContext) =>
    (await (await request.get(`${apiOrigin}/__mock/last-workflow`)).json()) as {
      name: string
      steps: {
        key: string
        agent?: Record<string, unknown>
        human?: unknown
        check?: Record<string, unknown>
        max_visits: number | null
        outcomes: { key: string; to: string }[]
      }[]
    }

  test('a step is one row until it opens, with its outcomes in a short line', async ({ page }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    const second = step(page, 2)
    await expect(second).toContainText('Plan approval')
    await expect(second).toContainText('plan_approval')
    await expect(second).toContainText('approve → The next step, reject → Plan')
    await expect(second.getByLabel('Name')).toHaveCount(0)

    // Click and Enter both open and close a step.
    const header = second.locator('[id$="-toggle"]')
    await header.click()
    await expect(second.getByLabel('Name')).toBeVisible()
    await header.focus()
    await page.keyboard.press('Enter')
    await expect(second.getByLabel('Name')).toHaveCount(0)
  })

  test('at most one step is open unless expand all is used', async ({ page }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await step(page, 1).getByRole('button', { expanded: false }).click()
    await expect(step(page, 1).getByLabel('Name')).toBeVisible()
    // Opening another step folds the first one.
    await step(page, 2).getByRole('button', { expanded: false }).click()
    await expect(step(page, 2).getByLabel('Name')).toBeVisible()
    await expect(step(page, 1).getByLabel('Name')).toHaveCount(0)

    // A new empty step is open and the others fold.
    await page.getByRole('button', { name: 'Add step' }).click()
    await expect(step(page, 4).getByLabel('Name')).toBeVisible()
    await expect(step(page, 2).getByLabel('Name')).toHaveCount(0)

    // Expand all lifts the rule until collapse all.
    await page.getByRole('button', { name: 'Expand all' }).click()
    await step(page, 1).getByRole('button', { expanded: true }).click()
    await expect(step(page, 1).getByLabel('Name')).toHaveCount(0)
    await expect(step(page, 2).getByLabel('Name')).toBeVisible()
    await expect(step(page, 3).getByLabel('Prompt')).toBeVisible()
    await page.getByRole('button', { name: 'Collapse all' }).click()
    await step(page, 1).getByRole('button', { expanded: false }).click()
    await step(page, 2).getByRole('button', { expanded: false }).click()
    await expect(step(page, 1).getByLabel('Name')).toHaveCount(0)
  })

  test('expand all, collapse all and the rows of the flow list', async ({ page }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await page.getByRole('button', { name: 'Expand all' }).click()
    await expect(page.getByLabel('Name', { exact: false })).not.toHaveCount(1)
    await expect(step(page, 3).getByLabel('Prompt')).toBeVisible()
    await page.getByRole('button', { name: 'Collapse all' }).click()
    await expect(step(page, 3).getByLabel('Prompt')).toHaveCount(0)

    // A row of the flow list opens its step and moves the focus to it.
    await page
      .getByRole('region', { name: 'Flow' })
      .getByRole('button', { name: /Implement/ })
      .click()
    await expect(step(page, 3).getByLabel('Prompt')).toBeVisible()
    await expect(step(page, 3).getByRole('button', { expanded: true })).toBeFocused()
  })

  test('a step with an error opens when the save finds it', async ({ page }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    const first = step(page, 1)
    await first.getByRole('button', { expanded: false }).click()
    await first.getByLabel('Name').fill('')
    await first.getByRole('button', { expanded: true }).click()
    await expect(first.getByLabel('Name')).toHaveCount(0)
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(first.getByLabel('Name')).toBeVisible()
    await expect(first.getByLabel('Name')).toBeFocused()
    await expect(first.getByText('This field is required.')).toBeVisible()
    await expect(first).toContainText('Needs a look')
  })

  test('a key that passes through an existing key does not take its outcomes', async ({ page, request }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await page.getByRole('button', { name: 'Add step' }).click()
    const added = step(page, 4)
    await added.getByLabel('Name').fill('Extra')
    await added.getByLabel('Agent profile').selectOption('claude-sonnet')
    await added.getByLabel('Prompt').fill('Do more.')

    // The approval of step 2 goes to the new step. Its reject still goes to Plan. Opening step 2
    // folds the new step.
    const second = step(page, 2)
    await second.getByRole('button', { expanded: false }).click()
    await second.getByLabel('Leads to').first().selectOption({ label: 'Extra' })

    // The key is typed letter by letter. It passes through "plan" and through "next".
    await added.getByRole('button', { expanded: false }).click()
    const key = added.getByLabel('Key')
    await key.fill('')
    await key.pressSequentially('plan_b')
    await key.fill('')
    await key.pressSequentially('next_s')
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(page.getByText('Workflow saved')).toBeVisible()

    const body = await lastBody(request)
    const review = body.steps.find((item) => item.key === 'plan_approval')
    expect(review?.outcomes).toEqual([
      { key: 'approve', to: 'next_s' },
      { key: 'reject', to: 'plan' },
    ])
    const plan = body.steps.find((item) => item.key === 'plan')
    expect(plan?.outcomes).toEqual([{ key: 'done', to: 'next' }])
    expect(body.steps.map((item) => item.key)).toEqual(['plan', 'plan_approval', 'implement', 'next_s'])
  })

  test('a changed type sends the object of the new type and none of the old', async ({ page, request }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    const first = step(page, 1)
    await first.getByRole('button', { expanded: false }).click()
    await first.getByLabel('Type', { exact: true }).selectOption('check')
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(page.getByText('Workflow saved')).toBeVisible()
    const body = await lastBody(request)
    expect(body.steps[0]?.agent).toBeUndefined()
    expect(body.steps[0]?.check).toEqual({ action: 'wait_for_ci', timeout_seconds: 7200 })
    expect(body.steps[0]?.outcomes.map((outcome) => outcome.key)).toEqual(['ok', 'failed'])
  })

  test('the checks before the save use the messages of the server codes', async ({ page }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    const third = step(page, 3)
    await third.getByRole('button', { expanded: false }).click()
    await third.getByLabel('Prompt').fill('  ')
    await third.getByLabel('Outcome', { exact: true }).first().fill('blocked')
    await third.getByRole('button', { name: 'Add outcome' }).click()
    await third.getByLabel('Outcome', { exact: true }).nth(1).fill('Not Valid')
    await third.getByRole('button', { name: 'Add outcome' }).click()
    await third.getByLabel('Outcome', { exact: true }).nth(2).fill('blocked')
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(third.getByText('This field is required.').first()).toBeVisible()
    await expect(third.getByText('This key is reserved.').first()).toBeVisible()
    await expect(third.getByText('The format is not valid.')).toBeVisible()
  })

  test('an empty timeout means the default and a fraction is refused', async ({ page, request }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    const first = step(page, 1)
    await first.getByRole('button', { expanded: false }).click()
    await first.getByLabel('Timeout in seconds').fill('1.5')
    await first.getByLabel('Most visits').fill('2.5')
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(first.getByText('The format is not valid.')).toHaveCount(2)

    await first.getByLabel('Timeout in seconds').fill('')
    await first.getByLabel('Most visits').fill('')
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(page.getByText('Workflow saved')).toBeVisible()
    const body = await lastBody(request)
    expect(body.steps[0]?.agent).toEqual({
      agent_profile: 'claude-sonnet',
      prompt: 'Plan it.',
      read_other_repositories: false,
      writes: false,
    })
    expect(body.steps[0]?.max_visits).toBeNull()
  })

  test('the export has the saved version, so it waits until the changes are saved', async ({ page }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    const exportButton = page.getByRole('button', { name: 'Export as YAML' })
    await expect(exportButton).toBeEnabled()
    await page.getByLabel('Name', { exact: true }).first().fill('Changed')
    await expect(exportButton).toBeDisabled()
    await expect(page.getByText('The export has the saved version.')).toBeVisible()
  })

  test('a file larger than 1 MiB is not read', async ({ page }) => {
    await page.goto('/en-US/workflows')
    await page.getByRole('button', { name: 'Import' }).click()
    const dialog = page.getByRole('dialog', { name: 'Import a workflow' })
    await dialog.getByLabel('YAML file').setInputFiles({
      name: 'big.yaml',
      mimeType: 'application/yaml',
      buffer: Buffer.alloc(1024 * 1024 + 1, 'a'),
    })
    await expect(dialog.getByText('The file is larger than 1 MiB.')).toBeVisible()
    await expect(dialog.getByLabel('Or paste the YAML')).toHaveValue('')
  })
})

test.describe('API tokens', () => {
  test('a token is created, shows once, is listed and is revoked', async ({ page }) => {
    await page.goto('/en-US/settings')
    await expect(page.getByText('You have no API tokens.')).toBeVisible()
    await page.getByRole('button', { name: 'New token' }).click()
    const dialog = page.getByRole('dialog', { name: 'New API token' })
    await dialog.getByRole('button', { name: 'Create token' }).click()
    await expect(dialog.getByText('This field is required.')).toBeVisible()
    await dialog.getByLabel('Name').fill('claude')
    await expect(dialog.getByLabel('Expires')).toHaveValue('90')
    await dialog.getByLabel('Expires').selectOption('30')
    await dialog.getByRole('button', { name: 'Create token' }).click()

    const token = page.getByRole('dialog', { name: 'Your new API token' })
    await expect(token).toContainText('You will not see this token again')
    await expect(token.getByLabel('Token')).toHaveValue(/^wkp_mock_token_/)
    await token.getByRole('button', { name: 'I have copied it' }).click()
    await expect(token).toBeHidden()
    // The token is gone from the page and from the state of the app.
    expect(await page.content()).not.toContain('wkp_mock_token_')
    expect(await appState(page)).not.toContain('wkp_mock_token_')

    const list = page.getByRole('list', { name: 'Your API tokens' })
    await expect(list.getByText('claude')).toBeVisible()
    await expect(list).toContainText('Never used')
    // The expiry of a token of 30 days is a date, not "Never".
    const expiry = list.locator('dt', { hasText: /^Expires$/ }).locator('+ dd')
    await expect(expiry).toHaveCount(1)
    await expect(expiry).not.toHaveText('Never')
    await expect(expiry).toHaveText(/\d/)

    await page.getByRole('button', { name: 'Revoke the token claude' }).click()
    const confirm = page.getByRole('alertdialog', { name: 'Revoke the token claude?' })
    await expect(confirm).toContainText('stops working at once')
    await confirm.getByRole('button', { name: 'Revoke' }).click()
    await expect(page.getByText('Token revoked')).toBeVisible()
    await expect(page.getByText('You have no API tokens.')).toBeVisible()
  })

  test('a token without expiry says never', async ({ page }) => {
    await page.goto('/en-US/settings')
    await page.getByRole('button', { name: 'New token' }).click()
    const dialog = page.getByRole('dialog', { name: 'New API token' })
    await dialog.getByLabel('Name').fill('forever')
    await dialog.getByLabel('Expires').selectOption('unlimited')
    await dialog.getByRole('button', { name: 'Create token' }).click()
    await page
      .getByRole('dialog', { name: 'Your new API token' })
      .getByRole('button', { name: 'I have copied it' })
      .click()
    const expiry = page
      .getByRole('list', { name: 'Your API tokens' })
      .locator('dt', { hasText: /^Expires$/ })
      .locator('+ dd')
    await expect(expiry).toHaveText('Never')
  })
})

test.describe('runners', () => {
  test('a runner is created and its token shows once', async ({ page }) => {
    await page.goto('/en-US/runners')
    await page.getByRole('button', { name: 'New runner' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'New runner' })
    await expect(dialog.getByText(/pause together when it hits a usage limit/)).toBeVisible()
    await dialog.getByLabel('Name').fill('build-box')
    await dialog.getByLabel('Account', { exact: true }).fill('work')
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
    // Nor the state of the app nor the cache of the queries holds it.
    const state = await appState(page)
    expect(state).not.toContain('wkr_mock_token_')
    // The search looks at real state: the cache of the runner list is in it.
    expect(state).toContain('workstation')
    await expect(page.getByText('build-box')).toBeVisible()
    await expect(page.getByText('claude: 3 slots')).toBeVisible()
  })

  test('the token is replaced after a question and shows once', async ({ page }) => {
    await page.goto('/en-US/runners')
    await page.getByRole('button', { name: 'Replace token' }).click()
    const confirm = page.getByRole('alertdialog', { name: 'Replace the token of workstation?' })
    await expect(confirm).toContainText('stops working now')
    await confirm.getByRole('button', { name: 'Replace token' }).click()
    const token = page.getByRole('dialog', { name: 'New token of workstation' })
    await expect(token.getByLabel('Token')).toHaveValue(/^wkr_rotated_token_/)
    // Escape and a click outside do not close the dialog. Only its button does.
    await page.keyboard.press('Escape')
    await expect(token).toBeVisible()
    await page.mouse.click(5, 5)
    await expect(token).toBeVisible()
    await token.getByRole('button', { name: 'I have copied it' }).click()
    await expect(token).toBeHidden()
    expect(await page.content()).not.toContain('wkr_rotated_token_')
    expect(await appState(page)).not.toContain('wkr_rotated_token_')
  })

  test('a runner is disabled and enabled', async ({ page }) => {
    await page.goto('/en-US/runners')
    await page.getByRole('switch', { name: 'Enabled' }).click()
    await expect(page.getByText('Runner disabled')).toBeVisible()
    await expect(page.getByText('Disabled', { exact: true })).toBeVisible()
    await page.getByRole('switch', { name: 'Enabled' }).click()
    await expect(page.getByText('Runner enabled')).toBeVisible()
  })

  test('the latest metrics show and the dialog draws the charts', async ({ page }) => {
    await page.goto('/en-US/runners')
    await expect(page.getByTestId('runner-metrics')).toHaveText(
      'CPU 12% · RAM 3.1 GB / 16 GB · Disk 40 GB / 200 GB · Uptime 3d',
    )
    // The policy of the app forbids a <style> element, so the charts must not write one.
    const styles = await page.locator('style').count()
    await page.getByRole('button', { name: 'Metrics' }).click()
    const dialog = page.getByRole('dialog', { name: 'Metrics of workstation' })
    await expect(dialog.getByTestId('runner-metrics-charts')).toBeVisible()
    await expect(dialog.getByRole('img')).toHaveCount(3)
    await expect(dialog.getByTestId('runner-metrics-cpu').locator('svg path')).toHaveAttribute(
      'd',
      /^M[\d. ]+L/,
    )
    expect(await page.locator('style').count()).toBe(styles)
    await dialog.getByLabel('Range').selectOption('7d')
    await expect(dialog.getByTestId('runner-metrics-cpu')).toBeVisible()
    // The dialog fades in. The colors are final after that.
    await page.waitForTimeout(500)
    const result = await new AxeBuilder({ page }).analyze()
    expect(
      result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`),
    ).toEqual([])
  })

  test('the box tells how to start the runner', async ({ page }) => {
    await page.goto('/en-US/runners')
    await expect(page.getByText('runner run --server http://127.0.0.1:8787')).toBeVisible()
    await expect(page.getByRole('link', { name: 'Read the runner documentation' })).toHaveAttribute(
      'href',
      'https://github.com/ostendorf-cloud/windkraft/blob/main/docs/02.guides/3.run-a-runner.md',
    )
  })
})

test.describe('settings', () => {
  test('the webhook is created, shows its secret once, gets a new secret and is deleted', async ({
    page,
  }) => {
    await page.goto('/en-US/settings')
    const card = page.getByRole('heading', { name: 'Notifications', level: 2 })
    await expect(card).toBeVisible()
    await page.getByLabel('Address', { exact: true }).fill('http://example.com/hook')
    await page.getByRole('button', { name: 'Save address' }).click()
    await expect(page.getByText('Start the address with https://.')).toBeVisible()

    await page.getByLabel('Address', { exact: true }).fill('https://example.com/hook')
    await page.getByRole('button', { name: 'Save address' }).click()
    const secret = page.getByTestId('webhook-secret')
    await expect(secret).toContainText('not shown again')
    await expect(secret.getByRole('textbox')).toHaveValue(/^mock_secret_/)
    await expect(page.getByTestId('webhook-delivery')).toContainText('none yet')

    await secret.getByRole('button', { name: 'I have copied it' }).click()
    await expect(secret).toBeHidden()
    await page.reload()
    await expect(page.getByLabel('Address', { exact: true })).toHaveValue('https://example.com/hook')
    await expect(page.getByTestId('webhook-secret')).toHaveCount(0)

    await page.getByRole('button', { name: 'Make a new secret' }).click()
    await expect(page.getByTestId('webhook-secret').getByRole('textbox')).toHaveValue(/^mock_secret_/)

    await page.getByRole('button', { name: 'Delete webhook' }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Delete webhook' }).click()
    await expect(page.getByText('Webhook deleted')).toBeVisible()
    await expect(page.getByLabel('Address', { exact: true })).toHaveValue('')
  })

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

  test('a provider account gets its billing and the family rule is switched on', async ({ page }) => {
    await page.goto('/en-US/settings')
    const account = page.getByTestId('provider-personal')
    await expect(account).toContainText('Takes no run now: billing is unknown')
    await account.getByLabel('Billing').selectOption('subscription')
    await account.getByLabel('Reserve in percent').fill('30')
    await page.getByRole('button', { name: 'Save accounts' }).click()
    await expect(page.getByText('Provider accounts saved')).toBeVisible()
    await page.reload()
    await expect(page.getByTestId('provider-personal').getByLabel('Billing')).toHaveValue('subscription')
    await expect(page.getByTestId('provider-personal').getByLabel('Reserve in percent')).toHaveValue('30')
    await expect(page.getByTestId('provider-personal')).not.toContainText('Takes no run now')

    await page.getByLabel('Independent review').click()
    await expect(page.getByText('Setting saved')).toBeVisible()
    await page.reload()
    await expect(page.getByLabel('Independent review')).toBeChecked()
  })

  test('a provider account with a reserve above 90 is refused', async ({ page }) => {
    await page.goto('/en-US/settings')
    const account = page.getByTestId('provider-personal')
    await account.getByLabel('Reserve in percent').fill('95')
    await page.getByRole('button', { name: 'Save accounts' }).click()
    await expect(account).toContainText('Enter a whole number from 0 to 90.')
  })

  test('the project for suggestions is chosen', async ({ page }) => {
    await page.goto('/en-US/settings')
    await page.getByLabel('Ideas about windkraft itself').selectOption({ label: 'shop-api' })
    await page.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(page.getByText('Settings saved')).toBeVisible()
    await page.reload()
    await expect(page.getByLabel('Ideas about windkraft itself')).toHaveValue(/0192f0a0/)
    await expect(page.getByLabel('Ideas about skills')).toHaveValue('')
  })

  test('the default limits of a task are saved and kept after a reload', async ({ page }) => {
    await page.goto('/en-US/settings')
    await page.getByLabel('Runs').fill('12')
    await page.getByLabel('Run time (minutes)').fill('90')
    await page.getByLabel('Cost (USD)').fill('0')
    await page.getByRole('button', { name: 'Save limits' }).click()
    await expect(page.getByText('Enter an amount above zero.')).toBeVisible()
    await page.getByLabel('Cost (USD)').fill('5,5')
    await page.getByRole('button', { name: 'Save limits' }).click()
    await expect(page.getByText('Limits saved')).toBeVisible()
    await page.reload()
    await expect(page.getByLabel('Runs')).toHaveValue('12')
    await expect(page.getByLabel('Run time (minutes)')).toHaveValue('90')
    await expect(page.getByLabel('Cost (USD)')).toHaveValue('5.5')
  })

  test('a budget has a daily and a monthly amount, and needs one of them', async ({ page }) => {
    await page.goto('/en-US/settings')
    await page.getByRole('button', { name: 'Add a budget' }).click()
    await page.getByLabel('Account', { exact: true }).fill('team-api')
    await page.getByRole('button', { name: 'Save budgets' }).click()
    await expect(page.getByText('Enter a daily or a monthly amount.')).toBeVisible()
    await page.getByLabel('Daily budget (USD)').fill('2,5')
    await page.getByRole('button', { name: 'Save budgets' }).click()
    await expect(page.getByText('Budgets saved')).toBeVisible()
    await page.reload()
    await expect(page.getByLabel('Daily budget (USD)')).toHaveValue('2.5')
    await expect(page.getByLabel('Monthly budget (USD)')).toHaveValue('')
  })

  test('a project that is chosen and then archived shows as archived with its name', async ({ page }) => {
    await page.goto('/en-US/projects')
    await page.getByRole('button', { name: 'New project' }).first().click()
    const create = page.getByRole('dialog', { name: 'New project' })
    await create.getByLabel('Name').fill('docs')
    await create.getByLabel('Repository', { exact: true }).fill('git@github.com:example/docs.git')
    await create.getByRole('button', { name: 'Create project' }).click()
    await expect(page.getByText('Project created')).toBeVisible()

    await page.goto('/en-US/settings')
    await page.getByLabel('Ideas about prompts').selectOption({ label: 'docs' })
    await page.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(page.getByText('Settings saved')).toBeVisible()

    await page.goto('/en-US/projects')
    const row = page.getByRole('listitem').filter({ hasText: 'docs' })
    await row.getByRole('button', { name: 'Archive' }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Archive project' }).click()
    await expect(page.getByText('Project archived')).toBeVisible()

    await page.goto('/en-US/settings')
    await expect(page.getByLabel('Ideas about prompts')).toHaveValue(/0192f0a0/)
    await expect(page.getByLabel('Ideas about prompts').locator('option:checked')).toHaveText(
      'docs (archived)',
    )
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
    // The dialog fades in. The colors are final after that.
    await page.waitForTimeout(500)
    const result = await new AxeBuilder({ page }).analyze()
    expect(
      result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`),
    ).toEqual([])
  })
})
