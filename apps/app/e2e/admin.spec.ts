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
  test('a workflow is read-only and shows the skills, the result and the instruction of an agent step', async ({
    page,
  }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    await expect(page.getByRole('heading', { name: 'Default', level: 1 })).toBeVisible()
    await expect(page.getByText('The steps of a workflow come from a YAML file.')).toBeVisible()
    await expect(page.getByLabel('Name', { exact: true })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Save workflow' })).toHaveCount(0)

    const flow = page.getByRole('region', { name: 'Flow' })
    await expect(flow).toContainText('windkraft-plan')
    await expect(flow).toContainText('Work: the agent may add tasks and suggestions')
    await expect(flow).toContainText('Plan it.')
    await expect(flow).toContainText('jumps back')
  })

  test('the list has no button to create or import a workflow', async ({ page }) => {
    await page.goto('/en-US/workflows')
    await expect(page.getByRole('link', { name: /Default/ })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Import' })).toHaveCount(0)
    await expect(page.getByRole('link', { name: 'New workflow' })).toHaveCount(0)
  })

  test('a workflow is exported as YAML', async ({ page }) => {
    await page.goto(`/en-US/workflows/${defaultWorkflow}`)
    const download = page.waitForEvent('download')
    await page.getByRole('button', { name: 'Export as YAML' }).click()
    expect((await download).suggestedFilename()).toBe('default.yaml')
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

  test('the sign-in state shows per agent program and an API key is its own state', async ({ page }) => {
    await page.goto('/en-US/runners')
    await expect(page.getByTestId('sign-in-claude')).toHaveText('Signed in')
    await expect(page.getByText('Sign-in ends 03/01/2027')).toBeVisible()
    await expect(page.getByTestId('sign-in-codex')).toHaveText('Not signed in')
    await expect(page.getByTestId('sign-in-antigravity')).toHaveText('Signed in with an API key')
    // Only Codex signs in from the app: the others show the command of the host.
    await expect(page.getByRole('button', { name: 'Sign in', exact: true })).toHaveCount(1)
    await expect(page.getByRole('button', { name: 'How to sign in' })).toHaveCount(2)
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
    await page.waitForTimeout(500)
    const result = await new AxeBuilder({ page }).analyze()
    expect(
      result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`),
    ).toEqual([])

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

  test('Claude Code and Antigravity show the command of the host', async ({ page }) => {
    await page.goto('/en-US/runners')
    await page.getByRole('button', { name: 'How to sign in' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'Sign in to Claude Code on workstation' })
    await expect(dialog.getByTestId('sign-in-command')).toHaveText('claude auth login')
    await dialog.getByRole('button', { name: 'Check again' }).click()
    await expect(dialog).toHaveCount(0)
  })

  test('the box tells how to start the runner', async ({ page }) => {
    await page.goto('/en-US/runners')
    await expect(page.getByText(`runner run --server ${apiOrigin}`)).toBeVisible()
    await expect(page.getByRole('link', { name: 'Read the runner documentation' })).toHaveAttribute(
      'href',
      'https://github.com/ostendorf-cloud/windkraft/blob/main/docs/02.guides/3.run-a-runner.md',
    )
  })
})

test.describe('settings', () => {
  test('operator notifications require an explicit choice', async ({ page }) => {
    await page.goto('/en-US/settings')
    const option = page.getByRole('switch', { name: 'Also notify me about operator tasks' })
    await expect(option).toBeEnabled()
    await expect(option).not.toBeChecked()
    await option.click()
    await expect(option).toBeChecked()
    await page.reload()
    await expect(option).toBeChecked()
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

  test('a new provider account serves public projects and an OpenAI subscription shows the warning', async ({
    page,
  }) => {
    await page.goto('/en-US/settings')
    await page.getByRole('button', { name: 'Add account' }).click()
    const account = page.getByTestId('provider-')
    await expect(account.getByLabel('Serves public projects')).toBeChecked()
    await expect(page.getByTestId('provider-public-warning')).toHaveCount(0)
    await account.getByLabel('Family').selectOption('openai')
    await account.getByLabel('Billing').selectOption('subscription')
    const warning = page.getByTestId('provider-public-warning')
    await expect(warning).toBeVisible()
    await expect(warning.getByRole('link', { name: 'Source: OpenAI' })).toHaveAttribute(
      'href',
      'https://learn.chatgpt.com/docs/auth/ci-cd-auth',
    )
    await account.getByLabel('Billing').selectOption('api')
    await expect(warning).toHaveCount(0)
  })

  test('a provider account with a reserve above 90 is refused', async ({ page }) => {
    await page.goto('/en-US/settings')
    const account = page.getByTestId('provider-personal')
    await account.getByLabel('Reserve in percent').fill('95')
    await page.getByRole('button', { name: 'Save accounts' }).click()
    await expect(account).toContainText('Enter a whole number from 0 to 90.')
  })

  test('the skills repository is set and its errors show next to the fields', async ({ page }) => {
    await page.goto('/en-US/settings')
    const address = page.getByLabel('Repository address')
    const version = page.getByLabel('Version')
    await address.fill('https://github.com/example/skills')
    await page.getByRole('button', { name: 'Save repository' }).click()
    await expect(page.getByText('Set both the address and the version, or leave both empty.')).toBeVisible()

    await version.fill('main')
    await page.getByRole('button', { name: 'Save repository' }).click()
    await expect(page.getByText('Use a tag or the full commit ID.')).toBeVisible()

    await version.fill('v1.2.0')
    await page.getByRole('button', { name: 'Save repository' }).click()
    await expect(page.getByText('Skills repository saved')).toBeVisible()
    await page.reload()
    await expect(page.getByLabel('Repository address')).toHaveValue('https://github.com/example/skills')
    await expect(page.getByLabel('Version')).toHaveValue('v1.2.0')

    // The suggestions form keeps the repository when it saves.
    await page.getByLabel('Ideas about windkraft itself').selectOption({ label: 'shop-api' })
    await page.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(page.getByText('Settings saved')).toBeVisible()
    await page.reload()
    await expect(page.getByLabel('Version')).toHaveValue('v1.2.0')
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
    ['workflow', `/en-US/workflows/${defaultWorkflow}`],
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
        if (name === 'workflow') await expect(page.getByRole('region', { name: 'Flow' })).toBeVisible()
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
