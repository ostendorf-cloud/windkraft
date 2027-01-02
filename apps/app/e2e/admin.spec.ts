// SPDX-License-Identifier: Elastic-2.0

import type { Page, Request, Route } from '@playwright/test'
import type { components } from '@windkraft/api-client'
import {
  accessibilityFindings,
  apiOrigin,
  chooseFromMenu,
  expect,
  expectPending,
  expectRetryWithEnter,
  holdRequests,
  sentSettings,
  serverError,
  signIn,
  taskId,
  test,
} from './fixtures'
import { problem } from './mock-problem.ts'

type Schemas = components['schemas']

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

const runnerId = '0192f0a0-0000-7000-8000-000000000030'

/** Chooses an action in the menu of the runner `workstation`. */
async function choose(page: Page, name: string) {
  await page.getByRole('button', { name: 'Actions for workstation' }).click()
  await page.getByRole('menuitem', { name, exact: true }).click()
}

/** Changes the runners of the list on the way: the mock data has no such runner. */
async function changeRunners(page: Page, change: (runner: Schemas['Runner']) => void) {
  await page.route(`${apiOrigin}/v1/runners?*`, async (route) => {
    const response = await route.fetch()
    const body = await response.json()
    change(body.items[0])
    await route.fulfill({ response, json: body })
  })
}

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

test.describe('a request that the server fails', () => {
  test.use({ allowStatuses: [404, 409, 500] })

  test('a form keeps its input and the focus, and the Enter key sends it again', async ({ page }) => {
    await page.goto('/en-US/projects')
    const requests = await holdRequests(page, 'POST', /\/v1\/projects$/)
    await page.getByRole('button', { name: 'New project' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'New project' })
    await dialog.getByLabel('Name').fill('docs')
    const repository = dialog.getByLabel('Repository', { exact: true })
    await repository.fill('git@github.com:example/docs.git')
    const create = dialog.getByRole('button', { name: 'Create project' })
    // The Enter key of a field submits too, and it sends nothing while the first request is on its way.
    await repository.press('Enter')
    await expect.poll(requests.count).toBe(1)
    await repository.press('Enter')
    await expect(create).toHaveAttribute('aria-disabled', 'true')
    requests.release(serverError)
    await expect(dialog.getByRole('alert')).toContainText('The server had an error. Try again later.')
    await expect(repository).toBeFocused()
    await expect(repository).toHaveValue('git@github.com:example/docs.git')
    expect(requests.count()).toBe(1)

    await create.press('Enter')
    await expect.poll(requests.count).toBe(2)
    await expectPending(create)
    await page.keyboard.press('Enter')
    requests.release(serverError)
    await expect(dialog.getByRole('alert')).toBeVisible()
    await expect(create).toBeFocused()
    await expect(dialog.getByLabel('Name')).toHaveValue('docs')
    await page.keyboard.press('Enter')
    await expect.poll(requests.count).toBe(3)
    requests.release()
    await expect(page.getByText('Project created')).toBeVisible()
    expect(requests.count()).toBe(3)
  })

  test('a confirmation gives the focus back to its button, which opens it again', async ({ page }) => {
    await page.goto('/en-US/settings?tab=work')
    const requests = await holdRequests(page, 'PATCH', /\/v1\/scheduler$/)
    const pause = page.getByRole('main').getByRole('button', { name: 'Pause', exact: true })
    const dialog = page.getByRole('alertdialog', { name: 'Pause the scheduler?' })
    await pause.press('Enter')
    // Two presses before the page renders confirm once.
    await dialog.getByRole('button', { name: 'Pause' }).evaluate((button: HTMLElement) => {
      button.click()
      button.click()
    })
    await expect(dialog).toBeHidden()
    await expect.poll(requests.count).toBe(1)
    await expectPending(pause)
    await page.keyboard.press('Enter')
    await expect(dialog).toBeHidden()
    requests.release(serverError)
    await expect(page.getByText('The server had an error. Try again later.')).toBeVisible()
    await expect(pause).toBeFocused()
    await page.keyboard.press('Enter')
    await dialog.getByRole('button', { name: 'Pause' }).press('Enter')
    await expect.poll(requests.count).toBe(2)
    requests.release()
    await expect(page.getByText('The scheduler is paused.')).toBeVisible()
    expect(requests.count()).toBe(2)
  })

  test('the default of the providers is saved again with the Enter key', async ({ page }) => {
    await page.goto('/en-US/providers')
    const save = page.getByRole('button', { name: 'Save the default' })
    await expect(save).toBeEnabled()
    const requests = await holdRequests(page, 'PUT', /\/v1\/settings$/)
    await save.press('Enter')
    await expectRetryWithEnter(save, requests)
    await expect(page.getByText('Default saved')).toBeVisible()
  })

  test('the address of the webhook is saved again with the Enter key', async ({ page }) => {
    await page.goto('/en-US/settings')
    const address = page.getByLabel('Address', { exact: true })
    await address.fill('https://example.com/hook')
    await page.getByRole('button', { name: 'Save address' }).click()
    // The form follows the saved webhook until then.
    await expect(page.getByRole('button', { name: 'Delete webhook' })).toBeVisible()
    await address.fill('https://example.com/other')
    const requests = await holdRequests(page, 'PUT', /\/v1\/me\/webhook$/)
    const save = page.getByRole('button', { name: 'Save changes' })
    await save.press('Enter')
    await expectRetryWithEnter(save, requests)
    await expect(address).toHaveValue('https://example.com/other')
  })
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

  test('a new project starts with Default, which is not first in the list', async ({ page }) => {
    await page.goto('/en-US/projects')
    await page.getByRole('button', { name: 'New project' }).first().click()
    const workflow = page.getByRole('dialog', { name: 'New project' }).getByLabel('Workflow')
    await expect(workflow.locator('option').first()).toHaveText('Concept')
    await expect(workflow.locator('option:checked')).toHaveText('Default')
  })

  test('a project is edited and the runners are chosen', async ({ page }) => {
    await page.goto('/en-US/projects')
    await chooseFromMenu(page.getByRole('listitem').filter({ hasText: 'shop-api' }), 'Edit')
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
    await chooseFromMenu(page.getByRole('listitem').filter({ hasText: 'shop-api' }), 'Edit')
    const dialog = page.getByRole('dialog', { name: 'Edit project' })
    await dialog.getByLabel('Repository', { exact: true }).fill('git@github.com:example/other.git')
    const updated = page.waitForResponse(
      (response) => response.request().method() === 'PATCH' && response.url().includes('/projects/'),
    )
    await dialog.getByRole('button', { name: 'Save' }).click()
    const response = await updated
    expect(response.status()).toBe(409)
    const detail = 'The repository cannot change while a task of the project is open'
    expect(await response.json()).toMatchObject({ code: 'invalid_state', detail })
    await expect(page.getByText(detail)).toBeVisible()
  })

  test('archive asks first, refuses a project with open tasks and restores', async ({ page }) => {
    await page.goto('/en-US/projects')
    await chooseFromMenu(page.getByRole('listitem').filter({ hasText: 'shop-api' }), 'Archive')
    const dialog = page.getByRole('alertdialog', { name: 'Archive shop-api?' })
    await expect(dialog).toContainText('disappears from the lists')
    await dialog.getByRole('button', { name: 'Archive project' }).click()
    await expect(page.getByText('The project cannot be archived while a task of it is open')).toBeVisible()

    // A project without tasks can go and come back.
    await page.getByRole('button', { name: 'New project' }).first().click()
    const create = page.getByRole('dialog', { name: 'New project' })
    await create.getByLabel('Name').fill('docs')
    await create.getByLabel('Repository', { exact: true }).fill('git@github.com:example/docs.git')
    await create.getByRole('button', { name: 'Create project' }).click()
    await expect(page.getByText('Project created')).toBeVisible()
    const row = page.getByRole('listitem').filter({ hasText: 'docs' })
    await chooseFromMenu(row, 'Archive')
    await page.getByRole('alertdialog').getByRole('button', { name: 'Archive project' }).click()
    await expect(page.getByText('Project archived')).toBeVisible()
    await page.getByLabel('Show', { exact: true }).selectOption('archived')
    await expect(page).toHaveURL(/scope=archived/)
    await page.getByRole('button', { name: 'Restore' }).click()
    await expect(page.getByText('Project restored')).toBeVisible()
  })
})

test.describe('a red default branch', () => {
  const word = 'unbroken'.repeat(30)

  /** Gives the first project a hold: the mock data has none. The lift marks it. */
  async function hold(page: Page) {
    const state = { lifted: null as string | null }
    await page.route(`${apiOrigin}/v1/projects?*`, async (route) => {
      const response = await route.fetch()
      const body = await response.json()
      body.items[0].default_branch_checks = {
        state: 'red',
        head_sha: '0'.repeat(40),
        checked_at: '2026-01-01T00:00:00Z',
        red_checks: [{ name: word, url: 'https://github.com/example/shop/runs/1' }],
        merge_hold: {
          since: '2026-01-01T00:00:00Z',
          lifted_at: state.lifted,
          repair_task_id: taskId(1),
          repair_task_number: 7,
        },
      } satisfies Schemas['DefaultBranchChecks']
      await route.fulfill({ response, json: body })
    })
    await page.route(`${apiOrigin}/v1/projects/*/lift-merge-hold`, async (route) => {
      if (route.request().method() === 'OPTIONS') return route.fallback()
      state.lifted = '2026-01-01T01:00:00Z'
      const origin = (await route.request().headerValue('origin')) ?? ''
      await route.fulfill({
        status: 200,
        headers: { 'access-control-allow-origin': origin, 'access-control-allow-credentials': 'true' },
        json: {},
      })
    })
  }

  test('the project shows the hold, and a person lifts it after a question', async ({ page }) => {
    await hold(page)
    await page.goto('/en-US/projects')
    await expect(page.getByText('Merges are held since')).toBeVisible()
    await expect(page.getByRole('link', { name: word })).toHaveAttribute(
      'href',
      'https://github.com/example/shop/runs/1',
    )
    await expect(page.getByRole('link', { name: 'Repair task 7' })).toBeVisible()
    await page.getByRole('button', { name: 'Lift hold' }).click()
    const dialog = page.getByRole('alertdialog', { name: 'Lift the hold of shop-api?' })
    await dialog.getByRole('button', { name: 'Lift hold' }).click()
    await expect(page.getByText('The hold was lifted at')).toBeVisible()
    await expect(page.getByRole('button', { name: 'Lift hold' })).toHaveCount(0)
  })

  for (const scheme of ['light', 'dark'] as const) {
    test(`a long check name stays inside at phone width in ${scheme} mode`, async ({ page }) => {
      await hold(page)
      await page.emulateMedia({ colorScheme: scheme })
      await page.setViewportSize({ width: 360, height: 740 })
      await page.goto('/de-DE/projects')
      await expect(page.getByRole('button', { name: 'Sperre aufheben' })).toBeVisible()
      const overflow = await page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
      )
      expect(overflow).toBeLessThanOrEqual(0)
      expect(await accessibilityFindings(page)).toEqual([])
    })
  }
})

test.describe('priority groups', () => {
  test('groups are added, renamed, moved and removed, and a project moves into one', async ({ page }) => {
    await page.goto('/en-US/projects')
    const section = page.getByRole('region', { name: 'Priority groups' })
    await expect(section.getByText('Without priority groups')).toBeVisible()
    await expect(page.getByLabel('Priority group', { exact: true })).toHaveCount(0)

    for (const name of ['Customer work', 'Internal tools']) {
      await section.getByRole('button', { name: 'Add group' }).click()
      const dialog = page.getByRole('dialog', { name: 'Add group' })
      await dialog.getByLabel('Name').fill(name)
      await dialog.getByRole('button', { name: 'Add group' }).click()
      await expect(dialog).toBeHidden()
    }
    const rows = section.getByRole('listitem')
    await expect(rows).toHaveCount(2)
    await expect(section.getByText('Projects without a group count as in the last group.')).toBeVisible()

    await chooseFromMenu(rows.filter({ hasText: 'Internal tools' }), 'Move up')
    await expect(rows.first()).toContainText('Internal tools')
    await expect(section.getByRole('button', { name: 'Actions for Internal tools' })).toBeFocused()

    await chooseFromMenu(rows.filter({ hasText: 'Customer work' }), 'Rename')
    const rename = page.getByRole('dialog', { name: 'Rename priority group' })
    await rename.getByLabel('Name').fill('Internal tools')
    await rename.getByRole('button', { name: 'Save' }).click()
    await expect(rename.getByText('This value is already in use.')).toBeVisible()
    await rename.getByLabel('Name').fill('Clients')
    await rename.getByRole('button', { name: 'Save' }).click()
    await expect(rows.nth(1)).toContainText('Clients')

    const select = page.getByLabel('Priority group', { exact: true })
    await select.selectOption({ label: 'Clients' })
    await expect(rows.nth(1)).toContainText('1 project')

    await chooseFromMenu(rows.filter({ hasText: 'Clients' }), 'Remove')
    const confirm = page.getByRole('alertdialog', { name: 'Remove Clients?' })
    await expect(confirm).toContainText('count as in the last group')
    await confirm.getByRole('button', { name: 'Remove group' }).click()
    await expect(rows).toHaveCount(1)
    await expect(select).toHaveValue('')
  })

  test('after a failed save the select shows the saved group again', async ({ page }) => {
    const created = []
    for (const name of ['Customer work', 'Internal tools']) {
      const response = await page.request.post(`${apiOrigin}/v1/priority-groups`, { data: { name } })
      created.push(await response.json())
    }
    await page.goto('/en-US/projects')
    const select = page.getByLabel('Priority group', { exact: true }).first()
    const fail = () =>
      page.route(`${apiOrigin}/v1/projects/*/priority-group`, (route) =>
        route.request().method() === 'PUT'
          ? route.fulfill({
              status: 409,
              contentType: 'application/problem+json',
              headers: {
                'Access-Control-Allow-Origin': new URL(page.url()).origin,
                'Access-Control-Allow-Credentials': 'true',
              },
              body: JSON.stringify(problem(409, 'conflict', null).body),
            })
          : route.fallback(),
      )

    // From no group.
    await fail()
    const refused = page.waitForResponse((r) => r.request().method() === 'PUT')
    await select.selectOption({ label: 'Customer work' })
    await refused
    await expect(select).toHaveValue('')

    // From a saved group, and the same choice fails twice.
    await page.unroute(`${apiOrigin}/v1/projects/*/priority-group`)
    await select.selectOption({ label: 'Customer work' })
    await expect(page.getByRole('region', { name: 'Priority groups' })).toContainText('1 project')
    await fail()
    for (let attempt = 0; attempt < 2; attempt++) {
      const again = page.waitForResponse((r) => r.request().method() === 'PUT')
      await select.selectOption({ label: 'Internal tools' })
      await again
      await expect(select).toHaveValue(created[0].id)
    }
  })

  for (const scheme of ['light', 'dark'] as const) {
    for (const locale of ['en-US', 'de-DE']) {
      test(`a long group name stays inside at phone width, ${locale} in ${scheme} mode`, async ({ page }) => {
        const word = 'unbroken'.repeat(12)
        const created = await (
          await page.request.post(`${apiOrigin}/v1/priority-groups`, { data: { name: word } })
        ).json()
        await page.request.put(
          `${apiOrigin}/v1/projects/0192f0a0-0000-7000-8000-000000000010/priority-group`,
          {
            data: { priority_group_id: created.id },
          },
        )
        await page.emulateMedia({ colorScheme: scheme })
        await page.setViewportSize({ width: 360, height: 740 })
        await page.goto(`/${locale}/projects`)
        await expect(page.getByRole('listitem').filter({ hasText: word }).first()).toBeVisible()
        const overflow = await page.evaluate(
          () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
        )
        expect(overflow).toBeLessThanOrEqual(0)
        expect(await accessibilityFindings(page)).toEqual([])

        // The dialog that asks before a removal names the group in its title.
        const group = page.locator('ol').getByRole('listitem').filter({ hasText: word })
        await chooseFromMenu(group, locale === 'de-DE' ? 'Entfernen' : 'Remove')
        const dialog = page.getByRole('alertdialog')
        await expect(dialog).toBeVisible()
        expect(await dialog.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0)
        for (const button of await dialog.getByRole('button').all()) {
          await expect(button).toBeInViewport({ ratio: 1 })
        }
        expect(await accessibilityFindings(page)).toEqual([])
      })
    }
  }
})

test.describe('workflows', () => {
  test('a built-in workflow says so, shows its release and keeps its texts closed at first', async ({
    page,
  }) => {
    await page.goto('/en-US/workflows')
    await expect(page.getByRole('link', { name: /Default/ })).toContainText('Built in, 0.9.0')
    await page.getByRole('link', { name: /Default/ }).click()
    await expect(page.getByRole('heading', { name: 'Default', level: 1 })).toBeVisible()
    await expect(page.getByText('Built in, 0.9.0')).toBeVisible()
    await expect(
      page.getByText('so it is read only. You can change what runs an agent step and how long it may run.'),
    ).toBeVisible()
    await expect(page.getByLabel('Name', { exact: true })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Save workflow' })).toHaveCount(0)

    const flow = page.getByRole('region', { name: 'Flow' })
    await expect(flow).toContainText('Work: the agent may add tasks and suggestions')
    await expect(flow).toContainText('jumps back')
    await expect(flow).not.toContainText('Skills')

    const rules = flow.getByText('Never push to the default branch.')
    await expect(rules).toBeHidden()
    await flow.getByText('Rules of every step').click()
    await expect(rules).toBeVisible()
    const instruction = flow.getByText('Plan it.')
    await expect(instruction).toBeHidden()
    await flow.getByText('Instruction Plan', { exact: true }).click()
    await expect(instruction).toBeVisible()
  })

  test('changing what runs a step of a built-in workflow sends no other change', async ({
    page,
    request,
  }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await page.getByRole('button', { name: 'Change what runs Plan' }).click()
    const dialog = page.getByRole('dialog', { name: 'What runs Plan' })
    await dialog.getByLabel('Model').fill('opus')
    await dialog.getByRole('button', { name: 'Save' }).click()
    // The mock refuses every other change of a built-in workflow, as the server does.
    await expect(page.getByText('Saved', { exact: true })).toBeVisible()
    const sent = await (await request.get(`${apiOrigin}/__mock/last-workflow`)).json()
    expect(sent.rules).toBeUndefined()
    expect(sent.steps[0].agent.run).toEqual({ provider: 'claude', model: 'opus' })
  })

  for (const scheme of ['light', 'dark'] as const) {
    for (const [locale, rulesLabel, instructionLabel] of [
      ['en-US', 'Rules of every step', 'Instruction Plan'],
      ['de-DE', 'Regeln für jeden Schritt', 'Anweisung Plan'],
    ] as const) {
      test(`long unbroken words stay inside at phone width, ${locale} in ${scheme} mode`, async ({
        page,
      }) => {
        const word = 'unbroken'.repeat(30)
        await page.route(`${apiOrigin}/v1/workflows/${defaultWorkflow}`, async (route) => {
          const response = await route.fetch()
          const body = await response.json()
          body.name = word
          body.rules = word
          body.steps[0].name = 'Plan'
          body.steps[0].agent.instruction = word
          await route.fulfill({ response, json: body })
        })
        await page.emulateMedia({ colorScheme: scheme })
        await page.setViewportSize({ width: 360, height: 740 })
        await page.goto(`/${locale}/workflows/${defaultWorkflow}`)
        const flow = page.getByRole('region').filter({ has: page.getByTestId('workflow-rules') })
        await flow.getByText(rulesLabel).click()
        await flow.getByText(instructionLabel, { exact: true }).click()
        await expect(flow.getByTestId('step-instruction').first()).toContainText(word)
        const overflow = await page.evaluate(
          () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
        )
        expect(overflow).toBeLessThanOrEqual(0)
        expect(await accessibilityFindings(page)).toEqual([])
      })
    }
  }

  test('the list has no button to create or import a workflow', async ({ page }) => {
    await page.goto('/en-US/workflows')
    await expect(page.getByRole('link', { name: /Default/ })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Import' })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'New workflow' })).toHaveCount(0)
  })

  test('the YAML view is in the address and downloads the workflow', async ({ page }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await page.getByRole('button', { name: 'YAML', exact: true }).click()
    await expect(page).toHaveURL(/view=yaml/)
    await page.reload()
    await expect(page.getByTestId('workflow-yaml')).toContainText('name: Default')
    const download = page.waitForEvent('download')
    await page.getByRole('button', { name: 'Download YAML' }).click()
    expect((await download).suggestedFilename()).toBe('default.yaml')
  })

  test('the time limit of a step of a built-in workflow is set', async ({ page, request }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await page.getByRole('button', { name: 'Change what runs Plan' }).click()
    const dialog = page.getByRole('dialog', { name: 'What runs Plan' })
    await dialog.getByLabel('Time limit').fill('30')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog.getByText('The value is out of range.')).toBeVisible()
    await dialog.getByLabel('Time limit').fill('7200')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog).toBeHidden()
    const sent = await (await request.get(`${apiOrigin}/__mock/last-workflow`)).json()
    expect(sent.steps[0].agent.timeout_seconds).toBe(7200)
    expect(sent.steps[0].agent.run).toEqual({ provider: 'claude', model: 'sonnet' })
  })
})

/** Copies the built-in workflow and returns when the editor of the copy shows. */
async function customize(page: Page) {
  await page.goto(`/en-US/workflows/${defaultWorkflow}`)
  await page.getByRole('button', { name: 'Customize' }).click()
  await expect(page.getByRole('heading', { name: 'Edit Default (own)', level: 1 })).toBeVisible()
}

/** The card of one step of the editor, opened. */
async function openStep(page: Page, number: number, name: string) {
  const step = page.getByRole('group', { name: `Step ${number}: ${name}` })
  await step.getByRole('button', { expanded: false }).click()
  return step
}

const overflowOf = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)

test.describe('the workflow editor', () => {
  test('unreadable token limits block workflow saves even after folding a step', async ({ page }) => {
    await customize(page)
    const step = await openStep(page, 3, 'Implement')
    const writes: Request[] = []
    page.on('request', (r) => {
      if (r.method() === 'PUT' && r.url().includes('/v1/workflows/')) writes.push(r)
    })
    const warning = step.getByLabel('Warn at weighted tokens')
    const stop = step.getByLabel('Stop at weighted tokens')
    for (const input of [warning, stop]) {
      await input.pressSequentially('1e')
      await input.press('Tab')
      await expect(input).toHaveAttribute('aria-invalid', 'true')
    }
    await warning.fill('0')
    await step.getByRole('button', { expanded: true }).click()
    const save = page.getByRole('button', { name: 'Save workflow' })
    await save.click()
    await expect(stop).toBeFocused()
    expect(writes).toEqual([])
    await stop.fill('0')
    await save.click()
    await expect(page.getByText('Saved as revision 2')).toBeVisible()
    expect(writes).toHaveLength(1)
    expect(writes[0]!.postDataJSON().steps[2].agent).toMatchObject({
      run_warning_tokens: 0,
      run_stop_tokens: 0,
    })
  })

  test('a token limit counts as unsaved while its field has the focus', async ({ page }) => {
    await customize(page)
    const step = await openStep(page, 3, 'Implement')
    const stop = step.getByLabel('Stop at weighted tokens')
    await expect(page.getByText('Unsaved changes')).toBeHidden()
    await stop.pressSequentially('5000')
    await expect(stop).toBeFocused()
    await expect(page.getByText('Unsaved changes')).toBeVisible()
  })

  test('an unreadable task override blocks the run dialog', async ({ page }) => {
    await page.goto('/en-US/workflows/' + defaultWorkflow)
    await page.getByRole('button', { name: 'Change what runs Plan' }).click()
    const dialog = page.getByRole('dialog', { name: 'What runs Plan' })
    const limit = dialog.getByLabel('Weighted tokens per task')
    const writes: Request[] = []
    page.on('request', (r) => {
      if (r.method() === 'PUT' && r.url().includes('/v1/workflows/')) writes.push(r)
    })
    await limit.pressSequentially('1e')
    const save = dialog.getByRole('button', { name: 'Save' })
    await save.click()
    await expect(limit).toHaveAccessibleDescription(/The format is not valid/)
    expect(writes).toEqual([])
    await limit.fill('0')
    await save.click()
    await expect(dialog).toBeHidden()
    expect(writes).toHaveLength(1)
    expect(writes[0]!.postDataJSON().steps[0].agent.task_limit_tokens).toBe(0)
  })

  test('a new Open PR step offers runner publication', async ({ page }) => {
    await customize(page)
    await page.getByLabel('Type of the new step').selectOption('agent')
    await page.getByRole('button', { name: 'Add step' }).click()
    const step = page.getByRole('group', { name: /^Step 4:/ })
    await step.getByLabel('Key', { exact: true }).fill('open_pr')
    const publish = step.getByRole('checkbox', { name: 'Let the runner open the pull request' })
    await publish.press('Space')
    await expect(publish).toBeChecked()
  })

  test('a built-in workflow is customized, edited and saved', async ({ page, request }) => {
    await customize(page)
    const step = await openStep(page, 3, 'Implement')
    await expect(step.getByLabel('Key', { exact: true })).toBeDisabled()
    await step.getByLabel('Instruction').fill('Build it with tests.')
    await expect(page.getByText('Unsaved changes')).toBeVisible()
    // The flow next to the forms shows the unsaved text.
    const flow = page.getByRole('region', { name: 'Flow' })
    await flow.getByText('Instruction Implement', { exact: true }).click()
    await expect(flow).toContainText('Build it with tests.')

    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(page.getByText('Saved as revision 2')).toBeVisible()
    await expect(page.getByText('Unsaved changes')).toHaveCount(0)
    const sent = await (await request.get(`${apiOrigin}/__mock/last-workflow`)).json()
    expect(sent.steps[2].agent.instruction).toBe('Build it with tests.')
    expect(sent.steps[2].agent.run).toEqual({ provider: 'claude', model: 'sonnet' })

    await page.getByRole('link', { name: 'Back to the workflow' }).click()
    await expect(page.getByTestId('workflow-revision')).toHaveText('Revision 2')
    await expect(page.getByTestId('workflow-origin')).toHaveText('Copied from Default, revision 1')
  })

  test('steps are added, moved and removed, and a refused field shows at the field', async ({ page }) => {
    await customize(page)
    await page.getByLabel('Type of the new step').selectOption('check')
    await page.getByRole('button', { name: 'Add step' }).click()
    const added = page.getByRole('group', { name: 'Step 4: check_1' })
    await added.getByLabel('Name', { exact: true }).fill('Refuse me')
    await page.getByRole('button', { name: 'Move Refuse me up' }).click()
    await expect(page.getByRole('group', { name: 'Step 3: Refuse me' })).toBeVisible()
    await page.getByRole('button', { name: 'Save workflow' }).click()
    const refused = page.getByRole('group', { name: 'Step 3: Refuse me' })
    await expect(refused.getByText('The text is too long.')).toBeVisible()
    await expect(refused.getByLabel('Name', { exact: true })).toBeFocused()

    await page.getByRole('button', { name: 'Remove Refuse me' }).click()
    await expect(page.getByRole('group', { name: /^Step \d/ })).toHaveCount(3)
  })

  test('an approval can be one that only a person gives', async ({ page, request }) => {
    await customize(page)
    const step = await openStep(page, 2, 'Plan approval')
    await step.getByLabel('Only a person can approve').click()
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(page.getByText('Saved as revision 2')).toBeVisible()
    const sent = await (await request.get(`${apiOrigin}/__mock/last-workflow`)).json()
    expect(sent.steps[1].human.person_only).toBe(true)
    await page.getByRole('link', { name: 'Back to the workflow' }).click()
    await expect(page.getByText('Only a person can approve')).toBeVisible()
  })

  test('a save that meets a newer version says so and keeps the input', async ({ page, request }) => {
    await customize(page)
    const id = /workflows\/([^/]+)\/edit/.exec(page.url())?.[1] ?? ''
    await page.getByLabel('Name', { exact: true }).fill('My way')
    await request.post(`${apiOrigin}/__mock/bump-workflow/${id}`)
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(page.getByText('Not saved: the workflow has a newer version')).toBeVisible()
    await expect(page.getByLabel('Name', { exact: true })).toHaveValue('My way')
    await page.getByRole('button', { name: 'Overwrite' }).click()
    await expect(page.getByText('Saved as revision 2')).toBeVisible()
  })

  test.describe('with a server that fails', () => {
    test.use({ allowStatuses: [404, 409, 500] })

    test('Overwrite keeps the focus and is sent again with the Enter key', async ({ page, request }) => {
      await customize(page)
      const id = /workflows\/([^/]+)\/edit/.exec(page.url())?.[1] ?? ''
      await page.getByLabel('Name', { exact: true }).fill('My way')
      await request.post(`${apiOrigin}/__mock/bump-workflow/${id}`)
      await page.getByRole('button', { name: 'Save workflow' }).click()
      const overwrite = page.getByRole('button', { name: 'Overwrite' })
      await expect(overwrite).toBeVisible()
      const requests = await holdRequests(page, 'PUT', /\/v1\/workflows\/[^/]+$/)
      await overwrite.press('Enter')
      await expectRetryWithEnter(overwrite, requests)
      await expect(page.getByText('Saved as revision 2')).toBeVisible()
      await expect(page.getByLabel('Name', { exact: true })).toHaveValue('My way')
    })
  })

  test('leaving with unsaved changes asks first', async ({ page }) => {
    await customize(page)
    await page.getByLabel('Name', { exact: true }).fill('My way')
    await page.getByRole('link', { name: 'Back to the workflow' }).click()
    const dialog = page.getByRole('alertdialog', { name: 'Leave without saving?' })
    await dialog.getByRole('button', { name: 'Stay' }).click()
    await expect(page.getByLabel('Name', { exact: true })).toHaveValue('My way')
    await page.getByRole('link', { name: 'Back to the workflow' }).click()
    await dialog.getByRole('button', { name: 'Leave' }).click()
    await expect(page.getByRole('heading', { name: 'Default (own)', level: 1 })).toBeVisible()
  })

  test('a copy is compared with the current default', async ({ page }) => {
    await customize(page)
    const step = await openStep(page, 1, 'Plan')
    await step.getByLabel('Instruction').fill('Plan it in two parts.')
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(page.getByText('Saved as revision 2')).toBeVisible()
    await page.getByRole('link', { name: 'Back to the workflow' }).click()
    await page.getByRole('link', { name: 'Compare with current default' }).click()
    await expect(page.getByRole('heading', { name: 'Step plan' })).toBeVisible()
    await expect(page.locator('[data-kind="removed"]')).toContainText('−')
    await expect(page.locator('[data-kind="added"]')).toContainText('+')
    await expect(page.locator('[data-kind="added"]')).toContainText('Plan it in two parts.')
    await expect(page.getByText('kept 0', { exact: true })).toBeHidden()
    await page.getByText('9 unchanged lines').click()
    await expect(page.getByText('kept 0', { exact: true })).toBeVisible()
  })

  test('an own workflow is deleted, and one in use is not', async ({ page }) => {
    await customize(page)
    await page.getByRole('link', { name: 'Back to the workflow' }).click()
    await expect(page.getByTestId('workflow-revision')).toBeVisible()
    const url = page.url()

    // A project takes the copy, so the server refuses the delete and names it.
    await page.goto('/en-US/projects')
    await chooseFromMenu(page.getByRole('listitem').filter({ hasText: 'shop-api' }), 'Edit')
    const project = page.getByRole('dialog')
    await project.getByLabel('Workflow').selectOption({ label: 'Default (own)' })
    await project.getByRole('button', { name: 'Save' }).click()
    await expect(project).toBeHidden()
    await page.goto(url)
    await page.getByRole('button', { name: 'Delete workflow' }).click()
    const dialog = page.getByRole('alertdialog', { name: 'Delete the workflow Default (own)?' })
    await dialog.getByRole('button', { name: 'Delete workflow' }).click()
    await expect(dialog.getByRole('alert')).toContainText('used by the project')

    await dialog.getByRole('button', { name: 'Cancel' }).click()
    await page.goto('/en-US/projects')
    await chooseFromMenu(page.getByRole('listitem').filter({ hasText: 'shop-api' }), 'Edit')
    await project.getByLabel('Workflow').selectOption({ label: 'Default' })
    await project.getByRole('button', { name: 'Save' }).click()
    await expect(project).toBeHidden()
    await page.goto(url)
    await page.getByRole('button', { name: 'Delete workflow' }).click()
    await dialog.getByRole('button', { name: 'Delete workflow' }).click()
    await expect(page.getByText('Workflow deleted')).toBeVisible()
    await expect(page.getByRole('link', { name: /Default \(own\)/ })).toHaveCount(0)
  })

  for (const scheme of ['light', 'dark'] as const) {
    for (const locale of ['en-US', 'de-DE'] as const) {
      test(`the editor and the comparison fit a phone, ${locale} in ${scheme} mode`, async ({ page }) => {
        await customize(page)
        const id = /workflows\/([^/]+)\/edit/.exec(page.url())?.[1] ?? ''
        const word = 'unbroken'.repeat(12)
        await page.getByLabel('Name', { exact: true }).fill(word.slice(0, 96))
        const step = await openStep(page, 1, 'Plan')
        await step.getByLabel('Instruction').fill(word.repeat(4))
        // The name is the name of the group, so it comes last.
        await step.getByLabel('Name', { exact: true }).fill(word.slice(0, 60))
        await page.getByRole('button', { name: 'Save workflow' }).click()
        await expect(page.getByText('Saved as revision 2')).toBeVisible()

        await page.emulateMedia({ colorScheme: scheme })
        await page.setViewportSize({ width: 360, height: 740 })
        for (const path of ['edit', 'compare', '']) {
          await page.goto(`/${locale}/workflows/${id}/${path}`)
          await expect(page.getByRole('heading', { level: 1 })).toContainText('unbroken')
          if (path === 'edit') {
            await page.getByRole('button', { expanded: false }).filter({ hasText: 'plan' }).first().click()
          }
          if (path === 'compare') await expect(page.locator('[data-kind="added"]')).toBeVisible()
          expect(await overflowOf(page), path).toBeLessThanOrEqual(0)
          expect(await accessibilityFindings(page), path).toEqual([])
        }
      })
    }
  }
})

test.describe('computers that report usage', () => {
  test('a computer is added, shows its token once with the command, and is revoked', async ({ page }) => {
    await page.goto('/en-US/settings?tab=usage')
    const card = page.getByTestId('settings-usage-reporters')
    await expect(card).toContainText('No computer reports usage.')
    await card.getByRole('button', { name: 'Add computer' }).click()
    const dialog = page.getByRole('dialog', { name: 'Add a computer' })
    await dialog.getByRole('button', { name: 'Add computer' }).click()
    await expect(dialog.getByText('This field is required.')).toBeVisible()
    await dialog.getByLabel('Name').fill('laptop')
    await dialog.getByRole('button', { name: 'Add computer' }).click()

    const token = page.getByRole('dialog', { name: 'The token of the computer' })
    await expect(token.getByLabel('Token')).toHaveValue(/^wku_mock_token_/)
    await expect(token.getByLabel('Command')).toHaveValue(/^windkraft usage external enable --server http/)
    await token.getByRole('button', { name: 'I have copied it' }).click()
    await expect(token).toBeHidden()
    expect(await page.content()).not.toContain('wku_mock_token_')
    expect(await appState(page)).not.toContain('wku_mock_token_')

    const list = card.getByRole('list', { name: 'Your computers that report usage' })
    await expect(list).toContainText('laptop')
    await expect(list).toContainText('No report yet')

    await card.getByRole('button', { name: 'Revoke the computer laptop' }).click()
    const confirm = page.getByRole('alertdialog', { name: 'Revoke the computer laptop?' })
    await expect(confirm).toContainText('stops working at once')
    await confirm.getByRole('button', { name: 'Revoke' }).click()
    await expect(page.getByText('Computer revoked')).toBeVisible()
    await expect(card).toContainText('No computer reports usage.')
  })

  test('a long name stays inside its row on a phone, in German, light and dark', async ({ page }) => {
    const long = 'x'.repeat(100)
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto('/de-DE/settings?tab=usage')
    const card = page.getByTestId('settings-usage-reporters')
    await card.getByRole('button', { name: 'Rechner anlegen' }).click()
    const dialog = page.getByRole('dialog', { name: 'Rechner anlegen' })
    await dialog.getByLabel('Name').fill(long)
    await dialog.getByRole('button', { name: 'Rechner anlegen' }).click()
    await page
      .getByRole('dialog', { name: 'Das Token des Rechners' })
      .getByRole('button', { name: 'Ich habe es kopiert' })
      .click()
    const box = await card.getByText(long, { exact: true }).boundingBox()
    expect(box!.x + box!.width).toBeLessThanOrEqual(390)
    for (const scheme of ['light', 'dark'] as const) {
      await page.emulateMedia({ colorScheme: scheme })
      expect(await accessibilityFindings(page)).toEqual([])
    }
  })
})

test.describe('API tokens', () => {
  test('a token is created, shows once, is listed and is revoked', async ({ page }) => {
    await page.goto('/en-US/account?panel=api-keys')
    await expect(page.getByText('You have no API tokens.')).toBeVisible()
    await page.getByRole('button', { name: 'New token' }).click()
    const dialog = page.getByRole('dialog', { name: 'New API token' })
    await dialog.getByRole('button', { name: 'Create token' }).click()
    await expect(dialog.getByText('This field is required.')).toBeVisible()
    const access = dialog.getByLabel('Access')
    await expect(access).toHaveValue('full')
    await access.selectOption('read')
    await expect(dialog).toContainText(
      'Can read everything a full access token can read, including recordings and the orchestrator conversation',
    )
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
    await expect(list).toContainText('Access: Read only')
    // The expiry of a token of 30 days is a date, not "Never".
    const expiry = list.getByText(/^Expires: /)
    await expect(expiry).toHaveCount(1)
    await expect(expiry).not.toHaveText('Expires: Never')
    await expect(expiry).toHaveText(/\d/)

    await page.getByRole('button', { name: 'Revoke the token claude' }).click()
    const confirm = page.getByRole('alertdialog', { name: 'Revoke the token claude?' })
    await expect(confirm).toContainText('stops working at once')
    await confirm.getByRole('button', { name: 'Revoke' }).click()
    await expect(page.getByText('Token revoked')).toBeVisible()
    await expect(page.getByText('You have no API tokens.')).toBeVisible()
  })

  test('a token without expiry says never', async ({ page }) => {
    await page.goto('/en-US/account?panel=api-keys')
    await page.getByRole('button', { name: 'New token' }).click()
    const dialog = page.getByRole('dialog', { name: 'New API token' })
    await page.setViewportSize({ width: 390, height: 844 })
    await dialog.getByLabel('Name').fill('forever')
    await dialog.getByLabel('Expires').selectOption('unlimited')
    await dialog.getByRole('button', { name: 'Create token' }).click()
    await page
      .getByRole('dialog', { name: 'Your new API token' })
      .getByRole('button', { name: 'I have copied it' })
      .click()
    const expiry = page.getByRole('list', { name: 'Your API tokens' }).getByText(/^Expires: /)
    await expect(expiry).toHaveText('Expires: Never')
  })
})

test.describe('runners', () => {
  test('a runner is created and its token shows once', async ({ page }) => {
    await page.goto('/en-US/runners')
    await page.getByRole('button', { name: 'Set up a runner' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'Set up a runner' })
    await dialog.getByLabel('Name').fill('build-box')
    await expect(dialog.getByLabel('Account', { exact: true })).toHaveCount(0)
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
    // There are two accounts of Claude Code, so the runner gets none and the card says where to put one.
    const row = page.getByRole('listitem').filter({ hasText: 'build-box' }).first()
    await expect(row.getByTestId('runner-program-claude')).toContainText(/no account, starts no run.*0 of 3/)
    await expect(row.getByRole('link', { name: 'Put one on in Accounts' })).toHaveAttribute(
      'href',
      '/en-US/providers',
    )
  })

  test('a runner gets a runner priority, which the card shows unless it is 0', async ({ page }) => {
    await page.goto('/en-US/runners')
    await page.getByRole('button', { name: 'Set up a runner' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'Set up a runner' })
    await expect(dialog.getByLabel('Runner priority')).toHaveValue('0')
    await dialog.getByLabel('Name').fill('strong-box')
    await dialog.getByLabel('Runner priority').fill('101')
    await dialog.getByRole('button', { name: 'Create runner' }).click()
    await expect(dialog.getByText('The value is out of range.')).toBeVisible()
    await dialog.getByLabel('Runner priority').fill('10')
    await dialog.getByRole('button', { name: 'Create runner' }).click()
    await page.getByRole('button', { name: 'I have copied it' }).click()

    const row = page.getByRole('listitem').filter({ hasText: 'strong-box' }).first()
    await chooseFromMenu(row, 'Show details')
    await expect(row).toContainText('Runner priority 10')
    // Pause writes the whole runner, the priority with it.
    await chooseFromMenu(row, 'Pause')
    await expect(page.getByText('Runner paused')).toBeVisible()
    await expect(row).toContainText('Runner priority 10')

    await row.getByRole('button', { name: 'Actions for strong-box' }).click()
    await page.getByRole('menuitem', { name: 'Edit' }).click()
    const edit = page.getByRole('dialog', { name: 'Edit runner' })
    await expect(edit.getByLabel('Runner priority')).toHaveValue('10')
    await edit.getByLabel('Runner priority').fill('-5')
    await edit.getByRole('button', { name: 'Save' }).click()
    await expect(row).toContainText('Runner priority -5')

    await row.getByRole('button', { name: 'Actions for strong-box' }).click()
    await page.getByRole('menuitem', { name: 'Edit' }).click()
    await edit.getByLabel('Runner priority').fill('0')
    await edit.getByRole('button', { name: 'Save' }).click()
    await expect(edit).toBeHidden()
    await expect(row).not.toContainText('Runner priority')
  })

  for (const [locale, label] of [
    ['en-US', 'Runner priority'],
    ['de-DE', 'Runner-Priorität'],
  ] as const) {
    test(`the runner priority fits a phone, ${locale}`, async ({ page }) => {
      await page.route(`${apiOrigin}/v1/runners?*`, async (route) => {
        const response = await route.fetch()
        const body = await response.json()
        body.items[0].priority = -100
        await route.fulfill({ response, json: body })
      })
      await page.setViewportSize({ width: 360, height: 740 })
      await page.goto(`/${locale}/runners`)
      await chooseFromMenu(page.getByRole('main'), /^(Show details|Details zeigen)$/)
      await expect(page.getByText(`${label} -100`)).toBeVisible()
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
    })
  }

  test('the token is replaced after a question and shows once', async ({ page }) => {
    await page.goto('/en-US/runners')
    await choose(page, 'Replace token')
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
    await expect(page.getByRole('button', { name: 'Actions for workstation' })).toBeFocused()
    expect(await page.content()).not.toContain('wkr_rotated_token_')
    expect(await appState(page)).not.toContain('wkr_rotated_token_')
  })

  test('the focus after Set up a runner does not go to a menu that was used before', async ({ page }) => {
    await page.goto('/en-US/runners')
    const actions = page.getByRole('button', { name: 'Actions for workstation' })
    await choose(page, 'Edit')
    await page.getByRole('dialog', { name: 'Edit runner' }).getByRole('button', { name: 'Cancel' }).click()
    await expect(actions).toBeFocused()

    const create = page.getByRole('button', { name: 'Set up a runner' })
    await create.click()
    const dialog = page.getByRole('dialog', { name: 'Set up a runner' })
    await dialog.getByLabel('Name').fill('build-box')
    await dialog.getByRole('button', { name: 'Create runner' }).click()
    await page.getByRole('button', { name: 'I have copied it' }).click()
    await expect(create).toBeFocused()

    // A dialog that is left without a runner gives the focus back too.
    await create.click()
    await dialog.getByRole('button', { name: 'Cancel' }).click()
    await expect(create).toBeFocused()
  })

  test.describe('with live events', () => {
    test.use({ liveEvents: true })

    test('the focus stays in the row when Check again leaves it', async ({ page, request }) => {
      // The mock API keeps the state: the list says that the check runs, as the server does.
      let checking = false
      await changeRunners(page, (runner) => {
        runner.capacity[1]!.sign_in.checking = checking
      })
      await page.goto('/en-US/runners')
      const row = page.getByTestId('runner-program-codex')
      await row.getByRole('button', { name: 'Check again' }).focus()
      // The check runs only after the app asked for it: a read before that keeps the button.
      const asked = page.waitForResponse((response) => response.url().endsWith('/sign-in-check'))
      await page.keyboard.press('Enter')
      await asked
      checking = true
      await request.post(`${apiOrigin}/__mock/emit/runner`)
      await expect(row.getByRole('button', { name: 'Check again' })).toHaveCount(0)
      await expect(row.getByTestId('runner-sign-in')).toBeFocused()
    })
  })

  test('an enabled runner without a connection says since when, a paused one does not', async ({ page }) => {
    let enabled = true
    await changeRunners(page, (runner) => {
      runner.enabled = enabled
      runner.connected = false
      runner.last_seen_at = '2026-12-25T12:30:00Z'
    })
    await page.goto('/en-US/runners')
    const line = page.getByTestId('runner-disconnected')
    await expect(line).toContainText(/heard nothing since .*2026/)
    await expect(page.getByTestId('runner-state').first()).toContainText('Not reachable, last contact')
    await expect(line).toHaveCount(1)
    enabled = false
    await page.reload()
    await expect(page.getByTestId('runner-pause').first()).toBeVisible()
    await expect(line).toHaveCount(0)
  })

  test('a runner is paused and resumed', async ({ page }) => {
    await page.goto('/en-US/runners')
    await choose(page, 'Pause')
    await expect(page.getByText('Runner paused')).toBeVisible()
    await expect(page.getByTestId('runner-state')).toContainText('Paused')
    await choose(page, 'Resume')
    await expect(page.getByText('Runner resumed')).toBeVisible()
  })

  test('a runner is deleted after it is paused and the tasks at risk are seen', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto('/en-US/runners')
    const actions = page.getByRole('button', { name: 'Actions for workstation' })
    const remove = page.getByRole('menuitem', { name: 'Delete' })
    await actions.click()
    await expect(remove).toBeDisabled()
    await expect(page.getByText('Pause the runner before you delete it.')).toBeVisible()
    await page.keyboard.press('Escape')
    await choose(page, 'Pause')
    await actions.click()
    await expect(page.getByText('Pause the runner before you delete it.')).toHaveCount(0)
    await remove.click()

    const dialog = page.getByRole('alertdialog', { name: 'Delete the runner workstation?' })
    await expect(dialog).toContainText('Sessions and usage stay under its name')
    await dialog.getByRole('button', { name: 'Delete runner' }).click()
    await expect(dialog.getByTestId('runner-delete-tasks')).toContainText('#12')
    // A long title without a break stays inside the dialog.
    expect(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    await dialog.getByRole('button', { name: 'Delete anyway' }).click()

    await expect(dialog).toBeHidden()
    await expect(page.getByText('Runner deleted')).toBeVisible()
    await expect(page.getByText('workstation')).toHaveCount(0)
  })

  test('a refused delete says why', async ({ page }) => {
    await page.route('**/v1/runners/*', async (route) => {
      if (route.request().method() !== 'DELETE') return route.fallback()
      await route.fulfill({
        status: 409,
        contentType: 'application/problem+json',
        headers: {
          'access-control-allow-origin': new URL(page.url()).origin,
          'access-control-allow-credentials': 'true',
        },
        body: JSON.stringify(
          problem(
            409,
            'invalid_state',
            'The runner is the only allowed runner of these projects: shop. Change their list of runners first.',
          ).body,
        ),
      })
    })
    await page.goto('/en-US/runners')
    await choose(page, 'Pause')
    await choose(page, 'Delete')
    const dialog = page.getByRole('alertdialog')
    await dialog.getByRole('button', { name: 'Delete runner' }).click()
    await expect(dialog.getByRole('alert')).toContainText('only allowed runner of these projects: shop')
  })

  test('the latest metrics show and the dialog draws the charts', async ({ page }) => {
    await page.goto('/en-US/runners')
    const metrics = page.getByTestId('runner-metrics')
    await expect(metrics).toHaveText(/CPU\s*12%\s*Memory\s*3 \/ 16 GB\s*Disk\s*40 \/ 200 GB/)
    await expect(metrics.getByRole('progressbar')).toHaveCount(3)
    await choose(page, 'Show details')
    await expect(page.getByTestId('runner-details')).toContainText('Uptime 3d')
    // The policy of the app forbids a <style> element, so the charts must not write one.
    const styles = await page.locator('style').count()
    await choose(page, 'Metrics')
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
    expect(await accessibilityFindings(page)).toEqual([])
    await page.keyboard.press('Escape')
    await expect(page.getByRole('button', { name: 'Actions for workstation' })).toBeFocused()
  })

  test('the details of a runner keep a program and its account apart', async ({ page }) => {
    await changeRunners(page, (runner) => {
      const codex = runner.capacity.find((item) => item.agent_type === 'codex')!
      const signIn = {
        ...codex.sign_in,
        state: 'signed_in' as const,
        kind: 'subscription' as const,
        ends_at: '2099-03-01T12:00:00Z',
      }
      runner.capacity = ['work', 'team'].map((account) => ({ ...codex, account, sign_in: signIn }))
    })
    await page.goto('/en-US/runners')
    await choose(page, 'Show details')
    const details = page.getByTestId('runner-details')
    await expect(details.getByRole('listitem').filter({ hasText: 'work' })).toContainText('Codex work')
    await expect(details.getByText('Sign-in ends').first()).toContainText(
      'Codex work: Sign-in ends 03/01/2099',
    )
  })

  test('the sign-in state shows per agent program and an API key is its own state', async ({ page }) => {
    await page.goto('/en-US/runners')
    // A sign-in that works and ends much later shows only in the details.
    await expect(page.getByTestId('runner-program-claude')).not.toContainText('Signed in')
    await expect(page.getByText('Sign-in ends 03/01/2027')).toBeHidden()
    await choose(page, 'Show details')
    await expect(page.getByTestId('sign-in-claude')).toHaveText('Signed in')
    await expect(page.getByTestId('runner-details')).toContainText('Claude Code: Sign-in ends 03/01/2027')
    await expect(page.getByTestId('sign-in-codex')).toHaveText('Not signed in')
    await expect(page.getByTestId('codex-sign-out')).toContainText('Sign in under')
    await expect(page.getByTestId('sign-in-antigravity')).toHaveText('Signed in with an API key')
    // Only the program that is signed out has something to do.
    await expect(page.getByRole('button', { name: 'Sign in', exact: true })).toHaveCount(1)
    await expect(page.getByRole('button', { name: 'Check again' })).toHaveCount(1)
    await expect(page.getByRole('button', { name: 'How to sign in' })).toHaveCount(0)
  })

  test('Codex signs in with a link and a one-time code that the dialog drops again', async ({ page }) => {
    await page.goto('/en-US/runners')
    await page.getByRole('button', { name: 'Sign in', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: 'Sign in to Codex on workstation' })
    const link = dialog.getByTestId('sign-in-link')
    await expect(link).toHaveAttribute('href', 'https://auth.openai.com/codex/device')
    await expect(link).toHaveAttribute('rel', 'noopener noreferrer')
    await expect(dialog.getByTestId('sign-in-code')).toHaveValue('WXYZ-12345')
    await expect(dialog.getByText('only valid for the login you just started here')).toBeVisible()
    await expect(dialog.getByTestId('sign-in-left')).toContainText('minutes')
    expect(await accessibilityFindings(page)).toEqual([])

    // Cancel ends the sign-in. Neither the page nor the state of the app keeps the code.
    await dialog.getByRole('button', { name: 'Cancel' }).click()
    await expect(dialog.getByText('The sign-in was canceled.')).toBeVisible()
    await dialog.getByRole('button', { name: 'Close' }).first().click()
    await expect(dialog).toHaveCount(0)
    expect(await page.content()).not.toContain('WXYZ-12345')
    expect(await appState(page)).not.toContain('WXYZ-12345')
  })

  test('closing the Codex dialog with Escape ends the sign-in', async ({ page }) => {
    await page.goto('/en-US/runners')
    await page.getByRole('button', { name: 'Sign in', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: 'Sign in to Codex on workstation' })
    await expect(dialog.getByTestId('sign-in-code')).toBeVisible()
    const canceled = page.waitForRequest(
      (request) => request.method() === 'DELETE' && /\/sign-ins\/[^/]+$/.test(request.url()),
    )
    await page.keyboard.press('Escape')
    await canceled
    await expect(dialog).toHaveCount(0)
    // The next sign-in starts: the first one does not block it.
    await page.getByRole('button', { name: 'Sign in', exact: true }).click()
    await expect(page.getByTestId('sign-in-code')).toBeVisible()
  })

  test.describe('a Codex sign-in that goes wrong', () => {
    // The requests fail on purpose, and the browser logs them. The events make the app read again.
    test.use({ allowStatuses: [404, 409, 422, 500], liveEvents: true })

    const signInStart = `${apiOrigin}/v1/runners/*/sign-ins`
    const signInOne = `${apiOrigin}/v1/runners/*/sign-ins/*`

    /** Answers a request with a problem of the server. */
    const fail = (route: Route, status: number, code: string) =>
      route.fulfill({
        status,
        contentType: 'application/problem+json',
        headers: {
          'access-control-allow-origin': process.env.E2E_APP_ORIGIN!,
          'access-control-allow-credentials': 'true',
        },
        body: JSON.stringify({ type: 'about:blank', title: code, status, code }),
      })

    /** A request that waits until `release` is called. */
    const hold = () => {
      let release = () => {}
      const held = new Promise<void>((resolve) => (release = resolve))
      return { held, release }
    }

    const openDialog = async (page: Page) => {
      await page.goto('/en-US/runners')
      await page.getByRole('button', { name: 'Sign in', exact: true }).click()
      return page.getByRole('dialog', { name: 'Sign in to Codex on workstation' })
    }

    const isDelete = (request: Request) =>
      request.method() === 'DELETE' && /\/sign-ins\/[^/]+$/.test(request.url())

    test('a stale sign-in dialog explains a missing program', async ({ page }) => {
      await page.route(signInStart, (route) => fail(route, 422, 'program_missing'))
      const dialog = await openDialog(page)
      await expect(dialog.getByRole('alert')).toContainText('Install Codex and reconnect the runner')
    })

    test('a refused start says why', async ({ page }) => {
      await page.route(signInStart, (route) =>
        route.fulfill({
          status: 409,
          contentType: 'application/problem+json',
          headers: {
            'access-control-allow-origin': process.env.E2E_APP_ORIGIN!,
            'access-control-allow-credentials': 'true',
          },
          body: JSON.stringify(problem(409, 'conflict', 'A sign-in of this account runs already').body),
        }),
      )
      const dialog = await openDialog(page)
      await expect(dialog.getByRole('alert')).toContainText('A sign-in of this account runs already')
    })

    test('a sign-in the server no longer knows says so and starts again', async ({ page }) => {
      await page.setViewportSize({ width: 360, height: 740 })
      let gone = true
      await page.route(signInOne, (route) =>
        gone && route.request().method() === 'GET' ? fail(route, 404, 'not_found') : route.continue(),
      )
      const dialog = await openDialog(page)
      await expect(dialog.getByRole('alert')).toContainText('This sign-in no longer exists.')
      await expect(dialog.getByText('Waiting for Codex')).toHaveCount(0)
      expect(await accessibilityFindings(page)).toEqual([])
      expect(await dialog.evaluate((element) => element.scrollWidth - element.clientWidth)).toBe(0)
      gone = false
      await dialog.getByRole('button', { name: 'Try again' }).click()
      await expect(dialog.getByTestId('sign-in-code')).toHaveValue('WXYZ-12345')
      await expect(dialog.getByRole('alert')).toHaveCount(0)
    })

    test('link and code go when the server forgets the sign-in', async ({ page, request }) => {
      const dialog = await openDialog(page)
      await expect(dialog.getByTestId('sign-in-code')).toBeVisible()
      await page.route(signInOne, (route) => fail(route, 404, 'not_found'))
      await request.post(`${apiOrigin}/__mock/emit/runner`)
      await expect(dialog.getByRole('alert')).toContainText('This sign-in no longer exists.')
      await expect(dialog.getByTestId('sign-in-code')).toHaveCount(0)
      await expect(dialog.getByTestId('sign-in-link')).toHaveCount(0)
    })

    test('a failed read is tried again without a second sign-in', async ({ page }) => {
      let broken = true
      await page.route(signInOne, (route) =>
        broken && route.request().method() === 'GET' ? fail(route, 500, 'internal') : route.continue(),
      )
      let starts = 0
      page.on('request', (request) => {
        if (request.method() === 'POST' && request.url().endsWith('/sign-ins')) starts += 1
      })
      const dialog = await openDialog(page)
      await expect(dialog.getByRole('alert')).toBeVisible()
      await expect(dialog.getByText('Waiting for Codex')).toHaveCount(0)
      broken = false
      await dialog.getByRole('button', { name: 'Try again' }).click()
      await expect(dialog.getByTestId('sign-in-code')).toHaveValue('WXYZ-12345')
      expect(starts).toBe(1)
    })

    test('a sign-in that starts after the dialog closed is canceled', async ({ page }) => {
      const { held, release } = hold()
      let id = ''
      await page.route(signInStart, async (route) => {
        const response = await route.fetch()
        id = (await response.json()).id
        await held
        await route.fulfill({ response })
      })
      const dialog = await openDialog(page)
      await expect.poll(() => id).not.toBe('')
      await page.keyboard.press('Escape')
      await expect(dialog).toHaveCount(0)
      const canceled = page.waitForRequest(isDelete)
      release()
      expect((await canceled).url()).toContain(`/sign-ins/${id}`)
    })

    test('a sign-in whose first read is still open is canceled with the dialog', async ({ page }) => {
      const { held, release } = hold()
      await page.route(signInOne, async (route) => {
        if (route.request().method() === 'GET') await held
        await route.continue()
      })
      let deletes = 0
      page.on('request', (request) => {
        if (isDelete(request)) deletes += 1
      })
      const read = page.waitForRequest((request) => /\/sign-ins\/[^/]+$/.test(request.url()))
      const dialog = await openDialog(page)
      await read
      const canceled = page.waitForResponse((response) => isDelete(response.request()))
      await page.keyboard.press('Escape')
      await canceled
      await expect(dialog).toHaveCount(0)
      release()
      expect(deletes).toBe(1)
    })
  })

  test('Claude Code and Antigravity show the command of the host', async ({ page }) => {
    await changeRunners(page, (runner) => {
      runner.capacity[0]!.sign_in = { ...runner.capacity[0]!.sign_in, state: 'signed_out', ends_at: null }
    })
    await page.goto('/en-US/runners')
    await page.getByRole('button', { name: 'How to sign in' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'Sign in to Claude Code on workstation' })
    await expect(dialog.getByTestId('sign-in-command')).toHaveText('claude auth login')
    await dialog.getByRole('button', { name: 'Check again' }).click()
    await expect(dialog).toHaveCount(0)
  })

  for (const [locale, button, title] of [
    ['en-US', 'How to sign in', 'Sign in to Claude Code on workstation'],
    ['de-DE', 'So meldest du dich an', 'Bei Claude Code auf workstation anmelden'],
  ] as const) {
    test(`the help for the sign-in names the program in its reason, ${locale}`, async ({ page }) => {
      await changeRunners(page, (runner) => {
        runner.capacity[0]!.sign_in = { ...runner.capacity[0]!.sign_in, state: 'signed_out', ends_at: null }
      })
      await page.goto(`/${locale}/runners`)
      await page.getByRole('button', { name: button }).first().click()
      const dialog = page.getByRole('dialog', { name: title })
      // Only the paragraph of the reason: the title of the dialog names the program too.
      await expect(dialog.getByRole('paragraph').filter({ hasText: 'windkraft' })).toContainText(
        'Claude Code',
      )
    })
  }

  test('a program without slots is hidden and a warning is a short hint', async ({ page }) => {
    const warning = 'warning: codex is version 0.180.0, windkraft was verified with 0.179.0'
    await changeRunners(page, (runner) => {
      const [claude] = runner.capacity
      runner.capacity.push({
        ...claude!,
        agent_type: 'opencode',
        slots: 0,
        account: null,
        sign_in: { ...claude!.sign_in, state: 'unknown', kind: null, ends_at: null },
      })
      runner.problems = [warning]
    })
    await page.goto('/en-US/runners')
    const programs = page.getByRole('list', { name: 'Agent programs' })
    await expect(programs.getByRole('listitem')).toHaveCount(3)
    await expect(programs).not.toContainText('OpenCode')
    const hints = page.getByRole('list', { name: 'Problems of the runner' })
    await expect(hints).toHaveText('Codex 0.180.0 is not the verified version 0.179.0')
    await expect(page.getByText(warning)).toBeHidden()
    await choose(page, 'Show details')
    await expect(page.getByText(warning)).toBeVisible()
  })

  test('the slots in use count the live runs', async ({ page }) => {
    await page.route(`${apiOrigin}/v1/sessions?*`, async (route) => {
      const response = await route.fetch()
      const body = await response.json()
      const [first] = body.items
      const live = { ...first, ended: false, agent_type: 'claude', runner_id: runnerId }
      live.runs = [{ ...first.runs.at(-1), state: 'running' }]
      // Two pages: the second one holds a run too.
      const cursor = new URL(route.request().url()).searchParams.get('cursor')
      await route.fulfill({
        response,
        json: { items: [live], next_cursor: cursor ? null : 'more' },
      })
    })
    await page.goto('/en-US/runners')
    await expect(page.getByTestId('runner-program-claude')).toContainText('2 of 2')
    await expect(page.getByTestId('runner-program-codex')).toContainText('0 of 1')
  })

  test('the slots in use show a dash when the runs cannot be read', async ({ page }) => {
    await page.route(`${apiOrigin}/v1/sessions?*`, async (route) => {
      const response = await route.fetch()
      await route.fulfill({
        response,
        status: 409,
        contentType: 'application/problem+json',
        body: JSON.stringify(problem(409, 'invalid_state', null).body),
      })
    })
    await page.goto('/en-US/runners')
    const claude = page.getByTestId('runner-program-claude')
    await expect(claude).toContainText('– of 2')
    await expect(claude.getByRole('progressbar')).toHaveCount(0)
  })

  for (const locale of ['en-US', 'de-DE']) {
    test(`many runners with long words do not scroll sideways at phone width, ${locale}`, async ({
      page,
    }) => {
      const long = 'x'.repeat(120)
      await page.route(`${apiOrigin}/v1/runners?*`, async (route) => {
        const response = await route.fetch()
        const body = await response.json()
        const [runner] = body.items
        runner.capacity[0].account = long
        body.items = Array.from({ length: 12 }, (_, i) => ({
          ...runner,
          id: `${runner.id.slice(0, -2)}${String(i + 40)}`,
          name: `${long}${i}`,
          version: long,
          problems: [`the required plugin ${long} is not loaded`, long],
        }))
        await route.fulfill({ response, json: body })
      })
      await page.setViewportSize({ width: 360, height: 740 })
      await page.goto(`/${locale}/runners`)
      await expect(page.getByText(`${long}11`)).toBeVisible()
      await chooseFromMenu(page.getByRole('listitem').first(), /^(Show details|Details zeigen)$/)
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
      // A card can hide an overflow from the page, so each one is measured too.
      const overflowing = await page
        .locator('[data-slot="card"]')
        .evaluateAll((cards) => cards.filter((card) => card.scrollWidth > card.clientWidth).length)
      expect(overflowing).toBe(0)
    })
  }

  test('the details tell how to start the runner', async ({ page }) => {
    await page.goto('/en-US/runners')
    await choose(page, 'Show details')
    await page.getByRole('button', { name: 'Start the runner' }).click()
    await expect(page.getByText(`runner run --server ${apiOrigin}`)).toBeVisible()
    await expect(page.getByRole('link', { name: 'Read the runner documentation' })).toHaveAttribute(
      'href',
      'https://github.com/ostendorf-cloud/windkraft/blob/main/docs/02.guides/3.run-a-runner.md',
    )
  })
})

test.describe('settings', () => {
  test('notifications about the orchestrator require an explicit choice', async ({ page }) => {
    await page.goto('/en-US/settings')
    const option = page.getByRole('switch', { name: 'Also notify me about what is with the orchestrator' })
    await expect(option).toBeEnabled()
    await expect(option).not.toBeChecked()
    await option.click()
    await expect(option).toBeChecked()
    await page.reload()
    await expect(option).toBeChecked()
  })

  test('with the orchestrator off there is no switch for what is with it', async ({ page, request }) => {
    await request.post(`${apiOrigin}/__mock/orchestrator-off`)
    for (const [locale, quiet, name] of [
      ['en-US', 'Quiet hours', 'Also notify me about what is with the orchestrator'],
      ['de-DE', 'Ruhezeiten', 'Mich auch über Einträge beim Orchestrator'],
    ] as const) {
      await page.goto(`/${locale}/settings`)
      await expect(page.getByRole('switch', { name: quiet })).toBeVisible()
      await expect(page.getByRole('switch', { name })).toHaveCount(0)
    }
  })

  test('quiet hours and "Away until" are saved, stay after a reload and can be ended', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 })
    await page.goto('/en-US/settings')
    const quiet = page.getByRole('switch', { name: 'Quiet hours' })
    await expect(quiet).not.toBeChecked()
    await quiet.click()
    await expect(page.getByLabel('From')).toHaveValue('22:00')
    await page.getByLabel('From').fill('21:30')
    await page.getByLabel('From').press('Enter')
    await expect(page.getByText('Quiet hours saved').first()).toBeVisible()

    const zone = await page.evaluate(() => Intl.DateTimeFormat().resolvedOptions().timeZone)
    await page.getByLabel('Away until').fill('2099-01-02T08:30')
    await page.getByLabel('Away until').press('Enter')
    await expect(page.getByText('You are away until')).toBeVisible()

    await page.reload()
    await expect(quiet).toBeChecked()
    await expect(page.getByLabel('From')).toHaveValue('21:30')
    await expect(page.getByLabel('To', { exact: true })).toHaveValue('07:00')
    await expect(page.getByText(`Time zone: ${zone}`)).toBeVisible()
    await expect(page.getByLabel('Away until')).toHaveValue('2099-01-02T08:30')
    const width = await page.evaluate(() => document.documentElement.scrollWidth)
    expect(width).toBeLessThanOrEqual(360)

    await page.getByRole('button', { name: 'End absence' }).click()
    await expect(page.getByText('You are away until')).toBeHidden()
    await quiet.click()
    await expect(page.getByLabel('From')).toBeHidden()
    await page.reload()
    await expect(quiet).not.toBeChecked()
    await expect(page.getByLabel('Away until')).toHaveValue('')
  })

  test('quiet hours turn on again after times that could not be saved', async ({ page }) => {
    await page.goto('/en-US/settings')
    const quiet = page.getByRole('switch', { name: 'Quiet hours' })
    await quiet.click()
    await page.getByLabel('From').fill('07:00')
    await page.getByLabel('From').press('Enter')
    await expect(page.getByText('Choose two different times.')).toBeVisible()
    await quiet.click()
    await expect(page.getByLabel('From')).toBeHidden()
    await quiet.click()
    await expect(quiet).toBeChecked()
    await expect(page.getByLabel('From')).toHaveValue('22:00')
    await expect(page.getByLabel('To', { exact: true })).toHaveValue('07:00')
  })

  test('typed quiet hours stay when another notification setting is saved', async ({ page }) => {
    await page.goto('/en-US/settings')
    await page.getByRole('switch', { name: 'Quiet hours' }).click()
    await page.getByLabel('From').fill('20:15')
    const withOrchestrator = page.getByRole('switch', {
      name: 'Also notify me about what is with the orchestrator',
    })
    const reread = page.waitForResponse(
      (r) => r.url().endsWith('/me/notifications') && r.request().method() === 'GET',
    )
    await withOrchestrator.click()
    await reread
    await expect(withOrchestrator).toBeChecked()
    await expect(page.getByLabel('From')).toHaveValue('20:15')
  })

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

  for (const [locale, address, save, copy, dismiss] of [
    ['en-US', 'Address', 'Save address', 'Copy secret', 'I have copied it'],
    ['de-DE', 'Adresse', 'Adresse speichern', 'Geheimnis kopieren', 'Ich habe es kopiert'],
  ] as const) {
    test(`the webhook secret and its buttons stay inside the card on a phone, ${locale}`, async ({
      page,
    }) => {
      await page.setViewportSize({ width: 390, height: 844 })
      await page.goto(`/${locale}/settings`)
      await page.getByLabel(address, { exact: true }).fill('https://example.com/hook')
      await page.getByRole('button', { name: save }).click()
      const secret = page.getByTestId('webhook-secret')
      const field = secret.getByRole('textbox')
      await expect(field).toHaveValue(/^mock_secret_/)
      const card = (await secret.boundingBox())!
      for (const control of [
        field,
        secret.getByRole('button', { name: copy }),
        secret.getByRole('button', { name: dismiss }),
      ]) {
        const box = (await control.boundingBox())!
        expect(box.x).toBeGreaterThanOrEqual(card.x)
        expect(box.x + box.width).toBeLessThanOrEqual(card.x + card.width)
      }
      // Without its own row the field shrinks to a few pixels.
      expect((await field.boundingBox())!.width).toBeGreaterThanOrEqual(200)
      expect(
        await page.evaluate(
          () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
        ),
      ).toBeLessThanOrEqual(0)
      await secret.getByRole('button', { name: dismiss }).click()
      await expect(secret).toBeHidden()
    })
  }

  test.describe('early quota recovery', () => {
    test.use({ liveEvents: true })
    test('an early quota reset clears the scheduler pause', async ({ page, request }) => {
      let recovered = false
      await page.route(/\/v1\/scheduler$/, async (route) => {
        const response = await route.fetch()
        const data = await response.json()
        await route.fulfill({
          response,
          json: {
            ...data,
            limit_pauses: recovered
              ? []
              : [{ account: 'personal', agent_type: 'claude', paused_until: '2099-01-01T00:00:00Z' }],
          },
        })
      })
      await page.goto('/en-US/settings?tab=work')
      const pause = page.getByText('personal paused claude until')
      await expect(pause).toBeVisible()
      recovered = true
      await request.post(`${apiOrigin}/__mock/emit/scheduler`)
      await expect(page.getByText('No account is paused at the moment.')).toBeVisible()
      await expect(pause).toHaveCount(0)
    })
  })

  test('the scheduler is paused after a question and resumed', async ({ page }) => {
    await page.goto('/en-US/settings?tab=work')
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

  test('has no setting for a skills repository', async ({ page }) => {
    await page.goto('/en-US/settings?tab=work')
    await expect(page.getByLabel('Ideas about Windkraft itself')).toBeVisible()
    await expect(page.getByLabel('Repository address')).toHaveCount(0)
    await expect(page.getByRole('heading', { name: 'Skills repository' })).toHaveCount(0)
  })

  test('the project for suggestions is chosen', async ({ page }) => {
    await page.goto('/en-US/settings?tab=work')
    const sent = await sentSettings(page, () =>
      page
        .getByLabel('Ideas about Windkraft itself')
        .selectOption({ label: 'shop-api' })
        .then(() => {}),
    )
    expect(sent).toEqual(['suggestion_projects'])
    await expect(page.getByText('Settings saved')).toBeVisible()
    await page.reload()
    await expect(page.getByLabel('Ideas about Windkraft itself')).toHaveValue(/0192f0a0/)
    await expect(page.getByLabel('Ideas about skills')).toHaveValue('')
  })

  test('an unreadable command limit blocks sibling settings writes', async ({ page }) => {
    let chars: number | null = 8000
    const writes: unknown[] = []
    await page.route(apiOrigin + '/v1/settings', async (route) => {
      const r = route.request()
      const response = await route.fetch()
      if (r.method() === 'PUT') {
        chars = r.postDataJSON().command_output_chars
        writes.push(chars)
      }
      await route.fulfill({ response, json: { ...(await response.json()), command_output_chars: chars } })
    })
    await page.goto('/en-US/settings?tab=work')
    const limit = page.getByLabel('Characters per command output')
    await expect(limit).toHaveValue('8000')
    await limit.selectText()
    await limit.pressSequentially('1e')
    await limit.press('Tab')
    await page.getByLabel('Runs').fill('12')
    await page.getByLabel('Runs').blur()
    await expect(limit).toHaveAccessibleDescription(/The format is not valid/)
    await page.reload()
    await expect(limit).toHaveValue('8000')
    expect(writes).toEqual([])
    await limit.selectText()
    await limit.pressSequentially('1e')
    await limit.fill('0')
    await limit.press('Enter')
    await expect(limit).toHaveAttribute('aria-invalid', 'false')
    await expect.poll(() => writes).toEqual([0])
    await page.reload()
    await expect(limit).toHaveValue('0')
    await limit.clear()
    await limit.press('Tab')
    await expect.poll(() => writes).toEqual([0, null])
    await page.reload()
    await expect(limit).toHaveValue('')
    await limit.fill('8000')
    await limit.press('Tab')
    await expect.poll(() => writes).toEqual([0, null, 8000])
    await page.reload()
    await expect(limit).toHaveValue('8000')
    await limit.selectText()
    await limit.pressSequentially('1e')
    await limit.press('Tab')
    await expect(limit).toHaveAttribute('aria-invalid', 'true')
    // The typed text stays in the field, so that it can be corrected or cleared.
    expect(await limit.evaluate((input: HTMLInputElement) => input.validity.badInput)).toBe(true)
    await limit.press('ControlOrMeta+a')
    await limit.press('Delete')
    await limit.press('Tab')
    await expect.poll(() => writes).toEqual([0, null, 8000, null])
    await page.reload()
    await expect(limit).toHaveValue('')
    expect(writes).toHaveLength(4)
  })

  test('the default limits of a task are saved and kept after a reload', async ({ page }) => {
    await page.goto('/en-US/settings?tab=work')
    await page.getByLabel('Weighted tokens per task').fill('8000000')
    await page.getByLabel('Runs').fill('12')
    await page.getByLabel('Run time (minutes)').fill('90')
    await page.getByLabel('Cost (USD)').fill('0')
    await page.getByLabel('Cost (USD)').blur()
    await expect(page.getByText('Enter an amount above zero.')).toBeVisible()
    await page.getByLabel('Cost (USD)').fill('5,5')
    const sent = await sentSettings(page, () => page.getByLabel('Cost (USD)').blur())
    expect(sent).toEqual(['task_limits'])
    await expect(page.getByText('Limits saved').last()).toBeVisible()
    await page.reload()
    await expect(page.getByLabel('Weighted tokens per task')).toHaveValue('8000000')
    await expect(page.getByLabel('Runs')).toHaveValue('12')
    await expect(page.getByLabel('Run time (minutes)')).toHaveValue('90')
    await expect(page.getByLabel('Cost (USD)')).toHaveValue('5.5')
  })

  test('a budget has a daily and a monthly amount, and needs one of them', async ({ page }) => {
    await page.goto('/en-US/settings?tab=usage')
    await page.getByRole('button', { name: 'Add a budget' }).click()
    await page.getByLabel('Account', { exact: true }).fill('team-api')
    await page.keyboard.press('Tab')
    await expect(page.getByText('Enter a daily or a monthly amount.')).toBeVisible()
    await page.getByLabel('Daily budget (USD)').fill('2,5')
    await page.keyboard.press('Tab')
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

    await page.goto('/en-US/settings?tab=work')
    await page.getByLabel('Ideas about prompts').selectOption({ label: 'docs' })
    await expect(page.getByText('Settings saved')).toBeVisible()

    await page.goto('/en-US/projects')
    const row = page.getByRole('listitem').filter({ hasText: 'docs' })
    await chooseFromMenu(row, 'Archive')
    await page.getByRole('alertdialog').getByRole('button', { name: 'Archive project' }).click()
    await expect(page.getByText('Project archived')).toBeVisible()

    await page.goto('/en-US/settings?tab=work')
    // On a busy host the app can need more than 5 s to start and read the settings.
    await expect(page.getByLabel('Ideas about prompts')).toBeVisible({ timeout: 15000 })
    await expect(page.getByLabel('Ideas about prompts')).toHaveValue(/0192f0a0/)
    await expect(page.getByLabel('Ideas about prompts').locator('option:checked')).toHaveText(
      'docs (archived)',
    )
  })

  test('the run of a step gets a fallback, and a model with a space is refused', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 })
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await expect(page.getByTestId('step-run').first()).toContainText('sonnet')
    await page.getByRole('button', { name: 'Change what runs Plan' }).click()
    const dialog = page.getByRole('dialog', { name: 'What runs Plan' })
    await dialog.getByRole('button', { name: 'Add a choice' }).click()
    await dialog.getByLabel('Model').nth(1).fill('gpt 5')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog.getByText('The format is not valid.')).toBeVisible()

    await dialog.getByLabel('Provider').nth(1).selectOption({ label: 'Codex' })
    await dialog.getByLabel('Model').nth(1).fill('gpt-5.5')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Saved', { exact: true })).toBeVisible()
    await expect(page.getByTestId('step-run').first()).toContainText('then')
    await expect(page.getByTestId('step-run').first()).toContainText('gpt-5.5')
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)
  })

  test('a choice gets a thinking level, and OpenCode has none', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 })
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await page.getByRole('button', { name: 'Change what runs Plan' }).click()
    const dialog = page.getByRole('dialog', { name: 'What runs Plan' })
    const thinking = dialog.getByLabel('Thinking')
    await expect(thinking).toHaveValue('')
    await expect(thinking.locator('option').first()).toHaveText('Default')
    await thinking.selectOption({ label: 'High' })
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Saved', { exact: true })).toBeVisible()
    await expect(page.getByTestId('step-thinking').first()).toHaveText('High thinking')

    await page.getByRole('button', { name: 'Change what runs Plan' }).click()
    await expect(dialog.getByLabel('Thinking')).toHaveValue('high')
    await dialog.getByLabel('Provider').selectOption({ label: 'OpenCode' })
    await expect(dialog.getByLabel('Thinking')).toHaveCount(0)
    await dialog.getByRole('button', { name: 'Save' }).click()
    // The message of the first save can still be on the page. The dialog closes only after a
    // successful save.
    await expect(dialog).toBeHidden()
    await expect(page.getByTestId('step-thinking')).toHaveCount(0)
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)
  })

  test('a step without a run says that it takes the default, in German too', async ({ page }) => {
    await page.goto(`/de-DE/workflows/${defaultWorkflow}`)
    await page.getByRole('button', { name: 'Ändern, was läuft Plan' }).click()
    const dialog = page.getByRole('dialog', { name: 'Was Plan ausführt' })
    await dialog.getByRole('switch', { name: 'Standard der Installation verwenden' }).click()
    await dialog.getByRole('button', { name: 'Speichern' }).click()
    await expect(page.getByText('Gespeichert', { exact: true })).toBeVisible()
    await expect(page.getByTestId('step-run').first()).toHaveText(/Beliebiger angemeldeter Anbieter/)
  })

  test('the default of the installation is set on the Providers page', async ({ page }) => {
    await page.goto('/en-US/providers')
    const card = page.getByTestId('default-run')
    await expect(card.getByRole('switch', { name: 'No default' })).toBeChecked()
    await card.getByRole('switch', { name: 'No default' }).click()
    await card.getByLabel('Provider').selectOption({ label: 'Codex' })
    await card.getByLabel('Model').fill('gpt-5.5')
    const sent = await sentSettings(page, () =>
      card.getByRole('button', { name: 'Save the default' }).click(),
    )
    expect(sent).toEqual(['default_run'])
    await expect(page.getByText('Default saved')).toBeVisible()

    await page.reload()
    await expect(page.getByTestId('default-run').getByLabel('Model')).toHaveValue('gpt-5.5')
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
    ['workflow', `/en-US/workflows/${defaultWorkflow}`],
    ['runners', '/en-US/runners'],
    ['settings', '/en-US/settings?tab=work'],
    ['providers', '/en-US/providers'],
  ] as const

  for (const scheme of ['light', 'dark'] as const) {
    for (const [name, path] of views) {
      test(`${name} has no finding in ${scheme} mode`, async ({ page }) => {
        await page.emulateMedia({ colorScheme: scheme })
        await page.goto(path)
        await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
        if (name === 'workflow') await expect(page.getByRole('region', { name: 'Flow' })).toBeVisible()
        if (name === 'settings') await expect(page.getByText('1 of 2 running')).toBeVisible()
        if (name === 'runners') await expect(page.getByText('workstation')).toBeVisible()
        // axe skips a disabled button, so its contrast counts only once the settings are there.
        if (name === 'providers')
          await expect(page.getByRole('button', { name: 'Save the default' })).toBeEnabled()
        if (name === 'settings') await expect(page.locator('#opinions form button').last()).toBeEnabled()
        expect(await accessibilityFindings(page)).toEqual([])
      })
    }
  }

  test('a button that is still fading in has no finding', async ({ page }) => {
    await page.emulateMedia({ colorScheme: 'dark' })
    let release = () => {}
    const held = new Promise<void>((resolve) => (release = resolve))
    // The button fades out while the save runs and fades back in with the answer.
    await page.route('**/v1/settings', async (route) => {
      if (route.request().method() === 'PUT') await held
      await route.continue()
    })
    await page.goto('/en-US/providers')
    const save = page.getByRole('button', { name: 'Save the default' })
    await save.click()
    await expect(save).toBeDisabled()
    // Ends the fade out first: a button still at its first frame has nothing to fade back from.
    await save.evaluate((button) => button.getAnimations().forEach((transition) => transition.finish()))
    // Stops the fade at its first frame, the state axe met in CI.
    const fade = await save.evaluateHandle((button) => ({
      paused: new Promise<number>((resolve) => {
        new MutationObserver((_, observer) => {
          observer.disconnect()
          const transitions = button.getAnimations()
          for (const transition of transitions) {
            transition.pause()
            transition.currentTime = 0
          }
          resolve(transitions.length)
        }).observe(button, { attributeFilter: ['aria-disabled'] })
      }),
    }))
    release()
    expect(await fade.evaluate(({ paused }) => paused)).toBeGreaterThan(0)
    expect(await accessibilityFindings(page)).toEqual([])
  })

  for (const scheme of ['light', 'dark'] as const) {
    test(`the menu and the details of a runner have no finding in ${scheme} mode`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme })
      await changeRunners(page, (runner) => {
        runner.problems = ['warning: something new', 'something broke']
      })
      await page.goto('/en-US/runners')
      await choose(page, 'Show details')
      await expect(page.getByTestId('runner-details')).toBeVisible()
      // The menu fades out: until it is gone, it stands outside the landmarks.
      await expect(page.locator('[data-reka-popper-content-wrapper]')).toHaveCount(0)
      expect(await accessibilityFindings(page)).toEqual([])
      await page.getByRole('button', { name: 'Actions for workstation' }).click()
      await expect(page.getByRole('menu')).toBeVisible()
      // The open menu hides the rest of the page from assistive technology: only the menu is read.
      expect(await accessibilityFindings(page, '[role="menu"]')).toEqual([])
    })
  }

  test('the dialogs have no finding', async ({ page }) => {
    await page.goto('/en-US/projects')
    await page.getByRole('button', { name: 'New project' }).first().click()
    await expect(page.getByRole('dialog', { name: 'New project' })).toBeVisible()
    expect(await accessibilityFindings(page)).toEqual([])
  })
})

test.describe('hosts', () => {
  /** The bodies of the operations the page starts. */
  function started(page: Page): unknown[] {
    const bodies: unknown[] = []
    page.on('request', (request) => {
      if (request.method() === 'POST' && request.url().endsWith('/operations'))
        bodies.push(request.postDataJSON())
    })
    return bodies
  }

  test('a host is added with a command', async ({ page }) => {
    await page.goto('/en-US/runners?tab=hosts')
    await page.getByRole('button', { name: 'Add host' }).first().click()
    const form = page.getByRole('dialog', { name: 'Add host' })
    // A host is only a name.
    await expect(form.getByRole('textbox')).toHaveCount(1)
    await expect(form.getByRole('combobox')).toHaveCount(0)
    await form.getByLabel('Name').fill('pc-at-home')
    await form.getByRole('button', { name: 'Add host' }).click()
    const dialog = page.getByRole('dialog', { name: 'Command for pc-at-home' })
    await expect(dialog.getByTestId('host-command')).toContainText('sudo sh -s -- --token wke_')
    await expect(dialog.getByRole('button', { name: 'Copy command' })).toBeVisible()
    await expect(dialog.getByTestId('host-command-state')).toHaveText('Waiting for the machine')
    await dialog.getByRole('button', { name: 'Done' }).click()
    const card = page.getByTestId('host-pc-at-home')
    await expect(card.getByTestId('host-summary')).toHaveText('Waits for the machine')
    await expect(card.getByRole('button', { name: 'Set up' })).toBeDisabled()
    await card.getByRole('button', { name: 'Actions for pc-at-home' }).click()
    await expect(page.getByRole('menuitem', { name: 'Run check' })).toBeDisabled()
    await expect(page.getByRole('menuitem', { name: 'New command' })).toBeEnabled()
    await page.getByRole('menuitem', { name: 'Remove', exact: true }).click()
    await expect(page.getByRole('alertdialog')).toContainText('host-service uninstall')
  })

  test('the states of a host, and no button for a move or a host key', async ({ page }) => {
    const host = {
      login_state: 'none',
      created_at: '2026-12-20T10:00:00Z',
      updated_at: '2026-12-20T10:00:00Z',
    }
    const items = [
      {
        ...host,
        id: '0192f0a0-0000-7000-8000-000000000001',
        name: `pc-${'long'.repeat(14)}`,
        connected: true,
      },
      {
        ...host,
        id: '0192f0a0-0000-7000-8000-000000000002',
        name: 'gone',
        connected: false,
        last_seen_at: '2026-12-20T10:00:00Z',
      },
    ]
    await page.route(/\/v1\/hosts(\?|$)/, (route) => route.fulfill({ json: { items } }))
    await page.setViewportSize({ width: 375, height: 800 })
    await page.goto('/en-US/runners?tab=hosts')
    const connected = page.getByTestId(`host-${items[0]!.name}`)
    await expect(connected.getByTestId('host-summary')).toHaveText('Connected')
    await expect(connected.getByRole('button', { name: /Move|host key/ })).toHaveCount(0)
    await connected.getByRole('button', { name: /^Actions for / }).click()
    await expect(page.getByRole('menuitem', { name: 'Run check' })).toBeEnabled()
    await expect(page.getByRole('menuitem', { name: /Move|host key/ })).toHaveCount(0)
    await page.keyboard.press('Escape')
    await expect(page.getByTestId('host-gone').getByTestId('host-summary')).toContainText(
      'Not connected since',
    )
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)
  })

  test('a smoke run keeps the lines of its message apart at phone width', async ({ page }) => {
    const inventory = [
      'warning: codex account work: /home/runner/.windkraft-accounts/codex/work/plugins is a private plugin folder.',
      'codex account work requires skills@local. The plugin is missing or disabled.',
    ]
    const lines = [
      'warning: smoke run of codex failed: the agent wrote no result file',
      `  ${'x'.repeat(80)}`,
      'The service keeps running.',
    ]
    const host = {
      id: '0192f0a0-0000-7000-8000-000000000005',
      name: 'smoked',
      login_state: 'none',
      connected: true,
      created_at: '2026-12-20T10:00:00Z',
      updated_at: '2026-12-20T10:00:00Z',
      last_operation: {
        id: '0192f0a0-0000-7000-8000-000000000006',
        host_id: '0192f0a0-0000-7000-8000-000000000005',
        kind: 'update',
        state: 'running',
        steps: [
          { key: 'runner-check', state: 'failed', message: inventory.join('\n') },
          { key: 'smoke-run', state: 'succeeded', message: lines.join('\n') },
        ],
        started_at: '2026-12-20T10:00:00Z',
      },
    }
    await page.route(/\/v1\/hosts(\?|$)/, (route) => route.fulfill({ json: { items: [host] } }))
    for (const locale of ['de-DE', 'en-US']) {
      for (const colorScheme of ['dark', 'light'] as const) {
        await page.emulateMedia({ colorScheme })
        for (const width of [1440, 375]) {
          await page.setViewportSize({ width, height: 800 })
          await page.goto(`/${locale}/runners?tab=hosts`)
          const message = page.getByTestId('host-step-runner-check').getByText('skills@local')
          await expect(message).toBeVisible()
          expect((await message.innerText()).split('\n')).toEqual(inventory)
          expect(await message.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(0)
        }
      }
    }
    const step = page.getByTestId('host-step-smoke-run')
    await expect(step).toContainText('Try each agent program')
    // innerText holds the line breaks the browser draws.
    const shown = await step.getByText('The service keeps running.').innerText()
    expect(shown.split('\n').map((line) => line.trim())).toEqual(lines.map((line) => line.trim()))
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)
  })

  test('a host is renamed and removed', async ({ page }) => {
    await page.goto('/en-US/runners?tab=hosts')
    await chooseFromMenu(page.getByTestId('host-vm-new'), 'Rename')
    const dialog = page.getByRole('dialog', { name: 'Rename host' })
    await dialog.getByLabel('Name').fill('build-box')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Host saved')).toBeVisible()
    const card = page.getByTestId('host-build-box')
    await chooseFromMenu(card, 'Remove')
    await page
      .getByRole('alertdialog', { name: 'Remove build-box?' })
      .getByRole('button', { name: 'Remove host' })
      .click()
    await expect(page.getByText('Host removed')).toBeVisible()
    await expect(card).toHaveCount(0)
  })

  for (const scheme of ['light', 'dark'] as const) {
    test(`the command in German at phone width, ${scheme}, is accessible and wraps`, async ({ page }) => {
      await page.emulateMedia({ colorScheme: scheme })
      await page.setViewportSize({ width: 375, height: 800 })
      await page.goto('/de-DE/runners?tab=hosts')
      await chooseFromMenu(page.getByTestId('host-vm-new'), 'Neuer Befehl')
      const dialog = page.getByRole('dialog', { name: 'Befehl für vm-new' })
      await expect(dialog.getByTestId('host-command')).toContainText('wke_')
      const overflow = await dialog
        .getByTestId('host-command')
        .evaluate((element) => element.scrollWidth - element.clientWidth)
      expect(overflow).toBeLessThanOrEqual(0)
      expect(await accessibilityFindings(page, '[role="dialog"]')).toEqual([])
    })
  }

  test('Set up opens the form of a connected host', async ({ page }) => {
    const bodies = started(page)
    await page.goto('/en-US/runners?tab=hosts')
    await page.getByTestId('host-vm-new').getByRole('button', { name: 'Set up' }).click()

    const dialog = page.getByRole('dialog', { name: 'Set up vm-new as a runner' })
    for (const name of ['Claude Code', 'Codex', 'Antigravity'])
      await expect(dialog.getByRole('checkbox', { name })).not.toBeChecked()
    for (const gone of ['Runner name', 'Allowed repositories', 'Plugins', 'Environment of mise'])
      await expect(dialog.getByLabel(gone)).toHaveCount(0)
    await dialog.getByRole('checkbox', { name: 'Codex' }).check()
    await dialog.getByLabel('Slots for Codex').fill('3')
    await dialog.getByRole('button', { name: 'Start setup' }).click()
    await expect(dialog).toBeHidden()
    expect(bodies[0]).toEqual({
      kind: 'setup',
      setup: { agents: { claude: false, codex: true, antigravity: false }, codex_slots: 3 },
    })
  })

  test('a repeat selects the programs of the runner and asks no slots for them', async ({ page }) => {
    const bodies = started(page)
    await page.goto('/en-US/runners?tab=hosts')
    await page.getByTestId('host-vm-managed').getByRole('button', { name: 'Set up' }).click()
    const dialog = page.getByRole('dialog', { name: 'Set up vm-managed as a runner' })
    await expect(dialog.getByRole('checkbox', { name: 'Claude Code' })).toBeChecked()
    await expect(dialog.getByRole('checkbox', { name: 'Codex' })).toBeChecked()
    await expect(dialog.getByRole('checkbox', { name: 'Antigravity' })).toBeChecked()
    await expect(dialog.getByLabel(/^Slots for/)).toHaveCount(0)
    await dialog.getByRole('checkbox', { name: 'Codex' }).uncheck()
    await dialog.getByRole('button', { name: 'Start setup' }).click()
    await expect(dialog).toBeHidden()
    expect(bodies).toEqual([
      { kind: 'setup', setup: { agents: { claude: true, codex: false, antigravity: true } } },
    ])
  })

  test('the setup names the stored login, and warns when a value is missing', async ({ page }) => {
    await page.goto('/en-US/runners?tab=hosts')
    await page.getByTestId('host-vm-managed').getByRole('button', { name: 'Set up' }).click()
    const dialog = page.getByRole('dialog', { name: 'Set up vm-managed as a runner' })
    await expect(dialog.getByTestId('setup-logins-notice')).toHaveText('No login is stored.')
    await expect(dialog.getByTestId('setup-login-missing').getByRole('link')).toHaveAttribute(
      'href',
      '/en-US/settings?tab=connections#runner-login',
    )
    await expect(dialog.getByLabel('GitHub token')).toHaveCount(0)
    await expect(dialog.getByRole('button', { name: 'Start setup' })).toBeEnabled()
  })

  for (const scheme of ['light', 'dark'] as const) {
    test(`the setup form in German at phone width, ${scheme}, is accessible and does not scroll sideways`, async ({
      page,
    }) => {
      await page.emulateMedia({ colorScheme: scheme })
      await page.setViewportSize({ width: 375, height: 800 })
      await page.goto('/de-DE/runners?tab=hosts')
      const card = page.getByTestId('host-vm-new')
      await card.getByRole('button', { name: 'Einrichten' }).click()
      const dialog = page.getByRole('dialog', { name: 'vm-new als Runner einrichten' })
      await dialog.getByRole('checkbox', { name: 'Codex' }).check()
      await expect(dialog.getByLabel('Slots für Codex')).toBeVisible()
      const overflow = await page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
      )
      expect(overflow).toBeLessThanOrEqual(0)
      expect(await accessibilityFindings(page, '[role="dialog"]')).toEqual([])
    })
  }
})

test.describe('the stored GitHub login', () => {
  const plugin = `acme/skills ${'a'.repeat(80)}@skills`

  async function store(page: Page) {
    await page.goto('/en-US/settings?tab=connections')
    const card = page.getByTestId('runner-login')
    await card.getByRole('button', { name: 'Change' }).click()
    const dialog = page.getByRole('dialog', { name: 'Change the GitHub login' })
    await dialog.getByLabel('Git name').fill('Build Bot')
    await dialog.getByLabel('GitHub token').fill('token-of-the-test')
    await dialog.getByLabel('Signing key').selectOption('generate')
    await dialog.getByLabel('Plugins').fill(plugin)
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog).toBeHidden()
    return card
  }

  test('it is stored, shows no secret, is cleared and deleted', async ({ page }) => {
    const card = await store(page)
    await expect(card.getByTestId('login-git_name')).toContainText('Build Bot')
    await expect(card.getByTestId('login-gh_token')).toContainText('Stored. It is never shown again.')
    await expect(card.getByTestId('login-signing_key')).toContainText('ssh-ed25519 AAAAstored')
    await expect(page.locator('body')).not.toContainText('token-of-the-test')

    // The form opens without the token.
    await card.getByRole('button', { name: 'Change' }).click()
    const dialog = page.getByRole('dialog', { name: 'Change the GitHub login' })
    await expect(dialog.getByLabel('GitHub token')).toHaveValue('')
    await dialog.getByRole('button', { name: 'Cancel' }).click()

    await card.getByRole('button', { name: 'Clear GitHub token' }).click()
    const clear = page.getByRole('alertdialog', { name: 'Clear GitHub token?' })
    await expect(clear).toContainText('No host has a login from Windkraft yet.')
    await clear.getByRole('button', { name: 'Clear' }).click()
    await expect(card.getByTestId('login-gh_token')).toContainText('Not stored')

    await card.getByRole('button', { name: 'Delete login' }).click()
    await page
      .getByRole('alertdialog', { name: 'Delete the stored login?' })
      .getByRole('button', { name: 'Delete login' })
      .click()
    await expect(card.getByTestId('login-git_name')).toContainText('Not stored')
  })

  test.describe('with a failing list of hosts', () => {
    test.use({ allowStatuses: [404, 409, 422, 500] })

    test('a dialog names no hosts until it has read all of them', async ({ page }) => {
      const card = await store(page)
      let fail = true
      let release = () => {}
      const secondPage = new Promise<void>((resolve) => (release = resolve))
      await page.route(/\/v1\/hosts(\?|$)/, async (route) => {
        if (fail) return route.fulfill({ status: 500, json: { code: 'internal' } })
        const next = new URL(route.request().url()).searchParams.has('cursor')
        if (next) await secondPage
        const name = next ? 'host-two' : 'host-one'
        await route.fulfill({
          json: {
            items: [{ id: name, name, login_state: 'current' }],
            next_cursor: next ? null : 'more',
          },
        })
      })
      await page.reload()

      await card.getByRole('button', { name: 'Clear GitHub token' }).click()
      const clear = page.getByRole('alertdialog', { name: 'Clear GitHub token?' })
      await expect(clear).toContainText('The hosts could not be read')
      await expect(clear.getByRole('button', { name: 'Clear' })).toBeDisabled()
      await clear.getByRole('button', { name: 'Cancel' }).click()

      await card.getByRole('button', { name: 'Delete login' }).click()
      const remove = page.getByRole('alertdialog', { name: 'Delete the stored login?' })
      await expect(remove.getByRole('button', { name: 'Delete login' })).toBeDisabled()
      await remove.getByRole('button', { name: 'Cancel' }).click()

      // Opening again reads again. The second page is still missing.
      fail = false
      await card.getByRole('button', { name: 'Change' }).click()
      const change = page.getByRole('dialog', { name: 'Change the GitHub login' })
      await expect(change).toContainText('The hosts are still being read')
      await expect(change.getByRole('button', { name: 'Save' })).toBeDisabled()
      release()
      await expect(change.getByTestId('login-affected-hosts')).toContainText('host-one, host-two')
      await expect(change.getByRole('button', { name: 'Save' })).toBeEnabled()
    })
  })

  for (const scheme of ['light', 'dark'] as const) {
    test(`the card in German at phone width, ${scheme}, is accessible and keeps long text inside`, async ({
      page,
    }) => {
      await store(page)
      await page.emulateMedia({ colorScheme: scheme })
      await page.setViewportSize({ width: 375, height: 800 })
      await page.goto('/de-DE/settings?tab=connections')
      const card = page.getByTestId('runner-login')
      await expect(card).toBeVisible()
      const overflow = await page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
      )
      expect(overflow).toBeLessThanOrEqual(0)
      expect(await accessibilityFindings(page, '[data-testid="runner-login"]')).toEqual([])
    })
  }
})
