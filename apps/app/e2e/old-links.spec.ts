// SPDX-License-Identifier: Elastic-2.0

import { apiOrigin, expect, signIn, test } from './fixtures.ts'

// Links to the chats of an earlier release: a chat that became a task has the ID of that task.
const task = '0192f0a0-0000-7000-8000-000000000101'
const unknown = '0192f0a0-0000-7000-8000-00000000dead'

// The app asks for the task of an unknown ID and gets 404. One test makes the server fail.
test.use({ allowStatuses: [404, 500] })

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

for (const locale of ['en-US', 'de-DE']) {
  test(`an old link to a chat leads to its task, else to the conversation (${locale})`, async ({ page }) => {
    await page.goto(`/${locale}/initiatives/${task}`)
    await expect(page).toHaveURL(new RegExp(`/${locale}/tasks/${task}$`))

    await page.goto(`/${locale}/initiatives/${unknown}`)
    await expect(page).toHaveURL(new RegExp(`/${locale}/chat$`))

    await page.goto(`/${locale}/initiatives`)
    await expect(page).toHaveURL(new RegExp(`/${locale}/chat$`))
  })
}

test('an old link stays when the server fails, and asks again', async ({ page }) => {
  const url = `${apiOrigin}/v1/tasks/${task}`
  await page.route(url, (route) =>
    route.fulfill({ status: 500, contentType: 'application/problem+json', body: '{"code":"internal"}' }),
  )
  await page.goto(`/en-US/initiatives/${task}`)
  await expect(page.getByRole('alert').getByRole('button', { name: 'Try again' })).toBeVisible()
  await expect(page).toHaveURL(new RegExp(`/en-US/initiatives/${task}$`))

  await page.unroute(url)
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page).toHaveURL(new RegExp(`/en-US/tasks/${task}$`))
})
