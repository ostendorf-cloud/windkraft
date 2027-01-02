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

for (const locale of ['en-US', 'de-DE']) {
  test(`the old addresses of the board and the hosts keep what they name (${locale})`, async ({ page }) => {
    const project = '0192f0a0-0000-7000-8000-000000000010'
    await page.goto(`/${locale}/board?project=${project}&q=cursor&task=${task}#part`)
    await expect(page).toHaveURL((url) => {
      const query = Object.fromEntries(url.searchParams)
      return (
        url.pathname === `/${locale}/tasks` &&
        url.hash === '#part' &&
        query.view === 'board' &&
        query.project === project &&
        query.q === 'cursor' &&
        query.task === task
      )
    })
    await expect(page.getByTestId('side-panel')).toContainText('Add cursor pagination')

    await page.goto(`/${locale}/hosts?keep=yes#part`)
    await expect(page).toHaveURL((url) => {
      const query = Object.fromEntries(url.searchParams)
      return (
        url.pathname === `/${locale}/runners` &&
        url.hash === '#part' &&
        query.tab === 'hosts' &&
        query.keep === 'yes'
      )
    })
    await expect(page.getByRole('link', { name: 'Hosts', exact: true })).toHaveAttribute(
      'aria-current',
      'page',
    )
  })
}
