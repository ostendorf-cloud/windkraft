// SPDX-License-Identifier: Elastic-2.0

import type { Page } from '@playwright/test'

import { chooseFromMenu, expect, test, unique } from './fixtures'
import { problem } from '../e2e/mock-problem.ts'

/** Creates a runner through the dialog of the Runners page and returns its ID. */
async function createRunner(page: Page, name: string, slots: Record<string, number> = {}): Promise<string> {
  await page.goto('/en-US/runners')
  await page.getByRole('button', { name: 'Set up a runner' }).first().click()
  const dialog = page.getByRole('dialog', { name: 'Set up a runner' })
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

/** Adds a host through the dialog of the tab Hosts and closes the dialog with its command. */
async function addHost(page: Page, name: string): Promise<void> {
  await page.goto('/en-US/runners?tab=hosts')
  await page.getByRole('button', { name: 'Add host' }).first().click()
  const form = page.getByRole('dialog', { name: 'Add host' })
  await form.getByLabel('Name').fill(name)
  await form.getByRole('button', { name: 'Add host' }).click()
  await page
    .getByRole('dialog', { name: `Command for ${name}` })
    .getByRole('button', { name: 'Done' })
    .click()
}

test.describe('hosts', () => {
  test('a host that is added with a command waits for its machine', async ({ page }) => {
    const name = unique('pc')
    await page.goto('/en-US/runners?tab=hosts')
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
    await card.getByRole('button', { name: `Actions for ${name}` }).click()
    await expect(page.getByRole('menuitem', { name: 'Run check' })).toBeDisabled()
  })

  test('a host is renamed and removed', async ({ page }) => {
    const name = unique('edit')
    await addHost(page, name)

    await chooseFromMenu(page.getByTestId(`host-${name}`), 'Rename')
    const edit = page.getByRole('dialog', { name: 'Rename host' })
    await edit.getByLabel('Name').fill(`${name}-2`)
    await edit.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Host saved')).toBeVisible()

    const card = page.getByTestId(`host-${name}-2`)
    await chooseFromMenu(card, 'Remove')
    await page
      .getByRole('alertdialog', { name: `Remove ${name}-2?` })
      .getByRole('button', { name: 'Remove host' })
      .click()
    await expect(page.getByText('Host removed')).toBeVisible()
    await expect(card).toHaveCount(0)
  })

  test('the card of a host with a runner adds an account, its budget and puts it on the runner', async ({
    page,
  }) => {
    const runner = unique('box')
    const account = unique('keys')
    // No other test adds an account of Antigravity, so the capacity starts without one.
    const runnerId = await createRunner(page, runner, { claude: 0, codex: 0, antigravity: 1 })

    const name = unique('set-up')
    await addHost(page, name)
    // No host of the stack has a machine: the list answers as if this one has the runner.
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
    // Registration alone says nothing about installed programs.
    await expect(block.getByText('The last runner report', { exact: false })).toHaveCount(0)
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
    await page.goto('/en-US/settings#runner-login')
    const card = page.getByTestId('runner-login')
    await card.getByRole('button', { name: 'Change' }).click()
    const dialog = page.getByRole('dialog', { name: 'Change the GitHub login' })
    await expect(dialog).toContainText('Plugins for Claude Code, Codex and Antigravity')
    await dialog.getByLabel('Plugins').fill('acme/skills conventions@example v1.2.3')
    await dialog.getByLabel('Git name').fill('Build Bot')
    await dialog.getByLabel('GitHub token').fill('token-of-the-test')
    await dialog.getByLabel('Signing key').selectOption('generate')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(dialog).toBeHidden()

    await page.reload()
    await expect(card).toContainText('conventions@example')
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
      await addHost(page, name)
      const card = page.getByTestId(`host-${name}`)
      await expect(card).toBeVisible()
      // No host of the stack has a machine: the list answers as if this one is connected and set up.
      await card.getByRole('button', { name: `Actions for ${name}` }).click()
      await expect(page.getByRole('menuitem', { name: 'Run check' })).toBeVisible()
      await expect(page.getByRole('menuitem', { name: 'Update' })).toHaveCount(0)
      await page.keyboard.press('Escape')
      const started: unknown[] = []
      await page.route(/\/hosts(\?.*)?$/, async (route) => {
        // The page itself lives at /<locale>/hosts: only the call of the API is changed.
        if (route.request().resourceType() === 'document') return route.continue()
        const response = await route.fetch()
        const list = await response.json()
        for (const item of list.items)
          if (item.name === name) Object.assign(item, { runner_id: runnerId, connected: true })
        await route.fulfill({ response, json: list })
      })
      await page.route(/\/hosts\/[^/]+\/operations$/, async (route) => {
        started.push(route.request().postDataJSON())
        await route.fulfill({
          status: 409,
          json: problem(
            409,
            'conflict',
            'A run is active on the runner of this host. Pause the runner on the Runners page, wait until its runs have ended, then remove it.',
          ).body,
        })
      })
      await page.reload()
      const again = page.getByTestId(`host-${name}`)
      await expect(again.getByTestId('host-runner-verdict')).toHaveText('Not ready')
      await again.getByRole('button', { name: `Actions for ${name}` }).click()
      await expect(page.getByRole('menuitem', { name: 'Update' })).toBeVisible()
      await page.getByRole('menuitem', { name: 'Remove runner' }).click()
      const confirm = page.getByRole('alertdialog', { name: `Remove the runner from ${name}?` })
      await expect(confirm).toContainText('/var/lib/windkraft')
      await expect(confirm).toContainText('/etc/windkraft-runner')
      await expect(confirm).toContainText('/opt/windkraft-runner')
      await expect(confirm).toContainText('was never pushed')
      await confirm.getByRole('button', { name: 'Remove runner' }).click()
      await expect.poll(() => started).toEqual([{ kind: 'remove' }])
      await expect(
        page.getByText('This is not possible in the current state. A run is active on the runner'),
      ).toBeVisible()
      // The list is loaded again after the 409: its handler must finish before the page closes.
      await page.unrouteAll({ behavior: 'wait' })
    })
  })
})
