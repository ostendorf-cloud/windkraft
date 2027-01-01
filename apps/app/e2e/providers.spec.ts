// SPDX-License-Identifier: Elastic-2.0

import {
  accessibilityFindings,
  apiOrigin,
  chooseFromMenu,
  expect,
  sentSettings,
  signIn,
  test,
} from './fixtures'
import { problem } from './mock-problem.ts'
import { account, green, red, useAccounts, yellow } from './provider-limits'

// Putting an account of a program with one login on a runner that holds another one answers 409 first; the
// page then asks to replace it. An unavailable name answers 400.
test.use({ allowStatuses: [400, 409, 422] })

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
  // The runner uses another account of Claude Code: the new one goes beside it, without a question.
  await expect(page.getByText('Account added')).toBeVisible()

  const account = card.getByTestId('provider-account-simon-max')
  const onRunner = account.getByTestId('account-runner-workstation')
  await expect(onRunner).toContainText('Not signed in')
  await expect(onRunner.getByTestId('sign-in-command-workstation')).toContainText(
    '$ windkraft-runner sign-in claude simon-max',
  )
  await expect(
    onRunner.getByRole('button', { name: 'Copy the sign-in command for workstation' }),
  ).toBeVisible()

  // Taking it off and removing it asks first and names what is lost.
  await chooseFromMenu(account, 'Remove')
  const confirm = page.getByRole('alertdialog', { name: 'Remove the account simon-max?' })
  await expect(confirm).toContainText('It leaves 1 runner and')
  await confirm.getByRole('button', { name: 'Remove' }).click()
  await expect(page.getByTestId('provider-account-simon-max')).toHaveCount(0)
})

for (const view of [
  { locale: 'en-US', scheme: 'light', width: 360, label: 'Put on runner', button: 'Put on runner' },
  { locale: 'en-US', scheme: 'dark', width: 320, label: 'Put on runner', button: 'Put on runner' },
  { locale: 'de-DE', scheme: 'light', width: 320, label: 'Konto einem Runner zuweisen', button: 'Zuweisen' },
  { locale: 'de-DE', scheme: 'dark', width: 360, label: 'Konto einem Runner zuweisen', button: 'Zuweisen' },
] as const) {
  test(`runner assignment fits at ${view.width}px in ${view.locale} (${view.scheme})`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: view.scheme })
    await page.setViewportSize({ width: view.width, height: 800 })
    await page.goto(`/${view.locale}/providers`)
    const row = page.getByTestId('provider-account-personal')
    const runner = row.getByRole('combobox', { name: view.label })
    const assign = row.getByRole('button', { name: view.button, exact: true })
    await expect(runner).toBeVisible()
    await expect(assign).toBeDisabled()

    const selectBox = (await runner.boundingBox())!
    const buttonBox = (await assign.boundingBox())!
    expect(selectBox.y + selectBox.height).toBeLessThanOrEqual(buttonBox.y)
    for (const control of [selectBox, buttonBox]) {
      expect(control.x).toBeGreaterThanOrEqual(0)
      expect(control.x + control.width).toBeLessThanOrEqual(view.width)
    }

    await runner.selectOption({ label: 'workstation' })
    await runner.press('Tab')
    await expect(assign).toBeFocused()
    await assign.press('Enter')
    await expect(row.getByTestId('account-runner-workstation')).toBeVisible()
  })
}

for (const [locale, badge] of [
  ['en-US', 'Takes no run now: budget spent'],
  ['de-DE', 'Nimmt jetzt keinen Lauf an: Budget aufgebraucht'],
] as const) {
  test(`the budget blocker applies to either budget period in ${locale}`, async ({ page }) => {
    // The API sends the same reason for a daily and a monthly stop.
    await useAccounts(page, [Object.assign(account('claude', []), { blocked_by: 'budget_spent' })])
    await page.goto(`/${locale}/providers`)
    await expect(
      page.getByTestId('provider-account-claude-main').getByText(badge, { exact: true }),
    ).toBeVisible()
  })
}

test('a refused removal leaves the account on its runners', async ({ page }) => {
  const list = (await (await page.request.get(`${apiOrigin}/v1/runners`)).json()) as {
    items: { id: string; name: string }[]
  }
  const workstation = list.items.find((runner) => runner.name === 'workstation')!
  const attached = await page.request.put(
    `${apiOrigin}/v1/provider-accounts/personal/runners/${workstation.id}`,
  )
  expect(attached.ok()).toBe(true)
  // The default of the installation names the account, so the server refuses to remove it.
  const named = await page.request.put(`${apiOrigin}/v1/settings`, {
    data: { default_run: { provider: 'claude', account: 'personal' } },
  })
  expect(named.ok()).toBe(true)
  await page.goto('/en-US/providers')
  const account = page.getByTestId('provider-account-personal')
  await expect(account.getByTestId('account-runner-workstation')).toBeVisible()

  const sent: string[] = []
  page.on('request', (request) => {
    if (request.method() === 'DELETE') sent.push(new URL(request.url()).pathname)
  })
  await chooseFromMenu(account, 'Remove')
  const refused = page.waitForResponse((response) => response.request().method() === 'DELETE')
  await page.getByRole('alertdialog').getByRole('button', { name: 'Remove' }).click()
  expect((await refused).status()).toBe(409)
  await expect(page.getByText('The account personal is named by')).toContainText('the setting default_run')

  await page.reload()
  await expect(account.getByTestId('account-runner-workstation')).toBeVisible()
  expect(sent).toEqual(['/v1/provider-accounts/personal'])
})

// Voice control reaches a button by the words it shows, so its accessible name holds them. axe tags the rule
// experimental, so the scan names it.
for (const locale of ['en-US', 'de-DE']) {
  test(`the names in an account row on a runner contain the visible words, ${locale}`, async ({ page }) => {
    const list = (await (await page.request.get(`${apiOrigin}/v1/runners`)).json()) as {
      items: { id: string; name: string }[]
    }
    const workstation = list.items.find((runner) => runner.name === 'workstation')!
    const attached = await page.request.put(
      `${apiOrigin}/v1/provider-accounts/personal/runners/${workstation.id}`,
    )
    expect(attached.ok()).toBe(true)
    await page.goto(`/${locale}/providers`)
    const row = '[data-testid="account-runner-workstation"]'
    await expect(page.getByTestId('provider-account-personal').locator(row)).toBeVisible()

    expect(await accessibilityFindings(page, row, ['label-content-name-mismatch'])).toEqual([])
  })
}

test('a program with one login asks before its account is replaced', async ({ page }) => {
  await page.goto('/en-US/providers')
  const card = page.getByTestId('provider-antigravity')
  for (const name of ['agy-one', 'agy-two']) {
    await card.getByRole('button', { name: /Add account/ }).click()
    const dialog = page.getByRole('dialog', { name: 'Add an account for Antigravity' })
    await dialog.getByLabel('Account name').fill(name)
    await dialog.getByRole('checkbox', { name: 'workstation' }).check()
    await dialog.getByRole('button', { name: 'Add account' }).click()
    if (name === 'agy-two') {
      const replace = page.getByRole('alertdialog', { name: 'Replace the account on workstation?' })
      await expect(replace).toContainText('agy-two replaces it')
      await replace.getByRole('button', { name: 'Replace account' }).click()
    }
    await expect(card.getByTestId(`provider-account-${name}`)).toContainText('workstation')
  }
  await expect(
    card.getByTestId('provider-account-agy-one').getByTestId('account-runner-workstation'),
  ).toHaveCount(0)
})

test('a runner that holds the most accounts says so, not that it is too old', async ({ page }) => {
  const reason = 'The runner holds 100 accounts already, the most it can. Take one off first'
  await page.goto('/en-US/providers')
  await page.route(`${apiOrigin}/v1/provider-accounts/*/runners/*`, (route) =>
    route.request().method() === 'PUT'
      ? route.fulfill({
          status: 409,
          contentType: 'application/problem+json',
          headers: {
            'Access-Control-Allow-Origin': new URL(page.url()).origin,
            'Access-Control-Allow-Credentials': 'true',
          },
          body: JSON.stringify(problem(409, 'invalid_state', reason).body),
        })
      : route.fallback(),
  )
  await page
    .getByTestId('provider-claude')
    .getByRole('button', { name: /Add account/ })
    .click()
  const dialog = page.getByRole('dialog', { name: 'Add an account for Claude Code' })
  await dialog.getByLabel('Account name').fill('one-too-many')
  await dialog.getByRole('checkbox', { name: 'workstation' }).check()
  await dialog.getByRole('button', { name: 'Add account' }).click()
  await expect(dialog.getByRole('alert')).toContainText(reason)
  await expect(dialog).not.toContainText('too old')
})

for (const scheme of ['light', 'dark'] as const) {
  test(`a long name in a refusal wraps inside the dialog at phone width, ${scheme}`, async ({ page }) => {
    // A name that cannot break, in the reason of the server.
    const reason = `The account ${'n'.repeat(120)} exists already`
    await page.emulateMedia({ colorScheme: scheme })
    await page.setViewportSize({ width: 360, height: 800 })
    await page.goto('/en-US/providers')
    await page.route(`${apiOrigin}/v1/provider-accounts`, (route) =>
      route.request().method() === 'POST'
        ? route.fulfill({
            status: 409,
            contentType: 'application/problem+json',
            headers: {
              'Access-Control-Allow-Origin': new URL(page.url()).origin,
              'Access-Control-Allow-Credentials': 'true',
            },
            body: JSON.stringify(problem(409, 'conflict', reason).body),
          })
        : route.fallback(),
    )
    await page
      .getByTestId('provider-claude')
      .getByRole('button', { name: /Add account/ })
      .click()
    const dialog = page.getByRole('dialog', { name: 'Add an account for Claude Code' })
    await dialog.getByLabel('Account name').fill('second')
    await dialog.getByRole('button', { name: 'Add account' }).click()
    await expect(dialog.getByRole('alert')).toContainText(reason)
    expect(await dialog.evaluate((box) => box.scrollWidth - box.clientWidth)).toBeLessThanOrEqual(0)
  })
}

test.describe('with live events', () => {
  test.use({ liveEvents: true })

  // One runner with two Codex accounts: each has its own line, slots and sign-in.
  for (const view of [
    { locale: 'en-US', scheme: 'light', width: 1280 },
    { locale: 'de-DE', scheme: 'dark', width: 320 },
    { locale: 'en-US', scheme: 'dark', width: 360 },
    { locale: 'de-DE', scheme: 'light', width: 360 },
  ] as const) {
    test(`an early quota reset clears the account blocker, ${view.locale} ${view.scheme}`, async ({
      page,
      request,
    }) => {
      const items = [account('claude', [green()])]
      Object.assign(items[0]!, { paused_until: '2099-01-01T00:00:00Z', blocked_by: 'limit_pause' })
      await useAccounts(page, items)
      await page.emulateMedia({ colorScheme: view.scheme })
      await page.setViewportSize({ width: view.width, height: 800 })
      await page.goto(`/${view.locale}/providers`)
      const row = page.getByTestId('provider-account-claude-main')
      await expect(row).toContainText('2099')
      items[0] = account('claude', [green()])
      await request.post(`${apiOrigin}/__mock/emit/runner`)
      await expect(row).not.toContainText('2099')
      await expect(row).toBeVisible()
      await expect(row).not.toContainText(/paused|pausiert/i)
    })

    test(`two accounts of one program on a runner, ${view.locale} at ${view.width} px`, async ({
      page,
      request,
    }) => {
      const english = view.locale === 'en-US'
      // A name that cannot break, as long as a name may be.
      const second = 'b'.repeat(60)
      await page.emulateMedia({ colorScheme: view.scheme })
      await page.setViewportSize({ width: view.width, height: 800 })
      await page.goto(`/${view.locale}/providers`)
      const card = page.getByTestId('provider-codex')
      await card.getByRole('button', { name: english ? /Add account/ : /Konto hinzufügen/ }).click()
      const dialog = page.getByRole('dialog')
      await dialog.getByLabel(english ? 'Account name' : 'Kontoname').fill(second)
      await dialog.getByRole('checkbox', { name: 'workstation' }).check()
      await dialog.getByRole('button', { name: english ? 'Add account' : 'Konto hinzufügen' }).click()
      await expect(card.getByTestId(`provider-account-${second}`)).toContainText('workstation')

      // The second account signs in by itself: the first one keeps its login.
      const onRunner = card
        .getByTestId(`provider-account-${second}`)
        .getByTestId('account-runner-workstation')
      await expect(onRunner.getByTestId('codex-sign-out')).toContainText(
        english ? 'incomplete' : 'unvollständig',
      )
      await onRunner
        .getByRole('button', { name: english ? 'Sign in' : 'Anmelden', exact: true })
        .press('Enter')
      const signingIn = page.getByRole('dialog')
      await expect(signingIn).toContainText(second)
      await expect(signingIn.getByTestId('sign-in-code')).toBeVisible()
      await request.post(`${apiOrigin}/__mock/finish-sign-in`)
      await request.post(`${apiOrigin}/__mock/emit/runner`)
      await expect(signingIn).toHaveCount(0)
      await expect(onRunner).toContainText(english ? 'Signed in' : 'Angemeldet')

      await page.goto(`/${view.locale}/runners`)
      const menu = page.getByRole('button', {
        name: english ? 'Actions for workstation' : 'Aktionen für workstation',
      })
      await menu.click()
      await page.getByRole('menuitem', { name: english ? 'Show details' : 'Details zeigen' }).click()
      await expect(page.getByTestId(`sign-in-codex-${second}`)).toBeVisible()
      await expect(page.getByTestId('sign-in-codex-team')).toBeVisible()
      await menu.click()
      await page.getByRole('menuitem', { name: english ? 'Edit' : 'Bearbeiten', exact: true }).click()
      const form = page.getByRole('dialog')
      const account = english ? 'account' : 'Konto'
      const slots = english ? 'Slots for codex' : 'Slots für codex'
      await expect(form.getByLabel(`${slots}, ${account} team`)).toHaveValue('1')
      await form.getByLabel(`${slots}, ${account} ${second}`).fill('3')
      const overflow = await page.evaluate(
        () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
      )
      expect(overflow).toBeLessThanOrEqual(0)
      expect(await accessibilityFindings(page)).toEqual([])
    })
  }
})

test('a new runner gets the only account of a program and is listed once under it', async ({ page }) => {
  await page.goto('/en-US/runners')
  await page.getByRole('button', { name: 'Set up a runner' }).first().click()
  const dialog = page.getByRole('dialog', { name: 'Set up a runner' })
  await dialog.getByLabel('Name').fill('build-box')
  await dialog.getByLabel('Slots for claude').fill('0')
  await dialog.getByLabel('Slots for codex').fill('2')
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
  const sent = await sentSettings(page, () => page.getByLabel('Independent review').click())
  expect(sent).toEqual(['independent_family'])
  await expect(page.getByText('Setting saved')).toBeVisible()
  await page.reload()
  await expect(page.getByLabel('Independent review')).toBeChecked()
})

test('the limits of the page and the overview have the color and the sentence of the pace', async ({
  page,
}) => {
  await useAccounts(page, [
    account('claude', [red()]),
    account('codex', [yellow()]),
    // Below the reserve, but it lasts.
    account('antigravity', [green()], 95),
  ])
  for (const [path, testId] of [
    ['/en-US/providers', 'provider-account-'],
    ['/en-US?details=accounts', 'overview-usage-card'],
  ] as const) {
    await page.goto(path)
    const card = (provider: string) =>
      testId === 'overview-usage-card'
        ? page.getByTestId(testId).filter({ hasText: `${provider}-main` })
        : page.getByTestId(`${testId}${provider}-main`)
    await expect(card('claude').getByText('40% left')).toHaveCSS('color', 'oklch(0.5 0.19 27)')
    await expect(card('claude')).toContainText('1 day before the reset')
    await expect(card('codex').getByText('27% left')).toHaveCSS('color', 'rgb(138, 97, 0)')
    await expect(card('codex')).toContainText('hours before the reset')
    const calm = card('antigravity')
    await expect(calm).toContainText('below the reserve of 95%')
    await expect(calm).toContainText('At this pace it lasts until the reset')
    await expect(calm.getByText('90% left')).toHaveCSS('color', 'oklch(0.21 0.005 250)')
    await expect(calm.getByRole('progressbar').locator('> div')).not.toHaveCSS(
      'background-color',
      'oklch(0.5 0.19 27)',
    )
    await expect(card('claude').getByRole('progressbar').locator('> div')).toHaveCSS(
      'background-color',
      'oklch(0.5 0.19 27)',
    )
  }
})

test('the header of a phone shows the limit and lists the windows on a tap', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  // The header shows the program with the tightest limit: without this account that is Claude.
  expect((await page.request.delete(`${apiOrigin}/v1/provider-accounts/team`)).status()).toBe(204)
  await page.goto('/en-US/providers')
  const item = page.getByTestId('phone-limit')
  await expect(item).toContainText(/62\s?%/)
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
    // Without these two accounts, the weekly limit is the tightest one.
    expect((await page.request.delete(`${apiOrigin}/v1/provider-accounts/personal`)).status()).toBe(204)
    expect((await page.request.delete(`${apiOrigin}/v1/provider-accounts/team`)).status()).toBe(204)
    await page.goto('/en-US/providers')
    const account = page.getByTestId('provider-claude').getByTestId('provider-account-weekly')
    await expect(account).toContainText('Week')
    await expect(account).toContainText('75% left')
    await expect(account).not.toContainText('5 hours')
    await expect(account).not.toContainText('n/a')
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false)
    const item = page.getByTestId('phone-limit')
    await expect(item).toContainText(/75\s?%/)
    await expect(item).not.toContainText('n/a')
  })
}

test('the page has no horizontal scroll on a phone and no axe finding', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/en-US/providers')
  await expect(page.getByTestId('provider-claude')).toBeVisible()
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)
  expect(overflow).toBe(false)
  expect(await accessibilityFindings(page)).toEqual([])
})

for (const width of [1440, 1920, 2560]) {
  test(`the quota of an account stays on one line at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/en-US/providers')
    const quota = page.getByTestId('provider-claude').getByText(/^\d+% left · resets in \d+[dh]$/)
    await expect(quota.first()).toBeVisible()
    for (const line of await quota.all()) expect((await line.boundingBox())!.height).toBeLessThan(30)
  })
}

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

for (const { locale, scheme, width } of [
  { locale: 'en-US', scheme: 'light', width: 1280 },
  { locale: 'de-DE', scheme: 'dark', width: 1280 },
  { locale: 'en-US', scheme: 'dark', width: 360 },
  { locale: 'de-DE', scheme: 'light', width: 320 },
] as const) {
  test(`a retired account name can be corrected in ${locale} at ${width}px`, async ({ page }) => {
    const english = locale === 'en-US'
    const add = english ? 'Add account' : 'Konto hinzufügen'
    await page.emulateMedia({ colorScheme: scheme })
    await page.setViewportSize({ width, height: 800 })
    await page.goto(`/${locale}/providers`)
    const card = page.getByTestId('provider-claude')
    await card.getByRole('button', { name: add }).click()
    const dialog = page.getByRole('dialog')
    const name = dialog.getByLabel(english ? 'Account name' : 'Kontoname')
    const submit = dialog.getByRole('button', { name: add })
    await name.fill('retired')
    await submit.click()
    await expect(dialog).toContainText(
      english
        ? 'Earlier records still use this name. Choose another one.'
        : 'Diesen Namen tragen noch frühere Einträge. Wähle einen anderen.',
    )
    await expect(name).toHaveValue('retired')
    await expect(name).toBeEditable()
    await expect(submit).toBeEnabled()
    await name.fill('fresh')
    await submit.click()
    await expect(card.getByTestId('provider-account-fresh')).toBeVisible()
    await expect(card.getByTestId('provider-account-retired')).toHaveCount(0)
  })
}

test('an account is renamed, also with a change of its runners', async ({ page }) => {
  await page.goto('/en-US/providers')
  const card = page.getByTestId('provider-claude')
  await card.getByRole('button', { name: /Add account/ }).click()
  let dialog = page.getByRole('dialog')
  await dialog.getByLabel('Account name').fill('second')
  await dialog.getByRole('button', { name: 'Add account' }).click()
  await expect(page.getByTestId('provider-account-second')).toBeVisible()

  await chooseFromMenu(page.getByTestId('provider-account-second'), 'Edit')
  dialog = page.getByRole('dialog', { name: 'Change the account second' })
  const name = dialog.getByLabel('Account name')
  // The name of another account and the name of a removed one are refused, and the input stays.
  await name.fill('personal')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toContainText('This value is already in use.')
  await name.fill('retired')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toContainText('Earlier records still use this name.')
  await expect(name).toHaveValue('retired')

  // The runner is put on under the new name, which the old path would answer with 404.
  await name.fill('ultra')
  await dialog.getByRole('checkbox', { name: 'workstation' }).check()
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(page.getByTestId('provider-account-ultra')).toContainText('workstation')
  await expect(page.getByTestId('provider-account-second')).toHaveCount(0)
})

test('a long name is given in German, dark, at phone width', async ({ page }) => {
  const long = 'c'.repeat(60)
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.setViewportSize({ width: 320, height: 800 })
  await page.goto('/de-DE/providers')
  await chooseFromMenu(page.getByTestId('provider-account-personal'), 'Bearbeiten')
  const dialog = page.getByRole('dialog', { name: 'Konto personal ändern' })
  await expect(dialog).toContainText('Wenn du das Konto umbenennst')
  await dialog.getByLabel('Kontoname').fill(long)
  await dialog.getByRole('button', { name: 'Speichern' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(page.getByTestId(`provider-account-${long}`)).toBeVisible()
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  )
  expect(overflow).toBeLessThanOrEqual(0)
  expect(await accessibilityFindings(page)).toEqual([])
})

for (const scheme of ['light', 'dark'] as const) {
  test(`a toast that is still fading in has no finding in ${scheme} mode`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await page.setViewportSize({ width: 320, height: 800 })
    await page.goto('/de-DE/providers')
    // Slow enough to hold the fade. `:where` keeps the rank low, so the style of the scan wins.
    await page.addStyleTag({
      content:
        ':where([data-sonner-toast], [data-sonner-toast] *) { transition: opacity 60s linear !important }',
    })
    await chooseFromMenu(page.getByTestId('provider-account-personal'), 'Bearbeiten')
    const dialog = page.getByRole('dialog', { name: 'Konto personal ändern' })
    await dialog.getByLabel('Kontoname').fill('ultra')
    await dialog.getByRole('button', { name: 'Speichern' }).click()
    const toast = page.locator('[data-sonner-toast]')
    await expect(toast).toBeVisible()
    // A third of the way in, whatever the speed of the host. The toast leaves after about 4 s.
    await expect
      .poll(() =>
        toast.evaluate((element) => {
          const fades = element.getAnimations()
          for (const fade of fades) {
            fade.pause()
            fade.currentTime = 20_000
          }
          return fades.length
        }),
      )
      .toBeGreaterThan(0)
    expect(Number(await toast.evaluate((element) => getComputedStyle(element).opacity))).toBeLessThan(1)
    expect(await accessibilityFindings(page)).toEqual([])
  })
}

test('a missing program in Kubernetes names the chart value', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/host-setup`, {
    data: {
      missing: true,
      platform: 'kubernetes',
      accounts: [{ name: 'a'.repeat(50), provider: 'codex' }],
      capacity: [{ agent_type: 'codex', account: 'a'.repeat(50) }],
    },
  })
  await page.setViewportSize({ width: 360, height: 800 })
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.goto('/de-DE/providers')
  const row = page.getByTestId('account-runner-workstation')
  await expect(row).toContainText('codexEnabled: true')
  await expect(row.getByRole('button', { name: /Anmelden|installieren/i })).toHaveCount(0)
  expect(await accessibilityFindings(page, '[data-testid="account-runner-workstation"]')).toEqual([])
})
