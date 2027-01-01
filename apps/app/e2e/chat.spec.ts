// SPDX-License-Identifier: Elastic-2.0

import type { APIRequestContext, Page } from '@playwright/test'
import { accessibilityFindings, apiOrigin, chooseFromMenu, expect, signIn, test } from './fixtures'
import { pasted } from './mock-chat.ts'
import { longTitle } from './mock-orchestrator.ts'

test.beforeEach(async ({ page: _page, context }) => {
  await signIn(context)
})

const fill = (request: APIRequestContext, query = '') => request.post(`${apiOrigin}/__mock/chat?${query}`)

const sideways = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)

test('the conversation shows what came of a message, and pasted HTML as text', async ({ page, request }) => {
  await fill(request)
  await page.goto('/en-US')
  await page
    .getByRole('navigation', { name: 'Main navigation' })
    .getByRole('link', { name: 'Chat', exact: true })
    .click()
  await expect(page).toHaveURL(/\/en-US\/chat$/)
  await expect(page.getByRole('heading', { name: 'Chat', level: 1 })).toBeVisible()
  await expect(page.getByTestId('chat-state')).toContainText('The orchestrator waits.')
  await expect(page.getByTestId('chat-day-line')).toContainText('6 plans approved, 2 questions answered')
  await expect(page.getByText(pasted).first()).toBeVisible()
  await expect(page.locator('img[src="x"]')).toHaveCount(0)
  await expect(page.locator('b', { hasText: 'pasted output' })).toHaveCount(0)
  const came = page.getByRole('list', { name: 'What came of it' })
  await expect(came).toContainText('The task is already finished.')
  await expect(came.getByRole('link', { name: `#1 ${longTitle}` })).toBeVisible()
  expect(await accessibilityFindings(page)).toEqual([])

  await came.getByRole('button', { name: 'Take back action' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: 'Take back action' }).click()
  await expect(dialog).toHaveCount(0)
  await expect(page.getByText('Action taken back')).toBeVisible()

  await page.getByRole('button', { name: 'What did you mean?' }).click()
  await page.getByRole('textbox', { name: 'What did you mean?' }).fill('Only the CSV export.')
  await page.getByRole('button', { name: 'Send', exact: true }).first().click()
  await expect(page.getByText('Corrects an earlier message')).toBeVisible()
  await expect(page.getByText('Only the CSV export.')).toBeVisible()
})

test('a person writes, sees the message at the end, loads older ones and searches', async ({
  page,
  request,
}) => {
  await fill(request, 'older&long')
  await page.goto('/en-US/chat')
  // The page opens at the newest message, with the field below it.
  await expect(page.getByRole('textbox', { name: 'What should happen?' })).toBeInViewport()
  await expect(page.getByText('Only the start shows. The message has 5,000 characters.')).toBeVisible()
  await page.getByRole('button', { name: 'Show the whole message' }).click()
  await expect(page.getByText('and the whole end')).toBeVisible()
  await expect(page.getByText('Old message 3')).toHaveCount(0)
  await page.getByRole('button', { name: 'Load older messages' }).click()
  await expect(page.getByText('Old message 3')).toBeVisible()

  const field = page.getByRole('textbox', { name: 'What should happen?' })
  await field.fill('Add a dark mode.')
  await field.press('Control+Enter')
  await expect(field).toHaveValue('')
  await expect(page.getByRole('article').last()).toContainText('Add a dark mode.')

  await page.getByRole('searchbox', { name: 'Search the messages' }).fill('dark mode')
  await page.getByRole('button', { name: 'Search' }).click()
  await expect(page).toHaveURL(/q=dark/)
  await expect(page.getByRole('article')).toHaveCount(1)
  await page.reload()
  await expect(page.getByRole('article')).toHaveCount(1)
  await page.getByRole('searchbox').fill('nothing at all')
  await page.getByRole('button', { name: 'Search' }).click()
  await expect(page.getByText('No message matches')).toBeVisible()
})

test.describe('a refused answer', () => {
  test.use({ allowStatuses: [409] })

  test('a question shows what each option does, keeps a refusal visible and takes the pick', async ({
    page,
    request,
  }) => {
    await fill(request)
    await page.goto('/en-US/chat')
    const question = page.getByRole('region', { name: 'Which plan goes first?' })
    await expect(question.getByRole('listitem').filter({ hasText: 'Both now' }).first()).toContainText(
      '#3 Update the changelog: Approve',
    )
    await expect(question).toContainText('Recommended')
    await expect(question).toContainText('Ship the export?: Yes')
    await expect(question).toContainText('q2: Decide yourself')
    await request.post(`${apiOrigin}/__mock/chat-refuse`)
    const pick = question.getByRole('button', { name: 'Pick this option' }).first()
    await pick.click()
    await expect(question.getByRole('alert')).toContainText('The question is not open any more.')
    await pick.click()
    await expect(question).toContainText('Answered by')
    await expect(question).toContainText('(applied)')
    await expect(question.getByRole('button', { name: 'Pick this option' })).toHaveCount(0)

    const card = page.getByRole('region', { name: 'Check the disk' })
    await expect(card).toContainText('df -h /var/lib/windkraft')
    expect((await card.getByRole('textbox', { name: 'Output' }).boundingBox())!.width).toBeLessThanOrEqual(
      720,
    )
    await expect(card).toContainText(pasted)
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write'])
    await card.getByRole('button', { name: 'Copy command' }).first().click()
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe('df -h /var/lib/windkraft')
    await card.getByRole('textbox', { name: 'Output' }).fill('42G free')
    await card.getByRole('button', { name: 'Send output' }).click()
    await expect(card).toContainText('Answered')
  })
})

test('the state line says what the orchestrator does', async ({ page, request }) => {
  const state = page.getByTestId('chat-state')
  await fill(request, 'state=working')
  await page.goto('/en-US/chat')
  await expect(state).toContainText('The orchestrator works.')
  await fill(request, 'state=limit')
  await page.reload()
  await expect(state).toContainText('The daily cost limit is reached.')
  for (const [session, text] of [
    ['working', /has worked on what is new since .*2026/],
    ['waiting', 'A session outside of Windkraft waits for events.'],
    ['none', 'No session outside of Windkraft has waited since'],
  ]) {
    await fill(request, `mode=external&session=${session}`)
    await page.reload()
    await expect(state).toContainText(text!)
  }
  await expect(page.getByText('windkraft orchestrator wait')).toBeVisible()
  await expect(page.getByRole('link', { name: 'How to set it up' })).toHaveAttribute(
    'href',
    /let-an-orchestrator-act/,
  )
  await fill(request, 'state=failed')
  await page.reload()
  await expect(state).toContainText('The last turn failed.')
  await expect(page.getByText('The result was invalid.')).toBeVisible()
  await page.getByText('1 event failed 3 times and is closed').click()
  await expect(page.getByText('A message was not read.')).toBeVisible()
  const retried = page.waitForRequest((r) => r.url().endsWith('/retry') && r.method() === 'POST')
  await state.getByRole('button', { name: 'Try again' }).click()
  await retried
  await fill(request, 'mode=off')
  await page.reload()
  await expect(state).toContainText('The orchestrator is off.')
  // The state above the chat and the text field both lead to the card.
  for (const link of [
    state.getByRole('link', { name: 'Open the settings' }),
    page.locator('form').getByRole('link', { name: 'Open the settings' }),
  ])
    await expect(link).toHaveAttribute('href', '/en-US/settings?tab=orchestrator#orchestrator')
  await expect(page.getByRole('button', { name: 'What did you mean?' })).toHaveCount(0)
})

test('with the orchestrator off a question offers only a pick that changes a task', async ({
  page,
  request,
}) => {
  await fill(request, 'mode=off')
  await page.goto('/en-US/chat')
  const question = page.getByRole('region', { name: 'Which plan goes first?' })
  await expect(question).toContainText('The orchestrator is off, so it reads no answer.')
  await expect(question.getByRole('textbox')).toHaveCount(0)
  await expect(question.getByRole('button', { name: 'Pick this option' }).first()).toBeVisible()
  const card = page.getByRole('region', { name: 'Check the disk' })
  await expect(card.getByRole('button', { name: 'Send output' })).toHaveCount(0)
})

test('without a message the page says what to do', async ({ page, request }) => {
  await fill(request, 'empty')
  await page.goto('/en-US/chat')
  await expect(page.getByText('No message yet')).toBeVisible()
  await page.getByRole('button', { name: 'Notes' }).click()
  await expect(page.getByText('No turn yet')).toBeVisible()
  expect(await accessibilityFindings(page)).toEqual([])
})

test('a round of several models shows its state under the message and its answer', async ({
  page,
  request,
}) => {
  const came = page.getByRole('list', { name: 'What came of it' })
  for (const [state, text] of [
    ['proposed', 'Waits for you'],
    ['running', 'Running'],
    ['failed', 'Failed'],
    ['taken_back', 'Taken back'],
    ['done', 'Done'],
  ]) {
    await fill(request, `discuss=${state}`)
    await page.goto('/en-US/chat')
    await expect(came).toContainText('Ask several models')
    await expect(came).toContainText(text!)
    await expect(came.getByRole('link', { name: `#1 ${longTitle}` })).toBeVisible()
  }
  await expect(page.getByRole('link', { name: longTitle, exact: true })).toHaveAttribute(
    'href',
    'https://example.com/tasks/1',
  )
  await expect(page.getByText(pasted)).toBeVisible()
  await expect(page.locator('img[src="x"]')).toHaveCount(0)
  expect(await accessibilityFindings(page)).toEqual([])

  await page.setViewportSize({ width: 360, height: 740 })
  await page.goto('/de-DE/chat')
  await expect(page.getByRole('list', { name: 'Was daraus wurde' })).toContainText('Fertig')
  expect(await sideways(page)).toBe(0)
})

test('the notes show each turn and the change to the ones before', async ({ page, request }) => {
  await fill(request)
  await page.goto('/en-US/chat?view=notes')
  const newest = page.getByRole('article').first()
  await expect(newest).toContainText('The release waits.')
  await expect(newest.getByRole('listitem').filter({ hasText: 'Ask about' })).toContainText('New')
  await newest.getByText('Show the change to the notes before').click()
  await expect(newest.locator('[data-kind="added"]')).toContainText('The release waits.')
  expect(await accessibilityFindings(page)).toEqual([])
})

for (const scheme of ['light', 'dark'] as const) {
  test(`a session that is gone fits a phone in both languages, in the ${scheme} theme`, async ({
    page,
    request,
  }) => {
    await fill(request, 'mode=external&session=none&interrupted')
    await page.emulateMedia({ colorScheme: scheme })
    await page.setViewportSize({ width: 360, height: 740 })
    for (const [locale, gone, notes, interrupted] of [
      ['en-US', 'No session outside of Windkraft has waited since', 'Notes', 'Interrupted'],
      ['de-DE', 'wartet keine Sitzung außerhalb von Windkraft', 'Notizen', 'Unterbrochen'],
    ]) {
      await page.goto(`/${locale}/chat`)
      await expect(page.getByTestId('chat-state')).toContainText(gone!)
      expect(await sideways(page)).toBe(0)
      expect(await accessibilityFindings(page)).toEqual([])
      await page.getByRole('button', { name: notes!, exact: true }).click()
      await expect(page.getByRole('article').first()).toContainText(interrupted!)
      expect(await sideways(page)).toBe(0)
    }
    await fill(request, 'mode=external&session=working')
    await page.goto('/de-DE/chat')
    await expect(page.getByTestId('chat-state')).toContainText(
      /bearbeitet seit .*2026.*, was neu hinzugekommen ist/,
    )
    expect(await sideways(page)).toBe(0)
  })

  test(`the chat fits a phone in both languages, in the ${scheme} theme`, async ({ page, request }) => {
    await fill(request, 'state=failed')
    await page.emulateMedia({ colorScheme: scheme })
    await page.setViewportSize({ width: 360, height: 740 })
    for (const [locale, came, notes] of [
      ['en-US', 'What came of it', 'Notes'],
      ['de-DE', 'Was daraus wurde', 'Notizen'],
    ]) {
      await page.goto(`/${locale}/chat`)
      await expect(page.locator('html')).toHaveClass(scheme === 'dark' ? /dark/ : /^(?!.*dark)/)
      await expect(page.getByRole('list', { name: came })).toBeVisible()
      expect(await sideways(page)).toBe(0)
      expect(await accessibilityFindings(page)).toEqual([])
      await page.getByRole('button', { name: notes, exact: true }).click()
      await expect(page.getByRole('article').first()).toBeVisible()
      expect(await sideways(page)).toBe(0)
    }
  })
}

test('with the orchestrator off the start page creates a task in the project', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/orchestrator-off`)
  await page.goto('/en-US')
  const field = page.getByRole('textbox', { name: 'What should happen?' })
  await expect(page.getByText('Your text becomes a task in the project you pick.')).toBeVisible()
  await field.fill(`${'x'.repeat(250)}\nMore about it.`)
  const project = page.getByLabel('Project', { exact: true })
  await project.selectOption({ index: 1 })
  const created = page.waitForRequest((r) => r.url().endsWith('/v1/tasks') && r.method() === 'POST')
  await page.getByRole('button', { name: 'Create task' }).first().click()
  const body = (await created).postDataJSON()
  expect(body.title).toBe('x'.repeat(200))
  expect(body.description).toBe(`${'x'.repeat(250)}\nMore about it.`)
  await expect(page.getByText(/Task \d+ created/)).toBeVisible()
  await expect(field).toHaveValue('')
})

test('with the orchestrator on the start page writes into the conversation', async ({ page, request }) => {
  await fill(request, 'empty')
  await page.goto('/en-US')
  await page.getByRole('textbox', { name: 'What should happen?' }).fill('Look at the export.')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await page.getByRole('link', { name: 'Show the chat' }).click()
  await expect(page.getByRole('article')).toContainText('Look at the export.')
})

test.describe('the settings of the turns', () => {
  // The mock has no webhook, so the page logs its 404. A refused rule answers 409.
  test.use({ allowStatuses: [404, 409] })

  test('a person switches to built in, sets the models and the limit', async ({ page }) => {
    await page.goto('/en-US/settings?tab=orchestrator')
    await page.getByLabel('Mode', { exact: true }).selectOption('built-in')
    await expect(page.getByLabel('Mode', { exact: true })).toHaveValue('built-in')
    const form = page.getByRole('form', { name: 'Models' })
    await form.getByRole('switch', { name: 'Own choice for the small model' }).click()
    await form.getByLabel('Model', { exact: true }).fill('haiku')
    await page.getByLabel('Daily limit in USD').fill('-1')
    await page.getByLabel('Daily limit in USD').blur()
    await expect(page.getByLabel('Daily limit in USD')).toHaveAttribute('aria-invalid', 'true')
    await page.getByLabel('Daily limit in USD').fill('12.5')
    const saved = page.waitForRequest(
      (r) =>
        r.url().endsWith('/v1/orchestrator') &&
        r.method() === 'PATCH' &&
        'daily_limit_usd' in r.postDataJSON(),
    )
    await page.getByLabel('Daily limit in USD').blur()
    expect((await saved).postDataJSON()).toEqual({
      daily_limit_usd: 12.5,
    })
    await page.reload()
    await expect(page.getByLabel('Daily limit in USD')).toHaveValue('12.5')
    await expect(form.getByLabel('Model', { exact: true })).toHaveValue('haiku')

    const limit = page.getByLabel('Daily limit in USD')
    const writes: unknown[] = []
    page.on('request', (r) => {
      if (
        r.url().endsWith('/v1/orchestrator') &&
        r.method() === 'PATCH' &&
        'daily_limit_usd' in r.postDataJSON()
      )
        writes.push(r.postDataJSON())
    })
    for (const key of ['Tab', 'Enter']) {
      await limit.selectText()
      await limit.pressSequentially('1e')
      await limit.press(key)
      await expect(limit).toHaveAttribute('aria-invalid', 'true')
      await expect(limit).toHaveAccessibleDescription(/The format is not valid/)
      expect(writes).toEqual([])
      if (key === 'Tab') {
        await page.reload()
        await expect(limit).toHaveValue('12.5')
        expect(writes).toEqual([])
      }
    }
    await limit.selectText()
    await limit.pressSequentially('15')
    await expect(limit).toHaveAttribute('aria-invalid', 'false')
    await limit.press('Tab')
    await expect.poll(() => writes).toEqual([{ daily_limit_usd: 15 }])
    await page.reload()
    await expect(limit).toHaveValue('15')
    await limit.clear()
    await limit.press('Tab')
    await expect.poll(() => writes).toEqual([{ daily_limit_usd: 15 }, { daily_limit_usd: null }])
    await page.reload()
    await expect(limit).toHaveValue('')
    await limit.pressSequentially('1e')
    await limit.press('Tab')
    await expect(limit).toHaveAccessibleDescription(/The format is not valid/)
    expect(writes).toHaveLength(2)
  })

  test('clearing an unreadable daily limit saves no limit once', async ({ page }) => {
    await page.goto('/en-US/settings?tab=orchestrator')
    const limit = page.getByLabel('Daily limit in USD')
    await limit.fill('12.5')
    await limit.press('Tab')
    await expect(page.getByText('Orchestrator saved')).toBeVisible()
    await page.reload()
    await expect(limit).toHaveValue('12.5')
    const writes: unknown[] = []
    page.on('request', (r) => {
      if (r.url().endsWith('/v1/orchestrator') && r.method() === 'PATCH') writes.push(r.postDataJSON())
    })
    await limit.focus()
    await limit.press('Tab')
    await limit.selectText()
    await limit.pressSequentially('1e')
    await limit.press('Tab')
    await expect(limit).toHaveAttribute('aria-invalid', 'true')
    // The typed text stays in the field, so that it can be corrected or cleared.
    expect(await limit.evaluate((input: HTMLInputElement) => input.validity.badInput)).toBe(true)
    expect(writes).toEqual([])
    await limit.press('ControlOrMeta+a')
    await limit.press('Delete')
    await expect(limit).toHaveAttribute('aria-invalid', 'false')
    await limit.press('Tab')
    await expect.poll(() => writes).toEqual([{ daily_limit_usd: null }])
    await page.reload()
    await expect(limit).toHaveValue('')
    expect(writes).toHaveLength(1)
  })

  test('a person adds, changes, turns off and deletes rules', async ({ page, request }) => {
    await request.post(`${apiOrigin}/__mock/rules`)
    await page.setViewportSize({ width: 360, height: 740 })
    await page.goto('/en-US/settings?tab=orchestrator')
    const rules = page.getByRole('region', { name: 'Your rules' })
    await expect(rules.getByRole('listitem')).toHaveCount(2)
    await expect(rules.getByText(longTitle)).toBeVisible()
    expect(await sideways(page)).toBe(0)

    await request.post(`${apiOrigin}/__mock/chat-refuse`)
    await rules.getByRole('switch').last().click()
    await expect(rules.getByRole('alert')).toContainText('The rule was not saved')
    await expect(rules.getByRole('switch').last()).not.toBeChecked()

    await rules.getByRole('button', { name: 'Add rule' }).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByLabel('Rule').fill('Never stop a run at night.')
    await dialog.getByRole('button', { name: 'Save rule' }).click()
    await expect(dialog).toHaveCount(0)
    await expect(rules.getByRole('listitem')).toHaveCount(3)

    await rules.getByRole('button', { name: 'Add rule' }).click()
    await dialog.getByLabel('Rule').fill('One too many.')
    await dialog.getByRole('button', { name: 'Save rule' }).click()
    await expect(dialog.getByRole('alert')).toContainText('The rule was not saved')
    await expect(dialog.getByLabel('Rule')).toHaveValue('One too many.')
    await page.keyboard.press('Escape')

    await chooseFromMenu(rules.getByRole('listitem').first(), 'Change rule')
    await dialog.getByLabel('Rule').fill('Ask before you cancel.')
    await dialog.getByRole('button', { name: 'Save rule' }).click()
    await expect(rules.getByText('Ask before you cancel.', { exact: true })).toBeVisible()

    await chooseFromMenu(rules.getByRole('listitem').first(), 'Delete rule')
    await page.getByRole('alertdialog').getByRole('button', { name: 'Delete rule' }).click()
    await expect(rules.getByRole('listitem')).toHaveCount(2)
    expect(await accessibilityFindings(page)).toEqual([])
  })

  test('a person adds several rules at once and exports them', async ({ page, request }) => {
    await request.post(`${apiOrigin}/__mock/rules`)
    await page.goto('/en-US/settings?tab=orchestrator')
    const rules = page.getByRole('region', { name: 'Your rules' })
    await expect(rules.getByRole('listitem')).toHaveCount(2)
    const sent: unknown[] = []
    page.on('request', (r) => {
      if (r.url().endsWith('/v1/orchestrator/rules/import') && r.method() === 'POST')
        sent.push(r.postDataJSON())
    })

    await rules.getByRole('button', { name: 'Add several rules' }).click()
    const dialog = page.getByRole('dialog')
    const field = dialog.getByLabel('Rules', { exact: true })
    const pasted = [
      '- Never stop a run at night.',
      'Ask before you cancel a task.',
      '',
      '## git@github.com:example/unknown.git',
      '- Releases wait for a person.',
    ]
    await field.fill(pasted.join('\n'))
    const lines = dialog.getByRole('list', { name: 'Lines of the text' }).getByRole('listitem')
    await expect(lines).toHaveCount(4)
    await expect(lines.nth(0)).toContainText('All projects')
    await expect(lines.nth(0)).toContainText('26 of 500 characters')
    await expect(lines.nth(1)).toContainText('Already there')
    await expect(lines.nth(2)).toContainText('Unknown project')
    await expect(dialog.getByTestId('rules-sum')).toContainText('1 new rule')
    await dialog.getByRole('button', { name: 'Save rules' }).click()
    await expect(dialog.getByRole('alert')).toContainText('Correct line 4: Unknown project.')
    await expect(field).toHaveValue(pasted.join('\n'))
    expect(sent).toEqual([])

    pasted[3] = '## https://github.com/Example/shop-api'
    await field.fill(pasted.join('\n'))
    await expect(lines).toHaveCount(3)
    await expect(lines.nth(2)).toContainText('shop-api')
    await expect(dialog.getByTestId('rules-sum')).toContainText('2 new rules')
    await expect(dialog.getByTestId('rules-sum')).toContainText('of 16,000 bytes')
    expect(await accessibilityFindings(page)).toEqual([])
    await dialog.getByRole('button', { name: 'Save rules' }).click()
    await expect(dialog).toHaveCount(0)
    await expect(page.getByText('2 rules added')).toBeVisible()
    await expect(rules.getByRole('listitem')).toHaveCount(4)
    expect(sent).toHaveLength(1)

    await rules.getByRole('button', { name: 'Export', exact: true }).click()
    const text = [
      '- Ask before you cancel a task.',
      '- Never stop a run at night.',
      '',
      '## git@github.com:example/shop-api.git',
      '- Releases wait for a person.',
      '',
    ].join('\n')
    expect(await dialog.getByTestId('rules-export').textContent()).toBe(text)
    const download = page.waitForEvent('download')
    await dialog.getByRole('button', { name: 'Download' }).click()
    expect((await download).suggestedFilename()).toBe('orchestrator-rules.txt')
    expect(await accessibilityFindings(page)).toEqual([])
    await page.keyboard.press('Escape')
    await expect(rules.getByRole('button', { name: 'Export', exact: true })).toBeFocused()

    // What was exported is all there already.
    await rules.getByRole('button', { name: 'Add several rules' }).click()
    await field.fill(text)
    await expect(lines.filter({ hasText: 'Already there' })).toHaveCount(3)
    await dialog.getByRole('button', { name: 'Save rules' }).click()
    await expect(dialog.getByRole('alert')).toContainText('There is no new rule to save.')
  })

  test.describe('when the projects do not load', () => {
    // 404 is what the block around allows: the settings ask for things the mock does not have.
    test.use({ allowStatuses: [404, 500] })

    test('rules are not read while the projects did not load', async ({ page, request }) => {
      await request.post(`${apiOrigin}/__mock/rules`)
      let fails = true
      await page.route(/\/v1\/projects\?.*archived=true/, (route) =>
        fails
          ? route.fulfill({
              status: 500,
              headers: {
                'access-control-allow-origin': route.request().headers().origin ?? '*',
                'access-control-allow-credentials': 'true',
              },
            })
          : route.fallback(),
      )
      await page.goto('/en-US/settings?tab=orchestrator')
      await page.getByRole('button', { name: 'Add several rules' }).click()
      const dialog = page.getByRole('dialog')
      const pasted = '## git@github.com:example/shop-api.git\n- Releases wait for a person.'
      await dialog.getByLabel('Rules', { exact: true }).fill(pasted)
      const retry = dialog.getByRole('button', { name: 'Try again' })
      await expect(retry).toBeVisible()
      await expect(dialog.getByRole('list', { name: 'Lines of the text' })).toHaveCount(0)
      await expect(dialog.getByText('Unknown project')).toHaveCount(0)
      await dialog.getByRole('button', { name: 'Save rules' }).click()
      await expect(dialog.getByText('not loaded yet')).toBeVisible()

      fails = false
      await retry.click()
      await expect(dialog.getByRole('list', { name: 'Lines of the text' }).getByRole('listitem')).toHaveCount(
        1,
      )
      await expect(dialog.getByTestId('rules-sum')).toContainText('1 new rule')
      await expect(dialog.getByLabel('Rules', { exact: true })).toHaveValue(pasted)
    })
  })

  for (const scheme of ['light', 'dark'] as const) {
    for (const [locale, open, name, preview, exportName] of [
      ['en-US', 'Add several rules', 'Rules', 'Lines of the text', 'Export'],
      ['de-DE', 'Mehrere Regeln anlegen', 'Regeln', 'Zeilen des Textes', 'Exportieren'],
    ] as const) {
      test(`the rules dialogs fit a phone, ${locale} ${scheme}`, async ({ page, request }) => {
        await request.post(`${apiOrigin}/__mock/rules`)
        await page.emulateMedia({ colorScheme: scheme })
        await page.setViewportSize({ width: 360, height: 740 })
        await page.goto(`/${locale}/settings?tab=orchestrator`)
        await page.getByRole('button', { name: open }).click()
        const dialog = page.getByRole('dialog')
        await dialog.getByLabel(name, { exact: true }).fill(`${longTitle}\n${'x'.repeat(501)}`)
        await expect(dialog.getByRole('list', { name: preview }).getByRole('listitem')).toHaveCount(2)
        expect(await sideways(page)).toBe(0)
        expect(await dialog.evaluate((d) => d.scrollWidth - d.clientWidth)).toBe(0)
        expect(await accessibilityFindings(page)).toEqual([])
        await page.keyboard.press('Escape')
        await page.getByRole('button', { name: exportName, exact: true }).click()
        await expect(dialog.getByTestId('rules-export')).toContainText('- ')
        expect(await dialog.evaluate((d) => d.scrollWidth - d.clientWidth)).toBe(0)
        expect(await accessibilityFindings(page)).toEqual([])
      })
    }
  }
})
