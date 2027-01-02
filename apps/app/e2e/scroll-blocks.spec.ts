// SPDX-License-Identifier: Elastic-2.0

import type { Locator, Page } from '@playwright/test'
import type { Schemas } from '@windkraft/api-client'
import { accessibilityFindings, apiOrigin, expect, signIn, taskId, test } from './fixtures'

// On a phone, everything wider or taller than its box can be read with the keyboard alone: a command
// wraps, and a block that scrolls takes the focus and has a name.
test.beforeEach(async ({ page, context }) => {
  await signIn(context)
  await page.setViewportSize({ width: 360, height: 740 })
})

const sideways = (box: Locator) => box.evaluate((element) => element.scrollWidth - element.clientWidth)

const longCommand = `claude auth login --config-dir /home/windkraft/${'accounts-'.repeat(12)}end`

/** The command shows in full on several lines, and the scan of `include` finds nothing. */
async function expectWrapped(page: Page, command: Locator, include?: string) {
  await expect(command).toBeVisible()
  expect(await sideways(command)).toBe(0)
  expect(await accessibilityFindings(page, include)).toEqual([])
}

/** The block takes the focus, and an arrow key moves it. */
async function expectKeyboardScroll(block: Locator, direction: 'right' | 'down') {
  await expect(block).toHaveAttribute('tabindex', '0')
  const [size, shown, position, key] =
    direction === 'right'
      ? (['scrollWidth', 'clientWidth', 'scrollLeft', 'ArrowRight'] as const)
      : (['scrollHeight', 'clientHeight', 'scrollTop', 'ArrowDown'] as const)
  expect(
    await block.evaluate((element, [all, visible]) => element[all] - element[visible], [
      size,
      shown,
    ] as const),
  ).toBeGreaterThan(0)
  await block.focus()
  await expect(block).toBeFocused()
  await block.press(key)
  await expect.poll(() => block.evaluate((element, name) => element[name], position)).toBeGreaterThan(0)
}

const lines = (word: string) => Array.from({ length: 60 }, (_, n) => `${word} ${n + 1}`).join('\n')

for (const locale of ['en-US', 'de-DE']) {
  test(`the command that starts a runner wraps, ${locale}`, async ({ page }) => {
    await page.goto(`/${locale}/runners`)
    await page
      .getByRole('button', { name: /^(Actions for|Aktionen für) / })
      .first()
      .click()
    await page.getByRole('menuitem', { name: /^(Show details|Details zeigen)$/ }).click()
    await page.getByTestId('runner-start').getByRole('button').click()
    await expectWrapped(page, page.locator('pre').filter({ hasText: 'runner run --server' }))
  })
}

test('the command in the help for the sign-in wraps', async ({ page }) => {
  await page.route(`${apiOrigin}/v1/runners?*`, async (route) => {
    const response = await route.fetch()
    const body = (await response.json()) as { items: Schemas['Runner'][] }
    const { sign_in } = body.items[0]!.capacity[0]!
    body.items[0]!.capacity[0]!.sign_in = { ...sign_in, state: 'signed_out', ends_at: null }
    body.items[0]!.capacity[0]!.sign_in_command = longCommand
    await route.fulfill({ response, json: body })
  })
  await page.goto('/en-US/runners')
  await page.getByRole('button', { name: 'How to sign in' }).first().click()
  const dialog = page.getByRole('dialog', { name: 'Sign in to Claude Code on workstation' })
  await expect(dialog.getByTestId('sign-in-command')).toHaveText(longCommand)
  const command = dialog.locator('pre').filter({ has: page.getByTestId('sign-in-command') })
  // A grid lets its content widen the dialog instead of the block, so the dialog is measured too.
  expect(await sideways(dialog)).toBe(0)
  await expectWrapped(page, command, '[role="dialog"]')
})

test('the sign-in command of an account wraps', async ({ page }) => {
  const name = `simon-${'max-'.repeat(12)}end`
  await page.goto('/en-US/providers')
  const card = page.getByTestId('provider-claude')
  await card.getByRole('button', { name: /Add account/ }).click()
  const dialog = page.getByRole('dialog', { name: 'Add an account for Claude Code' })
  await dialog.getByLabel('Account name').fill(name)
  await dialog.getByRole('checkbox', { name: 'workstation' }).check()
  await dialog.getByRole('button', { name: 'Add account' }).click()
  await expect(page.getByText('Account added')).toBeVisible()
  await expect(dialog).toHaveCount(0)

  const code = card.getByTestId(`provider-account-${name}`).getByTestId('sign-in-command-workstation')
  await expect(code).toContainText(name)
  // The scan looks at the command alone: the buttons beside it are not what this file is about.
  await expectWrapped(
    page,
    card.locator('pre').filter({ hasText: name }),
    `[data-testid="provider-account-${name}"] pre`,
  )
})

for (const [locale, codeName, tableName] of [
  ['en-US', 'Code', 'Table'],
  ['de-DE', 'Code', 'Tabelle'],
] as const) {
  test(`code and tables of a text scroll with the keyboard, ${locale}`, async ({ page, context }) => {
    const code = 'x'.repeat(200)
    const columns = Array.from({ length: 12 }, (_, n) => `column_${n + 1}`)
    const row = (cells: string[]) => `| ${cells.join(' | ')} |`
    const table = [row(columns), row(columns.map(() => '---')), row(columns)].join('\n')
    const patched = await context.request.patch(`${apiOrigin}/v1/tasks/${taskId(3)}`, {
      data: { description: `\`\`\`\n${code}\n\`\`\`\n\n${table}` },
    })
    expect(patched.ok()).toBe(true)
    await page.goto(`/${locale}/tasks/${taskId(3)}`)
    // The approval holds the text, folded until the person reads all of it.
    await page.getByTestId('respond').getByRole('button', { expanded: false }).click()

    for (const name of [codeName, tableName]) {
      await expectKeyboardScroll(page.getByRole('group', { name, exact: true }), 'right')
    }
    expect(await sideways(page.locator('html'))).toBe(0)
    expect(await accessibilityFindings(page)).toEqual([])
  })
}

test('a long command of a chat card scrolls with the keyboard', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/chat`)
  await page.route(`${apiOrigin}/v1/orchestrator/messages?*`, async (route) => {
    const response = await route.fetch()
    const body = (await response.json()) as { items: Schemas['OrchestratorMessage'][] }
    for (const question of body.items.flatMap((message) => message.questions)) {
      if (question.kind === 'card') question.commands = [lines('echo')]
    }
    await route.fulfill({ response, json: body })
  })
  await page.goto('/en-US/chat')

  const command = page.getByRole('group', { name: 'Command', exact: true })
  await expect(command).toContainText('echo 60')
  await expectKeyboardScroll(command, 'down')
  expect(await accessibilityFindings(page)).toEqual([])
})

test('a long change in the log of the orchestrator scrolls with the keyboard', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/orchestrator`)
  await page.route(
    (url) => url.pathname === '/v1/orchestrator/log',
    async (route) => {
      const response = await route.fetch()
      const body = (await response.json()) as { items: Schemas['OrchestratorLogEntry'][] }
      for (const entry of body.items) {
        if (entry.operation === 'createComment') entry.request = { body: lines('note') }
      }
      await route.fulfill({ response, json: body })
    },
  )
  await page.goto('/en-US/orchestrator')

  const change = page.getByRole('group', { name: 'Comment', exact: true })
  await expect(change).toContainText('note 60')
  await expectKeyboardScroll(change, 'down')
  expect(await accessibilityFindings(page)).toEqual([])
})
