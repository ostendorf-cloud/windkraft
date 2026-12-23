// SPDX-License-Identifier: Elastic-2.0

import type { Page } from '@playwright/test'

import { expect, test, unique } from './fixtures'

/** Creates a runner through the dialog of the Runners page and returns its ID. */
async function createRunner(page: Page, name: string, slots: Record<string, number> = {}): Promise<string> {
  await page.goto('/en-US/runners')
  await page.getByRole('button', { name: 'New runner' }).first().click()
  const dialog = page.getByRole('dialog', { name: 'New runner' })
  await dialog.getByLabel('Name').fill(name)
  for (const [program, count] of Object.entries(slots))
    await dialog.getByLabel(`Slots for ${program}`).fill(String(count))
  const created = page.waitForResponse(
    (response) => response.request().method() === 'POST' && response.url().endsWith('/runners'),
  )
  await dialog.getByRole('button', { name: 'Create runner' }).click()
  const id = (await (await created).json()).runner.id as string
  await page
    .getByRole('dialog', { name: 'Token of the new runner' })
    .getByRole('button', { name: 'I have copied it' })
    .click()
  return id
}

// Some hosts drop a connection to a closed port instead of refusing it, so the check fails only after
// the time the server gives a connection (`DialTimeout`, 15 s).
const connectTimeout = 25_000

test.describe('hosts', () => {
  test('a host is added, shows its public key and fails the check at the connection', async ({ page }) => {
    const name = unique('vm')
    await page.goto('/en-US/hosts')
    await page.getByRole('button', { name: 'Add host' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'Add host' })
    await dialog.getByLabel('Name').fill(name)
    await dialog.getByLabel('How to add the machine').selectOption('ssh')
    // Nothing listens on port 1 of the machine of the test, so the connection is refused.
    await dialog.getByLabel('Address').fill('127.0.0.1')
    await dialog.getByLabel('SSH port').fill('1')
    await dialog.getByLabel('Login user').fill('admin')
    await dialog.getByRole('button', { name: 'Add host' }).click()

    // The dialog shows the public key and the line for authorized_keys. Never the private key.
    const keyDialog = page.getByRole('dialog', { name: `Public key of ${name}` })
    await expect(keyDialog.getByLabel('Public key', { exact: true })).toHaveValue(
      /^ssh-ed25519 \S+ windkraft$/,
    )
    await expect(keyDialog.locator('code')).toContainText('authorized_keys')
    await expect(keyDialog).not.toContainText('PRIVATE KEY')
    await keyDialog.getByRole('button', { name: 'Done' }).click()

    const card = page.getByTestId(`host-${name}`)
    await expect(card).toContainText(`admin@127.0.0.1:1`)
    await expect(card).toContainText('No check ran yet.')
    await card.getByRole('button', { name: 'Run check' }).click()

    // The steps change by the event of the server, without a reload.
    const connect = card.getByTestId('host-step-connect')
    await expect(connect).toHaveAttribute('data-state', 'failed', { timeout: connectTimeout })
    await expect(connect).toContainText('Cannot connect to 127.0.0.1:1')
    await expect(card.getByTestId('host-step-privileges')).toHaveAttribute('data-state', 'skipped')
    await expect(card.getByTestId('host-operation-state')).toHaveText('Failed')
  })

  test('a host that is added with a command waits for its machine', async ({ page }) => {
    const name = unique('pc')
    await page.goto('/en-US/hosts')
    await page.getByRole('button', { name: 'Add host' }).first().click()
    const form = page.getByRole('dialog', { name: 'Add host' })
    await form.getByLabel('Name').fill(name)
    await form.getByRole('button', { name: 'Add host' }).click()

    const dialog = page.getByRole('dialog', { name: `Command for ${name}` })
    await expect(dialog.getByTestId('host-command')).toContainText(
      /\/v1\/host-install \| sudo sh -s -- --token wke_\S{43}/,
    )
    await expect(dialog.getByRole('button', { name: 'Copy command' })).toBeVisible()
    await expect(dialog.getByTestId('host-command-state')).toHaveText('Waiting for the machine')
    await dialog.getByRole('button', { name: 'Done' }).click()

    const card = page.getByTestId(`host-${name}`)
    await expect(card.getByTestId('host-summary')).toHaveText('Waits for the machine')
    await expect(card.getByRole('button', { name: 'Run check' })).toBeDisabled()
  })

  test('Set up on a new host starts with the check, and the host is changed and removed', async ({
    page,
  }) => {
    const name = unique('edit')
    await page.goto('/en-US/hosts')
    await page.getByRole('button', { name: 'Add host' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'Add host' })
    await dialog.getByLabel('Name').fill(name)
    await dialog.getByLabel('How to add the machine').selectOption('ssh')
    // Nothing listens on port 1, so the connection is refused.
    await dialog.getByLabel('Address').fill('127.0.0.1')
    await dialog.getByLabel('SSH port').fill('1')
    await dialog.getByRole('button', { name: 'Add host' }).click()
    await page.getByRole('button', { name: 'Done' }).click()

    const card = page.getByTestId(`host-${name}`)
    await expect(card).toContainText('root@127.0.0.1:1')
    // No host key is confirmed yet: Set up runs the check first and opens no form.
    await card.getByRole('button', { name: 'Set up' }).click()
    await expect(card.getByTestId('host-step-connect')).toHaveAttribute('data-state', 'failed', {
      timeout: connectTimeout,
    })
    await expect(page.getByRole('dialog')).toHaveCount(0)

    await card.getByRole('button', { name: 'Edit' }).click()
    const edit = page.getByRole('dialog', { name: 'Edit host' })
    await edit.getByLabel('SSH port').fill('2222')
    await edit.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Host saved')).toBeVisible()
    await expect(card).toContainText('root@127.0.0.1:2222')

    // A new key is shown after saving, so it can be put on the host.
    const before = await (async () => {
      await card.getByRole('button', { name: 'Edit' }).click()
      return page
        .getByRole('dialog', { name: 'Edit host' })
        .getByLabel('Public key', { exact: true })
        .inputValue()
    })()
    const again = page.getByRole('dialog', { name: 'Edit host' })
    await again.getByLabel('SSH key').selectOption('generate')
    await again.getByRole('button', { name: 'Save' }).click()
    const keyDialog = page.getByRole('dialog', { name: `Public key of ${name}` })
    const fresh = await keyDialog.getByLabel('Public key', { exact: true }).inputValue()
    expect(fresh).toMatch(/^ssh-ed25519 \S+ windkraft$/)
    expect(fresh).not.toBe(before)
    await keyDialog.getByRole('button', { name: 'Done' }).click()

    await card.getByRole('button', { name: 'Remove' }).click()
    await page
      .getByRole('alertdialog', { name: `Remove ${name}?` })
      .getByRole('button', { name: 'Remove host' })
      .click()
    await expect(page.getByText('Host removed')).toBeVisible()
    await expect(page.getByTestId(`host-${name}`)).toHaveCount(0)
  })

  test('the card of a host with a runner adds an account, its budget and puts it on the runner', async ({
    page,
  }) => {
    const runner = unique('box')
    const account = unique('keys')
    // No other test adds an account of Antigravity, so the capacity starts without one.
    const runnerId = await createRunner(page, runner, { claude: 0, codex: 0, antigravity: 1 })

    const name = unique('set-up')
    await page.goto('/en-US/hosts')
    await page.getByRole('button', { name: 'Add host' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'Add host' })
    await dialog.getByLabel('Name').fill(name)
    await dialog.getByLabel('How to add the machine').selectOption('ssh')
    await dialog.getByLabel('Address').fill('host.example.com')
    await dialog.getByRole('button', { name: 'Add host' }).click()
    await page
      .getByRole('dialog', { name: `Public key of ${name}` })
      .getByRole('button', { name: 'Done' })
      .click()
    // No host of the stack can be set up over SSH: the list answers as if this one has the runner.
    await page.route(/\/hosts(\?.*)?$/, async (route) => {
      if (route.request().resourceType() === 'document') return route.continue()
      const response = await route.fetch()
      const list = await response.json()
      for (const item of list.items) if (item.name === name) item.runner_id = runnerId
      await route.fulfill({ response, json: list })
    })
    await page.reload()

    const section = page.getByTestId(`host-${name}`).getByTestId('host-runner')
    await expect(section.getByTestId('host-runner-verdict')).toHaveText('Not ready')
    await expect(section).toContainText('The runner is not connected.')
    const block = section.getByTestId('host-program-antigravity')
    await block.getByLabel('Account name').fill(account)
    await block.getByLabel('Kind').selectOption('api')
    await block.getByLabel('Daily budget (USD)').fill('5')
    await block.getByRole('button', { name: 'Save account' }).click()
    await expect(block).toContainText(`Account: ${account}`)

    await page.reload()
    await section.getByTestId('host-program-antigravity').waitFor()
    await expect(section).toContainText(`Account: ${account}`)
    await expect(section).not.toContainText('Give the account a daily or a monthly budget.')
    await page.unrouteAll({ behavior: 'wait' })
    await page.goto('/en-US/providers')
    await expect(
      page.getByTestId(`provider-account-${account}`).getByTestId(`account-runner-${runner}`),
    ).toBeVisible()
  })

  test('the GitHub login is stored in the settings, shows no secret and is deleted', async ({ page }) => {
    await page.goto('/en-US/settings')
    const card = page.getByTestId('runner-login')
    await card.getByRole('button', { name: 'Change' }).click()
    const dialog = page.getByRole('dialog', { name: 'Change the GitHub login' })
    await dialog.getByLabel('Git name').fill('Build Bot')
    await dialog.getByLabel('GitHub token').fill('token-of-the-test')
    await dialog.getByLabel('Signing key').selectOption('generate')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog).toBeHidden()

    await page.reload()
    await expect(card.getByTestId('login-signing_key')).toContainText(/ssh-ed25519 \S+ windkraft/)
    await expect(card.getByTestId('login-gh_token')).toContainText('Stored. It is never shown again.')
    await expect(page.locator('body')).not.toContainText('token-of-the-test')
    await expect(page.locator('body')).not.toContainText('PRIVATE KEY')

    await card.getByRole('button', { name: 'Delete login' }).click()
    await page
      .getByRole('alertdialog', { name: 'Delete the stored login?' })
      .getByRole('button', { name: 'Delete login' })
      .click()
    await expect(card.getByTestId('login-git_name')).toContainText('Not stored')
  })

  test.describe('a refused operation', () => {
    // The test itself answers the operation with 409, and the browser logs it.
    test.use({ allowStatuses: [409] })

    test('Update and Remove runner show on a host that was set up, and Remove runner asks first', async ({
      page,
    }) => {
      const name = unique('host')
      // The card of a host with a runner reads that runner, so it has to exist.
      const runnerId = await createRunner(page, unique('box'))
      await page.goto('/en-US/hosts')
      await page.getByRole('button', { name: 'Add host' }).first().click()
      const dialog = page.getByRole('dialog', { name: 'Add host' })
      await dialog.getByLabel('Name').fill(name)
      await dialog.getByLabel('How to add the machine').selectOption('ssh')
      await dialog.getByLabel('Address').fill('host.example.com')
      await dialog.getByRole('button', { name: 'Add host' }).click()
      await page
        .getByRole('dialog', { name: `Public key of ${name}` })
        .getByRole('button', { name: 'Done' })
        .click()
      const card = page.getByTestId(`host-${name}`)
      await expect(card).toBeVisible()
      // No host of the stack can be set up over SSH: the list answers as if this one was.
      await expect(card.getByRole('button', { name: 'Update' })).toHaveCount(0)
      const started: unknown[] = []
      await page.route(/\/hosts(\?.*)?$/, async (route) => {
        // The page itself lives at /<locale>/hosts: only the call of the API is changed.
        if (route.request().resourceType() === 'document') return route.continue()
        const response = await route.fetch()
        const list = await response.json()
        for (const item of list.items) if (item.name === name) item.runner_id = runnerId
        await route.fulfill({ response, json: list })
      })
      await page.route(/\/hosts\/[^/]+\/operations$/, async (route) => {
        started.push(route.request().postDataJSON())
        await route.fulfill({
          status: 409,
          json: { code: 'conflict', status: 409, title: 'Stopped by the test' },
        })
      })
      await page.reload()
      const again = page.getByTestId(`host-${name}`)
      await expect(again.getByRole('button', { name: 'Update' })).toBeVisible()
      await expect(again.getByTestId('host-runner-verdict')).toHaveText('Not ready')
      await again.getByRole('button', { name: 'Remove runner' }).click()
      const confirm = page.getByRole('alertdialog', { name: `Remove the runner from ${name}?` })
      await expect(confirm).toContainText('/var/lib/windkraft')
      await expect(confirm).toContainText('/etc/windkraft-runner')
      await expect(confirm).toContainText('/opt/windkraft-runner')
      await expect(confirm).toContainText('was never pushed')
      await confirm.getByRole('button', { name: 'Remove runner' }).click()
      await expect.poll(() => started).toEqual([{ kind: 'remove' }])
      await expect(page.getByText('The item changed in the meantime. Reload and try again.')).toBeVisible()
      // The list is loaded again after the 409: its handler must finish before the page closes.
      await page.unrouteAll({ behavior: 'wait' })
    })
  })
})
