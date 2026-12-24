// SPDX-License-Identifier: Elastic-2.0

import { accessibilityFindings, apiOrigin, expect, signIn, taskId, test } from './fixtures'

const shop = '0192f0a0-0000-7000-8000-000000000010'
const addFirst = async (request: import('@playwright/test').APIRequestContext, name = 'api-docs') =>
  (await (await request.post(`${apiOrigin}/__mock/project-first?name=${name}`)).json()) as { id: string }

test.beforeEach(async ({ page: _page, context, request }) => {
  await signIn(context)
  await request.post(`${apiOrigin}/__mock/releases`)
})

// The first project of the list has no release: the page does not fall back to it.
test('the page opens with the releases of all projects', async ({ page, request }) => {
  await addFirst(request)
  await page.goto('/en-US/releases')
  await expect(page.getByRole('heading', { level: 2 })).toHaveText([
    /^shop-api · Next/,
    /^shop-api · Release 0\.10\.0/,
    /^shop-api · Release 0\.9\.0.*Published/,
  ])
  await expect(page.getByRole('combobox', { name: 'Project' })).toHaveValue('')
  await expect(page.getByText('Archived projects are not listed.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Mark as published' })).toHaveCount(0)
  expect(await accessibilityFindings(page)).toEqual([])

  await page.getByRole('link', { name: 'shop-api · Release 0.10.0' }).click()
  await expect(page).toHaveURL(new RegExp(`project=${shop}&release=0\\.10\\.0`))
  await expect(page.getByRole('heading', { name: 'Release 0.10.0', level: 1 })).toBeVisible()
  await expect(page.getByRole('combobox', { name: 'Project' })).toHaveValue(shop)
  await page.getByRole('link', { name: 'All releases' }).click()
  await expect(page).toHaveURL(/\/releases$/)
  await expect(page.getByRole('link', { name: 'shop-api · Next' })).toBeVisible()
})

test('the filter narrows the page to one project and back to all', async ({ page, request }) => {
  const docs = await addFirst(request)
  await page.goto('/en-US/releases')
  const filter = page.getByRole('combobox', { name: 'Project' })
  await filter.selectOption({ label: 'shop-api' })
  await expect(page.getByRole('link', { name: 'Release 0.10.0', exact: true })).toBeVisible()
  await expect(page.getByText('Archived projects are not listed.')).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Mark as published' })).toBeVisible()

  await filter.selectOption({ label: 'api-docs' })
  await expect(page).toHaveURL(new RegExp(`project=${docs.id}`))
  await expect(page.getByText('No releases in api-docs')).toBeVisible()
  expect(await accessibilityFindings(page)).toEqual([])
  await page.getByRole('button', { name: 'Show all projects' }).click()
  await expect(filter).toHaveValue('')
  await expect(page.getByRole('link', { name: 'shop-api · Next' })).toBeVisible()

  await filter.selectOption({ label: 'shop-api' })
  await expect(page).toHaveURL(/project=/)
  await filter.selectOption({ label: 'All' })
  await expect(page).not.toHaveURL(/project=/)
  await expect(page.getByRole('link', { name: 'shop-api · Next' })).toBeVisible()
})

test('without any release the page says how releases come about', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/reset`)
  await signIn(page.context())
  await page.goto('/en-US/releases')
  await expect(page.getByText('No releases yet')).toBeVisible()
  await expect(page.getByRole('link', { name: 'Open the tasks' })).toBeVisible()
})

test('a link to an archived project still shows its releases under its name', async ({ page, request }) => {
  await request.post(`${apiOrigin}/__mock/archive-project`)
  await page.goto('/en-US/releases')
  await expect(page.getByText('No releases yet')).toBeVisible()
  await page.goto(`/en-US/releases?project=${shop}`)
  await expect(page.getByRole('link', { name: 'Release 0.10.0' })).toBeVisible()
  await expect(page.getByRole('combobox', { name: 'Project' }).locator('option:checked')).toHaveText(
    'shop-api',
  )
})

test('a release without its project shows the list', async ({ page }) => {
  await page.goto('/en-US/releases?release=0.9.0')
  await expect(page.getByRole('link', { name: 'shop-api · Release 0.9.0' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Releases', level: 1 })).toBeVisible()
})

test('a long project name breaks inside its card on a phone, in German and dark', async ({
  page,
  request,
}) => {
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.setViewportSize({ width: 360, height: 740 })
  const long = 'y'.repeat(100)
  await request.patch(`${apiOrigin}/v1/projects/${shop}`, {
    headers: { Cookie: 'mock_session=1' },
    data: { name: long },
  })
  await page.goto('/de-DE/releases')
  const link = page.getByRole('link', { name: `${long} · Release 0.10.0` })
  await expect(link).toBeVisible()
  const box = (await link.boundingBox())!
  expect(box.x + box.width).toBeLessThanOrEqual(360)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
  expect(await accessibilityFindings(page)).toEqual([])
})

test('a long project name breaks in the empty text of a chosen project on a phone', async ({
  page,
  request,
}) => {
  await page.setViewportSize({ width: 360, height: 740 })
  const long = 'y'.repeat(100)
  const project = await addFirst(request, long)
  await page.goto(`/en-US/releases?project=${project.id}`)
  const title = page.getByText(`No releases in ${long}`)
  await expect(title).toBeVisible()
  const box = (await title.boundingBox())!
  expect(box.x).toBeGreaterThanOrEqual(0)
  expect(box.x + box.width).toBeLessThanOrEqual(360)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
  expect(await accessibilityFindings(page)).toEqual([])
})

test('the releases of a project with their progress, and one release by its groups', async ({ page }) => {
  await page.goto(`/en-US/releases?project=${shop}`)
  await expect(page.getByRole('heading', { name: 'Releases', level: 1 })).toBeVisible()
  await expect(page.getByRole('heading', { level: 2 })).toHaveText([
    /^Next/,
    /^Release 0\.10\.0/,
    /^Release 0\.9\.0/,
  ])
  expect(await accessibilityFindings(page)).toEqual([])

  await page.getByRole('link', { name: 'Release 0.10.0' }).click()
  await expect(page).toHaveURL(/release=0\.10\.0/)
  // A task that shipped earlier than planned counts as done.
  await expect(page.getByText('1 of 3 done')).toBeVisible()
  await expect(page.getByText('33%')).toBeVisible()
  await expect(page.getByRole('region', { name: 'Running' })).toContainText('Add cursor pagination')
  await expect(page.getByRole('region', { name: 'Done' })).toContainText('0.9.0')
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Release 0.10.0', level: 1 })).toBeVisible()
  expect(await accessibilityFindings(page)).toEqual([])
})

test('a published release shows what needs a decision and moves it to next', async ({ page }) => {
  await page.goto(`/en-US/releases?project=${shop}&release=0.9.0`)
  await expect(page.getByText('Assigned by merge time, not checked against the tag.')).toBeVisible()
  await expect(page.getByRole('heading', { name: 'Needs a decision' })).toBeVisible()
  const toNext = page.getByRole('button', { name: 'Move to next' })
  await expect(toNext).toBeDisabled()
  await page.getByRole('checkbox', { name: 'Choose task 2' }).check()
  await expect(page.getByText('1 task chosen')).toBeVisible()
  expect(await accessibilityFindings(page)).toEqual([])
  await toNext.click()
  await expect(page.getByRole('heading', { name: 'Needs a decision' })).toHaveCount(0)
})

const published = `/en-US/releases?project=${shop}&release=0.9.0`
const tagCheck = (request: import('@playwright/test').APIRequestContext, kind: string) =>
  request.post(`${apiOrigin}/__mock/tag-check?kind=${kind}`)

test('a published release is checked against the tags on request', async ({ page }) => {
  await page.goto(published)
  await page.getByRole('button', { name: 'Check against the tags' }).click()
  await expect(page.getByText('The tags are being read.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Check against the tags' })).toHaveCount(0)
})

test('a checked release shows where tag and assignment differ and what was not checked', async ({
  page,
  request,
}) => {
  await tagCheck(request, 'done')
  await page.goto(published)
  await expect(page.getByText('3 matching, 1 different, 1 not checked.')).toBeVisible()
  const differ = page.getByRole('list', { name: 'Tag and assignment differ' })
  await expect(differ).toContainText('Released in 0.9.0, first tag 0.9.1')
  await expect(page.getByRole('list', { name: 'Not checked' })).toContainText('No pull request')
  await expect(page.getByRole('button', { name: 'Check again' })).toBeVisible()
  expect(await accessibilityFindings(page)).toEqual([])
  await differ.getByRole('link').click()
  await expect(page).toHaveURL(/task=/)
})

test('a failed check says why and links the guide', async ({ page, request }) => {
  await tagCheck(request, 'failed')
  await page.goto(published)
  await expect(page.getByText('lacks the permission Pull requests: read')).toBeVisible()
  await expect(page.getByRole('link', { name: 'How to set up the check' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Check again' })).toBeVisible()
  expect(await accessibilityFindings(page)).toEqual([])
})

test('without the GitHub App the release links the guide and offers no check', async ({ page, request }) => {
  await tagCheck(request, 'no-app')
  await page.goto(published)
  await expect(page.getByText('Assigned by merge time, not checked against the tag.')).toBeVisible()
  await expect(page.getByRole('link', { name: 'How to set up the check' })).toBeVisible()
  await expect(page.getByRole('button', { name: /Check/ })).toHaveCount(0)
})

test('a long title of a difference stays inside its row on a phone, in German and dark', async ({
  page,
  request,
}) => {
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.setViewportSize({ width: 360, height: 740 })
  await tagCheck(request, 'done')
  await page.goto(`/de-DE/releases?project=${shop}&release=0.9.0`)
  const row = page.getByRole('list', { name: 'Tag und Zuordnung weichen ab' }).getByRole('link')
  await expect(row).toBeVisible()
  const box = (await row.boundingBox())!
  expect(box.x + box.width).toBeLessThanOrEqual(360)
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
  expect(await accessibilityFindings(page)).toEqual([])
})

test('a published release moves a task to another version or takes it out', async ({ page }) => {
  await page.goto(`/en-US/releases?project=${shop}&release=0.9.0`)
  await page.getByRole('checkbox', { name: 'Choose task 2' }).check()
  await page.getByRole('button', { name: 'Move to another version' }).click()
  await page.getByRole('combobox', { name: 'Release', exact: true }).selectOption('0.10.0')
  await page.getByRole('button', { name: 'Set release' }).click()
  await expect(page.getByRole('heading', { name: 'Needs a decision' })).toHaveCount(0)

  await page.goto(`/en-US/releases?project=${shop}&release=0.10.0`)
  await expect(page.getByRole('region', { name: 'Waiting' })).toContainText('Fix login redirect')
})

test('mark as published asks for the version and says what happens', async ({ page }) => {
  await page.goto(`/en-US/releases?project=${shop}&release=0.10.0`)
  await page.getByRole('button', { name: 'Mark as published' }).click()
  const dialog = page.getByRole('dialog', { name: 'Mark a version as published' })
  await expect(dialog.getByRole('textbox', { name: 'Version' })).toHaveValue('0.10.0')
  await expect(dialog).toContainText('This cannot be undone.')
  await expect(dialog).toContainText('every task planned for Next is planned for it instead')

  // A wrong version and a time in the future keep the input.
  await dialog.getByRole('textbox', { name: 'Version' }).fill('0.10')
  await dialog.getByRole('button', { name: 'Mark as published' }).click()
  await expect(dialog.getByText('Write the version as three numbers')).toBeVisible()
  await dialog.getByRole('textbox', { name: 'Version' }).fill('v0.10.0')
  expect(await accessibilityFindings(page)).toEqual([])
  await dialog.getByRole('button', { name: 'Mark as published' }).click()
  await expect(dialog).toBeHidden()
  await expect(page).toHaveURL(/release=0\.10\.0/)
  await expect(page.getByRole('heading', { name: 'Needs a decision' })).toBeVisible()
})

test.describe('a time in the future', () => {
  test.use({ allowStatuses: [400] })

  test('is refused at its field', async ({ page }) => {
    await page.goto(`/en-US/releases?project=${shop}&release=0.10.0`)
    await page.getByRole('button', { name: 'Mark as published' }).click()
    const dialog = page.getByRole('dialog')
    await dialog.getByLabel('Published at').fill('2099-01-01T10:00')
    await dialog.getByRole('button', { name: 'Mark as published' }).click()
    await expect(dialog.getByText('Choose a time that is not in the future.')).toBeVisible()
  })
})

test('the task list selects tasks and sets their release, and filters by it', async ({ page }) => {
  await page.goto('/en-US/tasks')
  await page.getByRole('button', { name: 'Select' }).click()
  await page.getByRole('checkbox', { name: 'Choose task 5' }).check()
  await page.getByRole('checkbox', { name: 'Choose task 1' }).check()
  await expect(page.getByText('2 tasks chosen')).toBeVisible()
  await page.getByRole('combobox', { name: 'Release', exact: true }).selectOption('next')
  expect(await accessibilityFindings(page)).toEqual([])
  await page.getByRole('button', { name: 'Set release' }).click()
  await expect(page.getByText('0 tasks chosen')).toBeVisible()

  // The filter is there once a project is chosen.
  await page.getByRole('button', { name: 'Select' }).click()
  await page.getByRole('combobox', { name: 'Project' }).selectOption({ label: 'shop-api' })
  await page.getByRole('combobox', { name: 'Release' }).selectOption('next')
  await expect(page).toHaveURL(/release=next/)
  await expect(page.getByRole('link', { name: /#5/ })).toBeVisible()
  await expect(page.getByRole('link', { name: /#2/ })).toHaveCount(0)
  await page.getByRole('combobox', { name: 'Project' }).selectOption({ label: 'All' })
  await expect(page).not.toHaveURL(/release=/)
})

test('the task shows its release, sets another one and links to it', async ({ page }) => {
  await page.goto(`/en-US/tasks/${taskId(8)}`)
  await expect(page.getByText('Released in 0.9.0')).toBeVisible()
  const field = page.getByRole('combobox', { name: 'Planned release' })
  await expect(field).toHaveValue('0.10.0')
  await field.selectOption({ label: 'Another version…' })
  await page.getByRole('textbox', { name: 'Version' }).fill('v1.0.0')
  await page.getByRole('button', { name: 'Apply' }).click()
  await expect(page.getByText('Release changed')).toBeVisible()
  await expect(field).toHaveValue('1.0.0')
  await page.getByRole('link', { name: 'Open the release' }).click()
  await expect(page).toHaveURL(/\/releases\?.*release=0\.9\.0/)
})

test('a new task takes a release', async ({ page }) => {
  await page.goto('/en-US/tasks')
  await page.getByRole('button', { name: 'New task' }).click()
  const dialog = page.getByRole('dialog', { name: 'New task' })
  await dialog.getByRole('textbox', { name: 'Title' }).fill('Planned work')
  await dialog.getByRole('combobox', { name: 'Release' }).selectOption('next')
  await dialog.getByRole('button', { name: 'Create task' }).click()
  await expect(dialog).toBeHidden()
  await expect(page.getByRole('link', { name: /Planned work/ })).toContainText('Next')
})

test('a long title stays inside its row on a phone, in German and dark', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.setViewportSize({ width: 360, height: 740 })
  for (const path of [`releases?project=${shop}&release=0.10.0`, `tasks?project=${shop}`]) {
    await page.goto(`/de-DE/${path}`)
    const row = page.getByRole('link', { name: /xxxxxxxx/ })
    await expect(row).toBeVisible()
    if (path.startsWith('tasks')) await page.getByRole('button', { name: 'Auswählen' }).click()
    const box = (await row.boundingBox())!
    expect(box.x + box.width).toBeLessThanOrEqual(360)
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
    expect(await accessibilityFindings(page)).toEqual([])
  }
})

test.describe('with live events', () => {
  test.use({ liveEvents: true })

  test('a live event keeps the version a person is typing in the task', async ({ page, request }) => {
    await page.goto(`/en-US/tasks/${taskId(4)}`)
    await page.getByRole('combobox', { name: 'Planned release' }).selectOption({ label: 'Another version…' })
    const version = page.getByRole('textbox', { name: 'Version' })
    await version.fill('1.2')
    const reread = page.waitForResponse((response) => response.url().endsWith(`/tasks/${taskId(4)}`))
    await request.post(`${apiOrigin}/__mock/emit/task`)
    await (await reread).finished()
    // The page has to draw the answer before the field can lose its text.
    await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))))
    await expect(version).toHaveValue('1.2')
  })
})
