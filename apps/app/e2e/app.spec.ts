import AxeBuilder from '@axe-core/playwright'
import { expect, test, type BrowserContext } from '@playwright/test'

const apiOrigin = 'http://127.0.0.1:8787'

function signIn(context: BrowserContext) {
  return context.addCookies([{ name: 'mock_session', value: '1', url: apiOrigin }])
}

test.describe('without a session', () => {
  test('a page goes to the login page and keeps the way back', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await expect(page).toHaveURL(/\/en-US\/login\?return_to=(%2F|\/)en-US(%2F|\/)tasks/)
    await expect(page.getByRole('heading', { name: 'Sign in', level: 1 })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Sign in with GitHub' })).toBeVisible()
  })

  test('the login page speaks German under /de-DE', async ({ page }) => {
    await page.goto('/de-DE/login')
    await expect(page.getByRole('heading', { name: 'Anmelden', level: 1 })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Mit GitHub anmelden' })).toBeVisible()
  })

  test('the error of a failed sign-in shows on the login page, from any path', async ({ page }) => {
    await page.goto('/en-US/tasks?error=login_not_allowed')
    await expect(page.getByRole('alert')).toHaveText('This GitHub account is not allowed to sign in.')
    expect(page.url()).not.toMatch(/return_to=[^&]*error/)

    await page.goto('/?error=login_not_allowed')
    await expect(page.getByRole('alert')).toHaveText('This GitHub account is not allowed to sign in.')
  })

  test('signing in leads back into the app', async ({ page }) => {
    await page.goto('/en-US/login')
    await page.getByRole('button', { name: 'Sign in with GitHub' }).click()
    await expect(page).toHaveURL(/\/en-US\/inbox/)
    await expect(page.getByRole('heading', { name: 'Inbox (1)', level: 1 })).toBeVisible()
  })

  test('the menu on the login page stays in the window and closes with Escape', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 640 })
    await page.goto('/en-US/login')
    const trigger = page.getByRole('button', { name: 'Language and theme' })
    await trigger.click()
    const panel = page.getByRole('group', { name: 'Language and theme' })
    await expect(panel).toBeVisible()
    const box = await panel.boundingBox()
    expect(box).not.toBeNull()
    expect(box!.x).toBeGreaterThanOrEqual(0)
    expect(box!.x + box!.width).toBeLessThanOrEqual(360)
    await page.keyboard.press('Escape')
    await expect(panel).toBeHidden()
    await expect(trigger).toBeFocused()
  })
})

test.describe('with a session', () => {
  test.beforeEach(async ({ context }) => {
    await signIn(context)
  })

  test('the task list shows the tasks', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeVisible()
    await expect(page.getByRole('link', { name: /Fix login redirect/ })).toBeVisible()
    await expect(page.getByText('Suggestion: Skill')).toBeVisible()
  })

  test('a filter lives in the URL', async ({ page }) => {
    await page.goto('/en-US/tasks')
    await page.getByLabel('State').selectOption('active')
    await expect(page).toHaveURL(/state=active/)
    await expect(page.getByRole('link', { name: /Fix login redirect/ })).toBeHidden()
    await page.reload()
    await expect(page.getByLabel('State')).toHaveValue('active')
  })

  test('selecting a task at phone width opens the detail in place of the list', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 })
    await page.goto('/en-US/tasks')
    await page.getByRole('link', { name: /Add cursor pagination/ }).click()
    await expect(page).toHaveURL(/task=/)
    const heading = page.getByRole('heading', { name: 'Add cursor pagination', level: 2 })
    await expect(heading).toBeVisible()
    await expect(heading).toBeFocused()
    await expect(page.getByRole('link', { name: /Fix login redirect/ })).toBeHidden()
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)

    await page.getByRole('link', { name: 'Close the details' }).click()
    await expect(page.getByRole('link', { name: /Fix login redirect/ })).toBeVisible()
  })

  test('the phone navigation closes with Escape and keeps the page behind inert', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 })
    await page.goto('/en-US/tasks')
    const toggle = page.getByRole('button', { name: 'Open or close the navigation' })
    await toggle.click()
    await expect(page.getByRole('link', { name: 'Inbox' })).toBeVisible()
    await expect(page.locator('main')).toHaveJSProperty('inert', true)
    await page.keyboard.press('Escape')
    await expect(page.getByRole('link', { name: 'Inbox' })).toBeHidden()
    await expect(toggle).toBeFocused()
  })

  test('the board shows the columns of the project', async ({ page }) => {
    await page.goto('/en-US/board')
    await expect(page.getByRole('region', { name: 'Plan' })).toBeVisible()
    await expect(page.getByRole('region', { name: 'Needs attention' })).toBeVisible()
  })

  test('a workflow opens as a disclosure button', async ({ page }) => {
    await page.goto('/en-US/workflows')
    const button = page.getByRole('button', { name: /Default/ })
    await expect(button).toHaveAttribute('aria-expanded', 'false')
    await button.click()
    await expect(button).toHaveAttribute('aria-expanded', 'true')
    await expect(page.getByText('Plan approval')).toBeVisible()
  })
})

test.describe('accessibility', () => {
  for (const scheme of ['light', 'dark'] as const) {
    for (const [name, path, signedIn] of [
      ['login', '/en-US/login', false],
      ['tasks', '/en-US/tasks', true],
      ['board', '/en-US/board', true],
    ] as const) {
      test(`${name} has no finding in ${scheme} mode`, async ({ page, context }) => {
        if (signedIn) await signIn(context)
        await page.emulateMedia({ colorScheme: scheme })
        await page.goto(path)
        await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
        if (path.endsWith('/tasks'))
          await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeVisible()
        if (path.endsWith('/board')) await expect(page.getByRole('region', { name: 'Plan' })).toBeVisible()
        const result = await new AxeBuilder({ page }).analyze()
        expect(result.violations).toEqual([])
      })
    }
  }
})
