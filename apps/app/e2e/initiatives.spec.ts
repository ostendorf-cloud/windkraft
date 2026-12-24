// SPDX-License-Identifier: Elastic-2.0

import { accessibilityFindings, apiOrigin, expect, expectFormFits, signIn, taskId, test } from './fixtures'
import { initiativeId } from './mock-initiatives'

test.use({ allowStatuses: [404, 409, 422] })

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

/** What the app sent to the initiative endpoints, in order. */
async function sent(request: import('@playwright/test').APIRequestContext) {
  const response = await request.get(`${apiOrigin}/__mock/initiative-requests`)
  return (await response.json()) as { path: string; body: Record<string, unknown> }[]
}

test.describe('initiatives', () => {
  test('the list shows the initiatives and filters by state', async ({ page }) => {
    await page.goto('/en-US/initiatives')
    await expect(page.getByRole('heading', { name: 'Earlier chats', level: 1 })).toBeVisible()
    await expect(page.getByRole('link', { name: /Pay by invoice/ })).toBeVisible()
    await expect(page.getByRole('link', { name: /Export orders/ })).toBeVisible()
    await page.getByLabel('State').selectOption('building')
    await expect(page).toHaveURL(/state=building/)
    await expect(page.getByRole('link', { name: /Dark mode/ })).toBeVisible()
    await expect(page.getByRole('link', { name: /Pay by invoice/ })).toHaveCount(0)
  })

  test('an idea is started and its view opens', async ({ page, request }) => {
    await page.goto('/en-US/initiatives')
    await page.getByRole('button', { name: 'New idea' }).click()
    await page.getByRole('button', { name: 'Start chat' }).click()
    await expect(page.getByText('This field is required.').first()).toBeVisible()
    await page.getByRole('textbox', { name: 'Title' }).fill('Send receipts')
    await page.getByRole('textbox', { name: 'Idea' }).fill('E-mail a receipt after every payment.')
    await page.getByRole('button', { name: 'Start chat' }).click()
    await expect(page.getByRole('heading', { name: 'Send receipts', level: 1 })).toBeVisible()
    await expect(page).toHaveURL(/\/initiatives\/[0-9a-f-]+$/)
    await expect(page.getByText('E-mail a receipt after every payment.')).toBeVisible()
    await expect(page.getByText('The agent is working on the next round.')).toBeVisible()
    expect(await sent(request)).toEqual([
      {
        path: '/v1/initiatives',
        body: { title: 'Send receipts', idea: 'E-mail a receipt after every payment.' },
      },
    ])
  })

  test('a round is answered with a recommendation and "decide yourself"', async ({ page, request }) => {
    await page.goto(`/en-US/initiatives/${initiativeId(1)}`)
    await expect(page.getByRole('heading', { name: 'Pay by invoice', level: 1 })).toBeVisible()
    await page.getByRole('button', { name: 'Send answers' }).click()
    await expect(page.getByText('Choose an option.')).toBeVisible()

    await page.getByRole('button', { name: 'Use this answer' }).first().click()
    await expect(page.getByRole('radio', { name: 'Business customers Recommended' })).toBeChecked()
    // The second question is left to the agent.
    await page.getByLabel('Decide yourself').nth(1).check()
    await page.getByRole('button', { name: 'Send answers' }).click()
    await expect(page.getByText('Answers sent')).toBeVisible()

    const [answer] = await sent(request)
    expect(answer).toEqual({
      path: 'answers',
      body: {
        round: 1,
        answers: [
          { question_id: 'q1', selected: ['Business customers'] },
          { question_id: 'q2', decide_yourself: true },
        ],
      },
    })
    // The answered round moves into the conversation.
    await expect(page.getByText('Left to the agent')).toBeVisible()
    await expect(page.getByText('The agent is working on the next round.')).toBeVisible()
  })

  test('"Decide all open" leaves the open questions to the agent', async ({ page, request }) => {
    await page.goto(`/en-US/initiatives/${initiativeId(1)}`)
    await page.getByRole('button', { name: 'Decide all open' }).click()
    await expect(page.getByText('Answers sent')).toBeVisible()
    const [answer] = await sent(request)
    expect(answer?.body).toMatchObject({ round: 1, decide_all_open: true })
  })

  test('version 1 is approved with its version and hash', async ({ page, request }) => {
    await page.goto(`/en-US/initiatives/${initiativeId(2)}`)
    await expect(page.getByRole('heading', { name: 'Concept, version 1' })).toBeVisible()
    await expect(page.getByText('CSV with a header')).toBeVisible()
    await expect(page.getByText('Left to the agent')).toBeVisible()
    await expect(page.getByText('Refunds')).toBeVisible()
    await page.getByRole('button', { name: 'Approve version 1' }).click()
    await expect(page.getByText('Version approved')).toBeVisible()
    expect(await sent(request)).toEqual([{ path: 'approve', body: { version: 1, sha256: '1'.repeat(64) } }])
    await expect(page.getByRole('button', { name: 'Approve version 1' })).toHaveCount(0)
    await expect(page.getByText('No tasks yet.')).toBeVisible()
  })

  test('changes are requested with a comment', async ({ page, request }) => {
    await page.goto(`/en-US/initiatives/${initiativeId(2)}`)
    await page.getByRole('button', { name: 'Request changes' }).click()
    await page.getByRole('button', { name: 'Send changes' }).click()
    await expect(page.getByText('This field is required.')).toBeVisible()
    await page.getByLabel('What should change?').fill('Leave out the refunds.')
    await page.getByRole('button', { name: 'Send changes' }).click()
    await expect(page.getByText('Changes requested')).toBeVisible()
    expect(await sent(request)).toEqual([
      { path: 'request-changes', body: { version: 1, comment: 'Leave out the refunds.' } },
    ])
    await expect(page.getByText('The agent is working on the next round.')).toBeVisible()
    await expect(page.getByText('Leave out the refunds.')).toBeVisible()
  })

  test('a conflict on approve shows version 2', async ({ page, request }) => {
    await page.goto(`/en-US/initiatives/${initiativeId(2)}`)
    await expect(page.getByRole('heading', { name: 'Concept, version 1' })).toBeVisible()
    await request.post(`${apiOrigin}/__mock/initiative-version/${initiativeId(2)}`)
    await page.getByRole('button', { name: 'Approve version 1' }).click()
    await expect(page.getByText('A newer version exists, it is shown now.').first()).toBeVisible()
    await expect(page.getByRole('heading', { name: 'Concept, version 2' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Approve version 2' })).toBeVisible()
    await expect(page.getByText('Version 2 of the concept.')).toBeVisible()
  })

  test('the approved view lists the tasks of the initiative', async ({ page }) => {
    await page.goto(`/en-US/initiatives/${initiativeId(3)}`)
    await expect(page.getByRole('heading', { name: 'Progress' })).toBeVisible()
    const running = page.getByRole('heading', { name: /Running/ })
    await expect(running).toBeVisible()
    await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toHaveAttribute(
      'href',
      new RegExp(`/tasks/${taskId(1)}$`),
    )
    await expect(page.getByRole('link', { name: /Fix login redirect/ })).toBeVisible()
    await expect(page.getByRole('link', { name: /Ship the release/ })).toBeVisible()
    await expect(page.getByRole('heading', { name: /Waiting \(2\)/ })).toBeVisible()
    // An active task that waits for a person is waiting, not running.
    await expect(page.getByRole('heading', { name: /Running \(1\)/ })).toBeVisible()
    await expect(page.getByRole('link', { name: /Choose the pagination/ })).toBeVisible()
    await expect(page.getByRole('heading', { name: /Done \(1\)/ })).toBeVisible()
    await page.getByRole('button', { name: 'Approved version 1' }).click()
    await expect(page.getByText('Customers pay by invoice.')).toBeVisible()
  })

  test('an initiative is canceled after a confirmation', async ({ page }) => {
    await page.goto(`/en-US/initiatives/${initiativeId(1)}`)
    const main = page.locator('#main')
    await main.getByRole('button', { name: 'Cancel chat' }).click()
    await page.getByRole('button', { name: 'Keep chat' }).click()
    await expect(page.getByRole('alertdialog')).toHaveCount(0)
    await expect(page.getByText('Chat canceled')).toHaveCount(0)
    await main.getByRole('button', { name: 'Cancel chat' }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Cancel chat' }).click()
    await expect(page.getByText('Chat canceled')).toBeVisible()
    await expect(main.getByRole('button', { name: 'Cancel chat' })).toHaveCount(0)
  })

  test('an unknown initiative shows the not found state', async ({ page }) => {
    await page.goto(`/en-US/initiatives/${initiativeId(99)}`)
    await expect(page.getByText('Chat not found')).toBeVisible()
  })

  test.describe('with live events', () => {
    test.use({ liveEvents: true })

    test('the view updates when the agent saves a round', async ({ page, request }) => {
      await page.goto(`/en-US/initiatives/${initiativeId(2)}`)
      await expect(page.getByRole('heading', { name: 'Concept, version 1' })).toBeVisible()
      await expect
        .poll(async () => (await (await request.get(`${apiOrigin}/__mock/streams`)).json()).open)
        .toBeGreaterThan(0)
      await request.post(`${apiOrigin}/__mock/initiative-version/${initiativeId(2)}`)
      await request.post(`${apiOrigin}/__mock/emit/initiative`)
      await expect(page.getByRole('heading', { name: 'Concept, version 2' })).toBeVisible()
    })
  })

  test('the view has no accessibility finding', async ({ page }) => {
    for (const path of [
      '/initiatives',
      `/initiatives/${initiativeId(1)}`,
      `/initiatives/${initiativeId(2)}`,
    ]) {
      await page.goto(`/en-US${path}`)
      await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
      expect(await accessibilityFindings(page)).toEqual([])
    }
  })
})

test.describe('on a phone', () => {
  test.use({ viewport: { width: 390, height: 844 } })

  test('the concept fits the width and the action bar stays in view', async ({ page }) => {
    await page.goto(`/en-US/initiatives/${initiativeId(2)}`)
    await expect(page.getByRole('heading', { name: 'Concept, version 1' })).toBeVisible()
    const noScroll = await page.evaluate(
      () => document.documentElement.scrollWidth <= document.documentElement.clientWidth,
    )
    expect(noScroll).toBe(true)
    const approve = page.getByRole('button', { name: 'Approve version 1' })
    const changes = page.getByRole('button', { name: 'Request changes' })
    await expect(approve).toBeInViewport()
    await expect(changes).toBeInViewport()
    for (const button of [approve, changes]) {
      const box = await button.boundingBox()
      expect(box?.height ?? 0).toBeGreaterThanOrEqual(44)
    }
    await page.mouse.wheel(0, 5000)
    await expect(approve).toBeInViewport()
  })
})

for (const [locale, decideAll] of [
  ['en-US', 'Decide all open'],
  ['de-DE', 'Alle offenen selbst entscheiden lassen'],
] as const) {
  test(`the question form of an initiative fits 320 px, in ${locale}`, async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 740 })
    await page.goto(`/${locale}/initiatives/${initiativeId(1)}`)
    await expectFormFits(page, decideAll)
  })
}
