// SPDX-License-Identifier: Elastic-2.0

import type { components } from '@windkraft/api-client'
import type { Page } from '@playwright/test'
import { accessibilityFindings, expect, sentSettings, signIn, taskId, test } from './fixtures'

type Schemas = components['schemas']
type Round = Schemas['OpinionRound']

test.beforeEach(async ({ page: _page, context }) => {
  await signIn(context)
})

const long = 'vendor/a-very-long-model-name-without-any-place-to-break-it-anywhere-at-all:latest'

const opinion = (number: number, more: Partial<Schemas['Opinion']> = {}): Schemas['Opinion'] => ({
  number,
  run: { provider: 'claude', model: number === 1 ? long : 'sonnet' },
  state: 'succeeded',
  left_out: null,
  text: 'I would do it. <script>window.__opinion = 1</script><img src=x onerror="window.__opinion = 1">',
  detail: null,
  reaction_run: null,
  session_id: null,
  cost_usd: 0.5,
  ...more,
})

const round = (more: Partial<Round> = {}): Round => ({
  id: '0192f0a0-0000-7000-8000-000000009001',
  task_id: taskId(1),
  state: 'done',
  stage: 'recommendation',
  for_approval: false,
  requested_by: { id: taskId(900), github_login: 'octocat', name: 'Mona Lisa', avatar_url: '' },
  by_orchestrator: false,
  opinions: [
    opinion(1, { reaction_run: { state: 'running', left_out: null, detail: null } }),
    opinion(2, { reaction_run: { state: 'left_out', left_out: 'stopped', detail: null } }),
    opinion(3, { state: 'left_out', left_out: 'limit', text: null, detail: 'Every account is at a limit.' }),
  ],
  agreed: ['Answer `429`.'],
  disputed: [
    {
      id: 'p1',
      statement: `It needs a setting for ${long}.`,
      positions: [
        { number: 1, position: 'A fixed number is enough.', reaction: 'disagree', reason: 'Load differs.' },
        { number: 2, position: 'Every installation needs its own.', reaction: null, reason: null },
      ],
    },
  ],
  recommendation: 'Make it a setting.',
  decision: 'Whether to start now.',
  summary_runs: [
    { kind: 'summary', state: 'succeeded', left_out: null, detail: null, session_id: null, cost_usd: 0.25 },
  ],
  cost_usd: 1.25,
  failure_detail: null,
  created_at: '2026-12-20T10:00:00Z',
  finished_at: '2026-12-20T10:10:00Z',
  ...more,
})

async function answer(page: Page, rounds: Round[]) {
  await page.route(/\/v1\/tasks\/[^/]+\/opinions/, (route) =>
    route.fulfill({
      json: { items: rounds, next_cursor: null },
      headers: {
        'access-control-allow-origin': process.env.E2E_APP_ORIGIN!,
        'access-control-allow-credentials': 'true',
      },
    }),
  )
}

test('a round is started with two models and shows as running', async ({ page }) => {
  await page.goto(`/en-US/tasks/${taskId(1)}`)
  const section = page.getByTestId('task-opinions')
  await expect(section).toContainText('No model was asked about this task yet.')
  await section.getByRole('button', { name: 'Ask several models' }).click()

  const dialog = page.getByRole('dialog')
  await expect(dialog.getByRole('link', { name: 'Open settings' })).toHaveAttribute(
    'href',
    '/en-US/settings?tab=work#opinions',
  )
  await expect(dialog.getByRole('group')).toHaveCount(0)
  await dialog.getByRole('button', { name: 'Add model' }).click()
  await dialog.getByRole('button', { name: 'Start the round' }).click()
  await expect(dialog.getByRole('alert')).toHaveText('Choose at least 2 models.')
  await dialog.getByRole('button', { name: 'Add model' }).click()
  await dialog.getByRole('button', { name: 'Start the round' }).click()
  await expect(dialog.getByRole('alert')).toHaveText('Two models are the same. Change or remove one.')
  await dialog.getByRole('group', { name: 'Model 2' }).getByLabel('Model', { exact: true }).fill('opus')
  await expect(dialog.getByTestId('opinion-price')).toContainText('2 models: 3 runs, up to 6')
  await dialog.getByRole('button', { name: 'Start the round' }).click()
  await expect(dialog).toBeHidden()

  await expect(section).toContainText('The models are giving their views')
  await expect(section.getByTestId('opinion-models').getByRole('listitem')).toHaveCount(2)
  await expect(section.getByRole('button', { name: 'Ask several models' })).toBeDisabled()
})

test.describe('the models of the settings', () => {
  // The settings page asks for a webhook the person does not have yet.
  test.use({ allowStatuses: [404] })

  test('are saved alone', async ({ page }) => {
    await page.goto('/en-US/settings?tab=work')
    const add = page.locator('#opinions').getByRole('button', { name: 'Add model' })
    await add.click()
    await add.click()
    const model = page
      .locator('#opinions')
      .getByRole('group', { name: 'Model 2' })
      .getByLabel('Model', { exact: true })
    await model.fill('opus')
    expect(await sentSettings(page, () => model.blur())).toEqual(['opinion_runs'])
  })
})

test('a finished round shows the dispute, the recommendation and who was left out', async ({ page }) => {
  await answer(page, [round()])
  await page.goto(`/en-US/tasks/${taskId(1)}`)
  const section = page.getByTestId('task-opinions')
  await expect(section.getByTestId('opinion-disputed')).toContainText('It needs a setting')
  await expect(section.getByTestId('opinion-disputed')).toContainText('Disagrees')
  await expect(section.getByTestId('opinion-agreed')).toContainText('Answer 429.')
  await expect(section.getByTestId('opinion-agreed').locator('code')).toHaveText('429')
  await expect(section.getByTestId('opinion-models')).toContainText('Its run was stopped.')
  await expect(section.getByTestId('opinion-recommendation')).toContainText('Make it a setting.')
  await expect(section.getByTestId('opinion-decision')).toContainText('Whether to start now.')
  await expect(section.getByTestId('opinion-models')).toContainText('Its accounts are at a limit.')
  await expect(section).toContainText('cost approx. $1.25')

  // The text of a model is shown as text and runs nothing.
  await section.getByText('Full opinion').first().click()
  await expect(section.getByText('I would do it.').first()).toBeVisible()
  expect(await page.evaluate(() => (window as unknown as { __opinion?: number }).__opinion)).toBeUndefined()

  expect(await accessibilityFindings(page, '[data-testid="task-opinions"]')).toEqual([])
})

test('a failed round names the reason and older rounds are folded', async ({ page }) => {
  await answer(page, [
    round({ state: 'failed', failure_detail: 'Fewer than two models gave an opinion.' }),
    round({ id: '0192f0a0-0000-7000-8000-000000009000' }),
  ])
  await page.goto(`/en-US/tasks/${taskId(1)}`)
  const section = page.getByTestId('task-opinions')
  await expect(section.getByRole('alert')).toContainText('Fewer than two models gave an opinion.')
  await expect(section.getByTestId('opinion-decision')).toHaveCount(2)
  await expect(section.getByTestId('opinion-decision').last()).toBeHidden()
  await section.getByText('Round of').click()
  await expect(section.getByTestId('opinion-decision').last()).toBeVisible()
})

test('a summary that waited for a paused runner names the pause in both languages', async ({ page }) => {
  await answer(page, [
    round({
      state: 'failed',
      stage: 'summary',
      summary_runs: [
        {
          kind: 'summary',
          state: 'left_out',
          left_out: 'runner_paused',
          detail: null,
          session_id: null,
          cost_usd: null,
        },
      ],
    }),
  ])
  await page.goto(`/en-US/tasks/${taskId(1)}`)
  const section = page.getByTestId('task-opinions')
  await expect(section).toContainText('The runner that could run it is paused or outside its hours.')
  await page.goto(`/de-DE/tasks/${taskId(1)}`)
  await expect(section).toContainText(
    'Der Runner, der es ausführen könnte, ist pausiert oder außerhalb seiner Zeiten.',
  )
})

test('a canceled round of the orchestrator says who asked, in both languages', async ({ page }) => {
  await answer(page, [
    round({
      state: 'canceled',
      stage: 'opinions',
      requested_by: null,
      by_orchestrator: true,
      opinions: [opinion(1, { state: 'canceled', text: null }), opinion(2)],
    }),
  ])
  await page.goto(`/en-US/tasks/${taskId(1)}`)
  const section = page.getByTestId('task-opinions')
  await expect(section.getByRole('status')).toContainText('Canceled')
  await expect(section.getByRole('status')).toContainText('asked by the orchestrator on')
  await expect(section.getByTestId('opinion-models')).toContainText('Canceled')
  await page.goto(`/de-DE/tasks/${taskId(1)}`)
  await expect(section.getByRole('status')).toContainText('Abgebrochen')
  await expect(section.getByRole('status')).toContainText('gefragt vom Orchestrator am')
})

test('a round that started by itself and was canceled says so in both languages', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await answer(page, [
    round({
      state: 'canceled',
      stage: 'opinions',
      for_approval: true,
      requested_by: null,
      opinions: [opinion(1), opinion(2, { state: 'canceled', text: null })],
      disputed: [],
      agreed: [],
      recommendation: null,
      decision: null,
      summary_runs: [],
    }),
  ])
  await page.goto(`/en-US/tasks/${taskId(1)}`)
  const section = page.getByTestId('task-opinions')
  await expect(section.getByRole('status')).toContainText('Canceled')
  await expect(section.getByRole('status')).toContainText('Started by Windkraft for this concept')
  // The opinion that arrived before the cancellation stays.
  await section.getByText('Full opinion').click()
  await expect(section.getByText('I would do it.')).toBeVisible()
  await expect(section.getByRole('button', { name: 'Ask several models' })).toBeEnabled()
  expect(await accessibilityFindings(page, '[data-testid="task-opinions"]')).toEqual([])

  await page.goto(`/de-DE/tasks/${taskId(1)}`)
  await expect(section.getByRole('status')).toContainText('Abgebrochen')
  await expect(section.getByRole('status')).toContainText('Von Windkraft für dieses Konzept gestartet')
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  )
  expect(overflow).toBe(0)
})

test('long model names stay inside their rows at phone width, in German and dark', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await page.emulateMedia({ colorScheme: 'dark' })
  await answer(page, [round()])
  await page.goto(`/de-DE/tasks/${taskId(1)}`)
  const section = page.getByTestId('task-opinions')
  await expect(section).toContainText('Du entscheidest')
  await expect(section.getByText(long).first()).toBeVisible()
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  )
  expect(overflow).toBe(0)
  const rows = await section
    .locator('li')
    .evaluateAll((items) => items.map((item) => item.scrollWidth - item.clientWidth))
  expect(rows.every((value) => value <= 0)).toBe(true)

  await section.getByRole('button', { name: 'Mehrere Modelle fragen' }).click()
  const dialog = page.getByRole('dialog')
  await dialog.getByRole('button', { name: 'Modell hinzufügen' }).click()
  await expect(dialog.getByRole('group', { name: 'Modell 1' })).toBeVisible()
  expect(await dialog.evaluate((element) => element.scrollWidth - element.clientWidth)).toBe(0)
})

for (const { locale, text } of [
  { locale: 'en-US', text: 'No runner may work on this repository.' },
  { locale: 'de-DE', text: 'Kein Runner darf an diesem Repository arbeiten.' },
]) {
  test(`a model left out by the repository list says so in ${locale} at phone width`, async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 800 })
    await answer(page, [
      round({
        opinions: [
          opinion(1),
          opinion(2, {
            state: 'left_out',
            left_out: 'repository_not_allowed',
            text: null,
            detail: `No runner with an account for it may take a run about ${long}.`,
          }),
        ],
      }),
    ])
    await page.goto(`/${locale}/tasks/${taskId(1)}`)
    const models = page.getByTestId('task-opinions').getByTestId('opinion-models')
    await expect(models).toContainText(text)
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBe(0)
    const rows = await models
      .getByRole('listitem')
      .evaluateAll((items) => items.map((item) => item.scrollWidth - item.clientWidth))
    expect(rows.every((value) => value <= 0)).toBe(true)
  })
}

test.describe('the setting', () => {
  // The settings page asks for a webhook, and there is none.
  test.use({ allowStatuses: [404] })

  test('the models for opinions are saved in the settings', async ({ page }) => {
    await page.goto('/en-US/settings?tab=work')
    const card = page.locator('#opinions form')
    await expect(card).toContainText('No models are set.')
    await expect(page.getByTestId('opinions-auto')).toContainText(
      'Every new concept text starts a round by itself.',
    )
    await card.getByRole('button', { name: 'Add model' }).click()
    await card.getByRole('button', { name: 'Add model' }).click()
    await card.getByRole('group', { name: 'Model 2' }).getByLabel('Model', { exact: true }).fill('opus')
    await page.keyboard.press('Tab')
    await expect(page.getByText('Models saved').last()).toBeVisible()
    await page.reload()
    await expect(card.getByRole('group', { name: /^Model \d$/ })).toHaveCount(2)

    await page.goto(`/en-US/tasks/${taskId(1)}`)
    await page.getByRole('button', { name: 'Ask several models' }).click()
    await expect(
      page.getByRole('dialog').getByRole('group', { name: 'Model 2' }).getByLabel('Model', { exact: true }),
    ).toHaveValue('opus')
  })
})
