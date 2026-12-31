// SPDX-License-Identifier: Elastic-2.0

import { expect, test as base, type BrowserContext, type Locator, type Page } from '@playwright/test'

let counter = 0

/** A name that no other test of the run uses, because the database is not reset between tests. */
export function unique(prefix: string): string {
  counter += 1
  return `${prefix}-${Date.now().toString(36)}${counter}`
}

/**
 * The real sign-in: to the GitHub stand-in and back through the callback of the server.
 * Tests start signed in, so only the tests about the sign-in call it: the server limits
 * sign-ins per minute and client address (`loginRateLimit`).
 */
export async function signIn(page: Page): Promise<void> {
  await page.goto('/en-US/login')
  await page.getByRole('button', { name: 'Sign in with GitHub' }).click()
  await expect(page.getByRole('button', { name: /Account menu/ })).toBeVisible()
}

/** The login of the signed-in person, as the account page shows it. */
export async function expectUser(page: Page, login: string): Promise<void> {
  await page.getByRole('button', { name: 'Account menu' }).click()
  await page.getByRole('menuitem', { name: 'Account', exact: true }).click()
  await expect(page).toHaveURL('/en-US/account')
  await expect(page.getByText(login, { exact: true }).first()).toBeVisible()
}

/** Creates a project through the dialog. The repository name only: no call to GitHub is made. */
export async function createProject(page: Page, name: string): Promise<void> {
  await page.goto('/en-US/projects')
  await page.getByRole('button', { name: 'New project' }).first().click()
  const dialog = page.getByRole('dialog', { name: 'New project' })
  await dialog.getByLabel('Name').fill(name)
  await dialog.getByLabel('Repository', { exact: true }).fill(`git@github.com:example/${name}.git`)
  await dialog.getByRole('button', { name: 'Create project' }).click()
  await expect(page.getByText('Project created')).toBeVisible()
  await expect(dialog).toBeHidden()
}

/** Creates a task in the project through the dialog of the task list. */
export async function createTask(page: Page, project: string, title: string): Promise<void> {
  await page.goto('/en-US/tasks')
  await page
    .getByRole('button', { name: /New task/ })
    .first()
    .click()
  const dialog = page.getByRole('dialog', { name: 'New task' })
  await dialog.getByLabel('Project').selectOption({ label: project })
  await dialog.getByLabel('Title').fill(title)
  await dialog.getByRole('button', { name: 'Create task' }).click()
  await expect(page.getByText(/Task \d+ created/)).toBeVisible()
  await expect(dialog).toBeHidden()
}

/** Opens "Actions for …" in a row or a card and picks an item. The items are outside the row in the page. */
export async function chooseFromMenu(row: Locator, item: string | RegExp) {
  await row.getByRole('button', { name: /^(Actions for|Aktionen für) / }).click()
  await row.page().getByRole('menuitem', { name: item, exact: true }).click()
}

interface Options {
  /** HTTP statuses that a test provokes on purpose. The browser logs them as console errors. */
  allowStatuses: number[]
}

/** For `test.use({ storageState: signedOut })`: the test starts without a session. */
export const signedOut = { cookies: [], origins: [] }

type StorageState = Awaited<ReturnType<BrowserContext['storageState']>>

interface WorkerFixtures {
  /** The cookies and storage of one sign-in, shared by the tests of the worker. */
  signedInState: StorageState
}

// A test fails on a console error or an error of the page. The server is the real one, so
// nothing resets it and no cookie is faked.
export const test = base.extend<Options, WorkerFixtures>({
  allowStatuses: [[], { option: true }],
  signedInState: [
    async ({ browser }, use, workerInfo) => {
      // `baseURL` belongs to a test, so a worker reads it from the project. The empty
      // `storageState` keeps this context from asking for the fixture that it provides.
      const context = await browser.newContext({
        baseURL: workerInfo.project.use.baseURL,
        storageState: undefined,
      })
      await signIn(await context.newPage())
      const state = await context.storageState()
      await context.close()
      await use(state)
    },
    { scope: 'worker' },
  ],
  storageState: async ({ signedInState }, use) => use(signedInState),
  page: async ({ page, allowStatuses }, use) => {
    const problems: string[] = []
    page.on('console', (message) => {
      if (message.type() !== 'error') return
      // The API answers 404 while a person has no webhook, and the settings page asks on every
      // visit. The app handles that answer, the browser still logs it.
      if (message.location().url.endsWith('/me/webhook') && message.text().includes('status of 404')) return
      if (allowStatuses.some((status) => message.text().includes(`status of ${status}`))) return
      // The text of a failed request does not say which one it was.
      const { url } = message.location()
      problems.push(url ? `${message.text()} (${url})` : message.text())
    })
    page.on('pageerror', (error) => problems.push(error.message))
    await use(page)
    expect(problems).toEqual([])
  },
})

export { expect }
