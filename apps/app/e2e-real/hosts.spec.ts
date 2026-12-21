// SPDX-License-Identifier: Elastic-2.0

import { expect, signIn, test, unique } from './fixtures'

// The first load of a page asks for the session and gets 401, as in the other specs.
test.use({ allowStatuses: [401] })

test.beforeEach(async ({ page }) => {
  await signIn(page)
})

test.describe('hosts', () => {
  test('a host is added, shows its public key and fails the check at the connection', async ({ page }) => {
    const name = unique('vm')
    await page.goto('/en-US/hosts')
    await page.getByRole('button', { name: 'Add host' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'Add host' })
    await dialog.getByLabel('Name').fill(name)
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
    await expect(connect).toHaveAttribute('data-state', 'failed')
    await expect(connect).toContainText('Cannot connect to 127.0.0.1:1')
    await expect(card.getByTestId('host-step-privileges')).toHaveAttribute('data-state', 'skipped')
    await expect(card.getByTestId('host-operation-state')).toHaveText('Failed')
  })

  test('a host is changed and removed', async ({ page }) => {
    const name = unique('edit')
    await page.goto('/en-US/hosts')
    await page.getByRole('button', { name: 'Add host' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'Add host' })
    await dialog.getByLabel('Name').fill(name)
    await dialog.getByLabel('Address').fill('host.example.com')
    await dialog.getByRole('button', { name: 'Add host' }).click()
    await page.getByRole('button', { name: 'Done' }).click()

    const card = page.getByTestId(`host-${name}`)
    await expect(card).toContainText('root@host.example.com:22')
    await card.getByRole('button', { name: 'Edit' }).click()
    const edit = page.getByRole('dialog', { name: 'Edit host' })
    await edit.getByLabel('SSH port').fill('2222')
    await edit.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Host saved')).toBeVisible()
    await expect(card).toContainText('root@host.example.com:2222')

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
})
