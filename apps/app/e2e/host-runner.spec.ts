// SPDX-License-Identifier: Elastic-2.0

import type { APIRequestContext, Page } from '@playwright/test'
import type { HostScenario } from './mock-admin.ts'
import { accessibilityFindings, apiOrigin, expect, signIn, test } from './fixtures'

// The section "Accounts and sign-in" of a host. 404: the settings have no webhook. 500: a save that a test
// makes fail.
test.use({ allowStatuses: [404, 500] })

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

/** The host vm-managed right after a setup. */
async function setUpHost(request: APIRequestContext, scenario: HostScenario) {
  await request.post(`${apiOrigin}/__mock/host-setup`, { data: scenario })
}

/** Something happened at the runner: the page hears it by an event. */
async function atTheRunner(request: APIRequestContext, what: string) {
  await request.post(`${apiOrigin}/__mock/${what}`)
  await request.post(`${apiOrigin}/__mock/emit/runner`)
}

function section(page: Page) {
  return page.getByTestId('host-vm-managed').getByTestId('host-runner')
}

test.describe('with live events', () => {
  test.use({ liveEvents: true })

  test('without an account a new one is added, Codex signs in and the runner is ready', async ({
    page,
    request,
  }) => {
    await setUpHost(request, { accounts: [], capacity: [{ agent_type: 'codex', account: null }] })
    await page.goto('/en-US/runners?tab=hosts')
    const runner = section(page)
    const codex = runner.getByTestId('host-program-codex')
    await expect(runner.getByTestId('host-runner-verdict')).toHaveText('Not ready')
    await expect(codex).toContainText('Choose an account for Codex, or add one.')
    await expect(codex.getByLabel('Account for Codex')).toHaveValue('+new')
    await expect(codex.getByLabel('Account name')).toHaveValue('')
    await codex.getByLabel('Account name').fill('chatgpt')
    await codex.getByRole('button', { name: 'Save account' }).click()

    await expect(runner.getByTestId('host-runner-verdict')).toHaveText('Checking')
    await expect(codex).toContainText('The runner checks the sign-in')
    await expect(codex.getByRole('button', { name: 'Sign in' })).toHaveCount(0)
    await atTheRunner(request, 'runner-answers?state=signed_out')

    await codex.getByRole('button', { name: 'Sign in', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: 'Sign in to Codex on workstation' })
    await expect(dialog.getByTestId('sign-in-code')).toBeVisible()
    await atTheRunner(request, 'finish-sign-in')
    await expect(dialog).toHaveCount(0)
    await expect(runner.getByTestId('host-runner-verdict')).toHaveText('Ready')

    await page.reload()
    await expect(runner.getByTestId('host-runner-verdict')).toHaveText('Ready')
    // A ready runner starts closed.
    await expect(codex).toBeHidden()
    await runner.getByRole('button', { name: 'Show details' }).click()
    await expect(codex).toContainText('Account: chatgpt')
    await expect(codex.getByRole('button', { name: 'Sign in again' })).toBeVisible()
  })

  test('replacing an account asks first, and the check shows until the runner answers', async ({
    page,
    request,
  }) => {
    await setUpHost(request, {
      accounts: [
        { name: 'first', provider: 'claude' },
        { name: 'second', provider: 'claude' },
      ],
      capacity: [{ agent_type: 'claude', account: 'first' }],
    })
    await page.goto('/en-US/runners?tab=hosts')
    const claude = section(page).getByTestId('host-program-claude')
    await claude.getByRole('button', { name: 'Change account' }).click()
    await claude.getByLabel('Account for Claude Code').selectOption('second')
    await claude.getByRole('button', { name: 'Save account' }).click()
    const replace = page.getByRole('alertdialog', { name: 'Replace the account on workstation?' })
    await expect(replace).toContainText('second replaces it')
    await replace.getByRole('button', { name: 'Replace account' }).click()

    await expect(claude.getByTestId('host-program-sign-in')).toHaveText('Checking sign-in')
    await expect(claude).toContainText('The runner checks the sign-in')
    await expect(claude).not.toContainText('claude auth login')

    await page.goto('/en-US/providers')
    const onRunner = page.getByTestId('provider-account-second').getByTestId('account-runner-workstation')
    await expect(onRunner).toContainText('Checking sign-in')
    await expect(onRunner.getByTestId('sign-in-command-workstation')).toHaveCount(0)
    await atTheRunner(request, 'runner-answers')
    await expect(onRunner).toContainText('Signed in')

    await page.goto('/en-US/runners?tab=hosts')
    await expect(section(page).getByTestId('host-runner-verdict')).toHaveText('Ready')
  })

  test('a further account is added beside the one a program has', async ({ page, request }) => {
    await setUpHost(request, {
      accounts: [{ name: 'first', provider: 'claude' }],
      capacity: [{ agent_type: 'claude', account: 'first' }],
    })
    await page.goto('/en-US/runners?tab=hosts')
    const runner = section(page)
    await runner.getByRole('button', { name: 'Add another account for Claude Code' }).click()
    const form = runner.getByTestId('host-add-account-claude')
    await form.getByLabel('Account name').fill('second')
    await form.getByRole('button', { name: 'Save account' }).click()

    await expect(runner.getByTestId('host-program-claude-first')).toContainText('Claude Code: first')
    const second = runner.getByTestId('host-program-claude-second')
    await expect(second).toBeVisible()
    await atTheRunner(request, 'runner-answers?state=signed_out')
    await expect(second).toContainText('sudo -u windkraft -i windkraft-runner sign-in claude second')
    // With several accounts the block keeps its account.
    await expect(second.getByRole('button', { name: 'Change account' })).toHaveCount(0)
    await expect(form).toHaveCount(0)
  })
})

test('the only account is on the runner, so the person only signs in', async ({ page, request }) => {
  await setUpHost(request, {
    accounts: [{ name: 'shared', provider: 'claude', otherRunner: 'build-2' }],
    capacity: [{ agent_type: 'claude', account: 'shared' }],
  })
  await page.goto('/en-US/runners?tab=hosts')
  const claude = section(page).getByTestId('host-program-claude')
  await expect(claude).toContainText('Account: shared')
  await expect(claude.getByRole('button', { name: 'Save account' })).toHaveCount(0)
  await expect(claude).toContainText('sudo -u windkraft -i claude auth login')
  await expect(claude).toContainText('serves private projects only')
  // Signed out is an answer, so the runner can tell.
  await expect(claude).not.toContainText('cannot tell')

  await page.goto('/en-US/providers')
  const account = page.getByTestId('provider-account-shared')
  await expect(account.getByTestId('account-runner-workstation')).toBeVisible()
  await expect(account.getByTestId('account-runner-build-2')).toBeVisible()
})

test('with several accounts nothing is chosen', async ({ page, request }) => {
  await setUpHost(request, {
    accounts: [
      { name: 'first', provider: 'claude' },
      { name: 'second', provider: 'claude' },
    ],
    capacity: [{ agent_type: 'claude', account: null }],
  })
  await page.goto('/en-US/runners?tab=hosts')
  const claude = section(page).getByTestId('host-program-claude')
  const select = claude.getByLabel('Account for Claude Code')
  await expect(select).toHaveValue('')
  await claude.getByRole('button', { name: 'Save account' }).click()
  await expect(claude.getByText('This field is required.')).toBeVisible()
  await select.selectOption('second')
  await claude.getByRole('button', { name: 'Save account' }).click()
  await expect(claude).toContainText('Account: second')
})

test('an account that pays per use gets a budget, and the other budgets stay', async ({ page, request }) => {
  await setUpHost(request, {
    accounts: [
      { name: 'keys', provider: 'claude', billing: 'api' },
      { name: 'older', provider: 'codex', billing: 'api' },
    ],
    capacity: [{ agent_type: 'claude', account: 'keys' }],
    budgets: ['older'],
  })
  await page.goto('/en-US/runners?tab=hosts')
  const claude = section(page).getByTestId('host-program-claude')
  await expect(claude).toContainText('Give the account a daily or a monthly budget.')
  await claude.getByRole('button', { name: 'Save account' }).click()
  await expect(claude.getByText('Enter a daily or a monthly amount.').first()).toBeVisible()
  await claude.getByLabel('Daily budget (USD)').fill('5')
  const saved = page.waitForRequest((r) => r.method() === 'PUT' && r.url().endsWith('/budgets'))
  await claude.getByRole('button', { name: 'Save account' }).click()
  expect((await saved).postDataJSON()).toEqual([
    { account: 'older', daily_usd: null, monthly_usd: 50 },
    { account: 'keys', daily_usd: 5, monthly_usd: null },
  ])
  await expect(claude).toContainText('Account: keys')
  await expect(claude).not.toContainText('Give the account a daily or a monthly budget.')
})

test('a save that stops after the account was added goes on without a second one', async ({
  page,
  request,
}) => {
  await setUpHost(request, { accounts: [], capacity: [{ agent_type: 'claude', account: null }] })
  let fail = true
  await page.route(/\/provider-accounts\/[^/]+\/runners\//, async (route) => {
    if (!fail || route.request().method() !== 'PUT') return route.fallback()
    fail = false
    await route.fulfill({
      status: 500,
      headers: {
        'Access-Control-Allow-Origin': new URL(page.url()).origin,
        'Access-Control-Allow-Credentials': 'true',
      },
      contentType: 'application/problem+json',
      body: JSON.stringify({ type: 'about:blank', title: 'Internal error', status: 500, code: 'internal' }),
    })
  })
  const added: string[] = []
  page.on('request', (r) => {
    if (r.method() === 'POST' && r.url().endsWith('/provider-accounts')) added.push(r.url())
  })
  await page.goto('/en-US/runners?tab=hosts')
  const claude = section(page).getByTestId('host-program-claude')
  await claude.getByLabel('Account name').fill('mine')
  await claude.getByRole('button', { name: 'Save account' }).click()
  await expect(claude.getByRole('alert')).toContainText('The account mine is added. Saving stopped:')
  await expect(claude.getByLabel('Account for Claude Code')).toHaveValue('mine')
  await claude.getByRole('button', { name: 'Save account' }).click()
  await expect(claude).toContainText('Account: mine')
  expect(added).toHaveLength(1)
})

test('the section in German, dark, at phone width fits a long account name', async ({ page, request }) => {
  const long = 'a'.repeat(60)
  await setUpHost(request, {
    accounts: [{ name: long, provider: 'claude' }],
    capacity: [
      { agent_type: 'claude', account: long },
      { agent_type: 'codex', account: null },
    ],
  })
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.setViewportSize({ width: 360, height: 800 })
  await page.goto('/de-DE/runners?tab=hosts')
  const runner = section(page)
  await expect(runner).toContainText(`Konto: ${long}`)
  await expect(runner.getByLabel('Konto für Codex')).toBeVisible()
  const overflow = await runner.evaluate((element) =>
    [element, document.documentElement].map((box) => box.scrollWidth - box.clientWidth),
  )
  expect(overflow).toEqual([0, 0])
  expect(await accessibilityFindings(page, '[data-testid="host-vm-managed"]')).toEqual([])
})

test('two accounts of one program show in German, dark, at phone width, each with its own command', async ({
  page,
  request,
}) => {
  // A name that cannot break, as long as a name may be.
  const second = 'b'.repeat(60)
  await setUpHost(request, {
    accounts: [
      { name: 'team', provider: 'claude' },
      { name: second, provider: 'claude' },
    ],
    capacity: [
      { agent_type: 'claude', account: 'team' },
      { agent_type: 'claude', account: second, further: true },
    ],
  })
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.setViewportSize({ width: 320, height: 800 })
  await page.goto('/de-DE/runners?tab=hosts')
  const runner = section(page)
  const first = runner.getByTestId('host-program-claude-team')
  const further = runner.getByTestId(`host-program-claude-${second}`)
  await expect(first).toContainText('claude auth login')
  await expect(first).not.toContainText('windkraft-runner')
  await expect(further).toContainText(`windkraft-runner sign-in claude ${second}`)
  // With several accounts, the accounts are changed on Providers, not here.
  await expect(first.getByRole('button', { name: 'Konto wechseln' })).toHaveCount(0)
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  )
  expect(overflow).toBeLessThanOrEqual(0)
  expect(await accessibilityFindings(page)).toEqual([])
})

test('a runner too old for a further account is named on Providers, Runners and Hosts', async ({
  page,
  request,
}) => {
  await setUpHost(request, {
    accounts: [
      { name: 'team', provider: 'claude' },
      { name: 'extra', provider: 'claude' },
    ],
    capacity: [
      { agent_type: 'claude', account: 'team' },
      { agent_type: 'claude', account: 'extra', further: true, outdated: true },
    ],
  })
  const text = 'The runner is too old to use this account. Update the runner.'

  await page.goto('/en-US/runners?tab=hosts')
  const further = section(page).getByTestId('host-program-claude-extra')
  await expect(further).toContainText(text)
  await expect(further).not.toContainText('windkraft-runner sign-in')

  await page.goto('/en-US/runners')
  const row = page.getByTestId('runner-program-claude-extra')
  await expect(row).toContainText(text)
  await expect(row.getByRole('button')).toHaveCount(0)

  await page.goto('/en-US/providers')
  const onRunner = page.getByTestId('provider-account-extra').getByTestId('account-runner-workstation')
  await expect(onRunner).toContainText(text)
  await expect(onRunner.getByTestId('sign-in-command-workstation')).toHaveCount(0)
})

test('the only account of a program, with a login of its own, is replaced by the change', async ({
  page,
  request,
}) => {
  await setUpHost(request, {
    accounts: [
      { name: 'left', provider: 'claude' },
      { name: 'next', provider: 'claude' },
    ],
    capacity: [{ agent_type: 'claude', account: 'left', further: true }],
  })
  await page.goto('/en-US/runners?tab=hosts')
  const claude = section(page).getByTestId('host-program-claude')
  await claude.getByRole('button', { name: 'Change account' }).click()
  await claude.getByLabel('Account for Claude Code').selectOption('next')
  await claude.getByRole('button', { name: 'Save account' }).click()
  const replace = page.getByRole('alertdialog', { name: 'Replace the account on workstation?' })
  await replace.getByRole('button', { name: 'Replace account' }).click()
  await expect(claude).toContainText('Account: next')

  await page.goto('/en-US/providers')
  const onRunner = (name: string) =>
    page.getByTestId(`provider-account-${name}`).getByTestId('account-runner-workstation')
  await expect(onRunner('next')).toBeVisible()
  await expect(onRunner('left')).toHaveCount(0)
})

test.describe('managed installation', () => {
  test.use({ liveEvents: true })
  test('one click adds only the missing program on a managed host', async ({ page, request }) => {
    await setUpHost(request, {
      missing: true,
      accounts: [{ name: 'primary', provider: 'codex' }],
      capacity: [{ agent_type: 'codex', account: 'primary' }],
    })
    await page.setViewportSize({ width: 360, height: 800 })
    for (const path of ['runners', 'hosts', 'providers']) {
      await page.goto('/en-US/' + path)
      const install = page.getByRole('button', { name: 'Install Codex' })
      await expect(install).toBeVisible()
      await expect(page.getByText(/Choose Update to install/)).toHaveCount(0)
      await expect(page.getByRole('button', { name: 'Sign in', exact: true })).toHaveCount(0)
      if (path !== 'runners') continue
      // The details do not call a login unknown when its program is missing.
      await page.getByRole('button', { name: /^Actions for / }).click()
      await page.getByRole('menuitem', { name: 'Show details' }).click()
      await expect(page.getByTestId('runner-details')).toBeVisible()
      await expect(page.getByTestId('runner-details').getByTestId(/^sign-in-/)).toHaveCount(0)
    }
    // The page says that the operation runs before the server has it.
    const accepted = () =>
      page.waitForResponse((res) => res.request().method() === 'POST' && res.url().endsWith('/operations'))
    const calls: unknown[] = []
    page.on('request', (req) => {
      if (req.method() === 'POST' && req.url().endsWith('/operations')) calls.push(req.postDataJSON())
    })
    let started = accepted()
    await page.getByRole('button', { name: 'Install Codex' }).press('Enter')
    await started
    await expect(page.getByRole('status').filter({ hasText: 'Host operation in progress' })).toBeVisible()
    expect(calls).toEqual([{ kind: 'setup', setup: { add_agent: 'codex' } }])
    await expect(page.getByRole('dialog')).toHaveCount(0)
    await request.post(`${apiOrigin}/__mock/finish-install?state=failed`)
    await request.post(`${apiOrigin}/__mock/emit/host`)
    await expect(page.getByText('Check the failed step under Hosts, then try again.')).toBeVisible()
    started = accepted()
    await page.getByRole('button', { name: 'Install Codex' }).click()
    await started
    await expect(page.getByRole('status').filter({ hasText: 'Host operation in progress' })).toBeVisible()
    expect(calls).toEqual(Array(2).fill({ kind: 'setup', setup: { add_agent: 'codex' } }))
    await atTheRunner(request, 'finish-install?state=succeeded')
    await request.post(`${apiOrigin}/__mock/emit/host`)
    await expect(page.getByRole('button', { name: 'Install Codex' })).toHaveCount(0)
    await page.getByRole('button', { name: 'Sign in', exact: true }).click()
    await expect(page.getByTestId('sign-in-code')).toBeVisible()
    await atTheRunner(request, 'finish-sign-in')
    await expect(page.getByRole('dialog')).toHaveCount(0)
    await page.goto('/en-US/hosts')
    await expect(section(page).getByTestId('host-runner-verdict')).toHaveText('Ready')
    await section(page).getByRole('button', { name: 'Show details' }).click()
    await expect(section(page)).toContainText('Account: primary')
  })
})
