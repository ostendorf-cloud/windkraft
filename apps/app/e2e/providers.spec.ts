// SPDX-License-Identifier: Elastic-2.0

import AxeBuilder from '@axe-core/playwright'
import { apiOrigin, expect, signIn, test } from './fixtures'

// Putting an account on a runner that holds another one answers 409 first; the page then asks to replace it.
test.use({ allowStatuses: [409] })

test.beforeEach(async ({ page: _page, context, request }) => {
  await signIn(context)
  await request.post(`${apiOrigin}/__mock/reset`)
})

test('an account is added, put on a runner and shows its sign-in command', async ({ page }) => {
  await page.goto('/en-US/providers')
  const card = page.getByTestId('provider-claude')
  await expect(card.getByTestId('provider-account-personal')).toContainText('5 hours')
  await expect(card.getByTestId('provider-account-personal')).toContainText('62% left')
  await expect(card.getByTestId('provider-account-personal')).toContainText('Today 1.2 M tokens')

  await card.getByRole('button', { name: /Add account/ }).click()
  const dialog = page.getByRole('dialog', { name: 'Add an account for Claude Code' })
  await dialog.getByLabel('Account name').fill('simon-max')
  await dialog.getByRole('checkbox', { name: 'workstation' }).check()
  await dialog.getByRole('button', { name: 'Add account' }).click()
  // The runner uses another account of Claude Code: the account is saved and replacing asks first.
  const replace = page.getByRole('alertdialog', { name: 'Replace the account on workstation?' })
  await expect(replace).toContainText('simon-max replaces it')
  await replace.getByRole('button', { name: 'Replace account' }).click()
  await expect(page.getByText('Account added')).toBeVisible()

  const account = card.getByTestId('provider-account-simon-max')
  const onRunner = account.getByTestId('account-runner-workstation')
  await expect(onRunner).toContainText('Not signed in')
  await expect(onRunner.getByTestId('sign-in-command-workstation')).toContainText('$ claude auth login')
  await expect(
    onRunner.getByRole('button', { name: 'Copy the sign-in command for workstation' }),
  ).toBeVisible()

  // Taking it off and removing it asks first and names what is lost.
  await account.getByRole('button', { name: 'Remove', exact: true }).click()
  const confirm = page.getByRole('alertdialog', { name: 'Remove the account simon-max?' })
  await expect(confirm).toContainText('It leaves 1 runner and')
  await confirm.getByRole('button', { name: 'Remove' }).click()
  await expect(page.getByTestId('provider-account-simon-max')).toHaveCount(0)
})

test('a runner with one program in use is listed once under its account', async ({ page }) => {
  await page.goto('/en-US/runners')
  await page.getByRole('button', { name: 'New runner' }).first().click()
  const dialog = page.getByRole('dialog', { name: 'New runner' })
  await dialog.getByLabel('Name').fill('build-box')
  await dialog.getByLabel('Account', { exact: true }).fill('work')
  await dialog.getByLabel('Slots for claude').fill('2')
  await dialog.getByRole('button', { name: 'Create runner' }).click()
  await page
    .getByRole('dialog', { name: 'Token of the new runner' })
    .getByRole('button', { name: 'I have copied it' })
    .click()

  await page.goto('/en-US/providers')
  await expect(page.getByTestId('account-runner-build-box')).toHaveCount(1)
})

test('a name that is taken is refused and the input stays', async ({ page }) => {
  await page.goto('/en-US/providers')
  await page
    .getByTestId('provider-claude')
    .getByRole('button', { name: /Add account/ })
    .click()
  const dialog = page.getByRole('dialog', { name: 'Add an account for Claude Code' })
  await dialog.getByLabel('Account name').fill('personal')
  await dialog.getByRole('button', { name: 'Add account' }).click()
  await expect(dialog.getByLabel('Account name')).toHaveValue('personal')
  await expect(dialog).toContainText('This value is already in use.')
})

test('an OpenAI subscription shows the warning for public repositories', async ({ page }) => {
  await page.goto('/en-US/providers')
  await page
    .getByTestId('provider-codex')
    .getByRole('button', { name: /Add account/ })
    .click()
  await expect(page.getByTestId('provider-public-warning')).toBeVisible()
})

test('the independent review setting is saved', async ({ page }) => {
  await page.goto('/en-US/providers')
  await page.getByLabel('Independent review').click()
  await expect(page.getByText('Setting saved')).toBeVisible()
  await page.reload()
  await expect(page.getByLabel('Independent review')).toBeChecked()
})

test('the status line shows the limit and lists the windows on a tap', async ({ page }) => {
  await page.goto('/en-US/providers')
  const item = page.getByTestId('status-line').getByTestId('status-claude')
  await expect(item).toContainText(/62\s?%, 2\s?h/)
  await item.click()
  await expect(page.getByRole('dialog')).toContainText('Model opus')
  await expect(page.getByRole('dialog')).toContainText('personal')
})

for (const scheme of ['light', 'dark'] as const) {
  test(`an account without a five hour limit shows its weekly limit, ${scheme}, at phone width`, async ({
    page,
  }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await page.setViewportSize({ width: 360, height: 800 })
    // Without the other account of Claude Code, the weekly limit is the tightest one.
    expect((await page.request.delete(`${apiOrigin}/v1/provider-accounts/personal`)).status()).toBe(204)
    await page.goto('/en-US/providers')
    const account = page.getByTestId('provider-claude').getByTestId('provider-account-weekly')
    await expect(account).toContainText('Week')
    await expect(account).toContainText('75% left')
    await expect(account).not.toContainText('5 hours')
    await expect(account).not.toContainText('n/a')
    const item = page.getByTestId('status-line').getByTestId('status-claude')
    await expect(item).toContainText(/75\s?%/)
    await expect(item).not.toContainText('n/a')
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false)
  })
}

test('the page has no horizontal scroll on a phone and no axe finding', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/en-US/providers')
  await expect(page.getByTestId('provider-claude')).toBeVisible()
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)
  expect(overflow).toBe(false)
  const results = await new AxeBuilder({ page }).analyze()
  expect(results.violations).toEqual([])
})

test('a wide font does not push the page sideways on a phone', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/en-US/providers')
  await expect(page.getByTestId('provider-claude')).toBeVisible()
  // The fonts of a host differ: a monospace face is wider than the one the page asks for.
  await page.addStyleTag({
    content: "* { font-family: 'Liberation Mono', 'Courier New', monospace !important }",
  })
  await expect
    .poll(() => page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth))
    .toBeLessThanOrEqual(0)
})
