// SPDX-License-Identifier: Elastic-2.0

import { readFile } from 'node:fs/promises'
import { createProject, createTask, expect, signIn, test, unique } from './fixtures'

// The server answers 400 (a field error), 401 and 409 on purpose. The browser logs them.
test.use({ allowStatuses: [400, 401, 409] })

test.beforeEach(async ({ page }) => {
  await signIn(page)
})

test.describe('projects', () => {
  test('a project is created, edited, archived and restored', async ({ page }) => {
    const name = unique('docs')
    await createProject(page, name)
    await page.reload()
    const row = page.getByRole('listitem').filter({ hasText: name }).first()
    await expect(row).toContainText(`git@github.com:example/${name}.git`)

    await row.getByRole('button', { name: 'Edit' }).click()
    const dialog = page.getByRole('dialog', { name: 'Edit project' })
    await dialog.getByLabel('Default branch').fill('trunk')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Project saved')).toBeVisible()
    await page.reload()
    await expect(page.getByRole('listitem').filter({ hasText: name }).first()).toContainText('trunk')

    await page
      .getByRole('listitem')
      .filter({ hasText: name })
      .first()
      .getByRole('button', { name: 'Archive' })
      .click()
    const confirm = page.getByRole('alertdialog', { name: `Archive ${name}?` })
    await confirm.getByRole('button', { name: 'Archive project' }).click()
    await expect(page.getByText('Project archived')).toBeVisible()
    await page.reload()
    await expect(page.getByText(name)).toHaveCount(0)

    await page.getByLabel('Show').selectOption('archived')
    await expect(page).toHaveURL(/scope=archived/)
    await page
      .getByRole('listitem')
      .filter({ hasText: name })
      .first()
      .getByRole('button', { name: 'Restore' })
      .click()
    await expect(page.getByText('Project restored')).toBeVisible()
    await page.goto('/en-US/projects')
    await expect(page.getByRole('listitem').filter({ hasText: name }).first()).toBeVisible()
  })

  test('a project with an open task is not archived', async ({ page }) => {
    const name = unique('busy')
    await createProject(page, name)
    await createTask(page, name, unique('Open task'))
    await page.goto('/en-US/projects')
    await page
      .getByRole('listitem')
      .filter({ hasText: name })
      .first()
      .getByRole('button', { name: 'Archive' })
      .click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Archive project' }).click()
    await expect(page.getByText('This project still has open tasks.')).toBeVisible()
  })
})

test.describe('workflows', () => {
  const yaml = (name: string) =>
    [
      `name: ${name}`,
      'steps:',
      '  - key: implement',
      '    name: Implement',
      '    type: agent',
      '    agent:',
      '      agent_profile: claude-sonnet',
      '      prompt: Do the work.',
      '    outcomes:',
      '      - key: implemented',
      '        to: done',
    ].join('\n')

  test('a YAML with an error shows the error of the server at its path', async ({ page }) => {
    await page.goto('/en-US/workflows')
    await page.getByRole('button', { name: 'Import' }).click()
    const dialog = page.getByRole('dialog', { name: 'Import a workflow' })
    await dialog
      .getByLabel('Or paste the YAML')
      .fill(yaml(unique('Broken')).replace('to: done', 'to: nowhere'))
    await dialog.getByRole('button', { name: 'Import workflow' }).click()
    await expect(dialog.getByText('steps[0].outcomes[0].to')).toBeVisible()
    await expect(dialog.getByText('The step does not exist.')).toBeVisible()
  })

  test('a workflow is imported, edited, saved and exported', async ({ page }) => {
    const name = unique('Imported')
    await page.goto('/en-US/workflows')
    await page.getByRole('button', { name: 'Import' }).click()
    const dialog = page.getByRole('dialog', { name: 'Import a workflow' })
    await dialog.getByLabel('Or paste the YAML').fill(yaml(name))
    await dialog.getByRole('button', { name: 'Import workflow' }).click()
    await expect(page.getByText('Workflow imported')).toBeVisible()
    await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()

    const renamed = `${name} changed`
    await page.getByLabel('Name', { exact: true }).first().fill(renamed)
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(page.getByText('Workflow saved')).toBeVisible()

    await page.reload()
    await expect(page.getByRole('heading', { name: renamed, level: 1 })).toBeVisible()
    await expect(page.getByLabel('Name', { exact: true }).first()).toHaveValue(renamed)

    const download = page.waitForEvent('download')
    await page.getByRole('button', { name: 'Export as YAML' }).click()
    const file = await download
    expect(file.suggestedFilename()).toMatch(/\.yaml$/)
    expect(await readFile(await file.path(), 'utf8')).toContain(renamed)
  })
})

test.describe('runners', () => {
  test('a runner is created, its token shows once, and it is disabled and enabled', async ({ page }) => {
    const name = unique('box')
    await page.goto('/en-US/runners')
    await page.getByRole('button', { name: 'New runner' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'New runner' })
    await dialog.getByLabel('Name').fill(name)
    await dialog.getByLabel('Account', { exact: true }).fill('work')
    await dialog.getByLabel('Slots for claude').fill('2')
    await dialog.getByRole('button', { name: 'Create runner' }).click()

    const token = page.getByRole('dialog', { name: 'Token of the new runner' })
    await expect(token.getByLabel('Token')).toHaveValue(/^wkr_/)
    await token.getByRole('button', { name: 'I have copied it' }).click()
    await expect(token).toBeHidden()

    await page.reload()
    const row = page.getByRole('listitem').filter({ hasText: name }).first()
    await expect(row).toContainText('claude: 2 slots')
    // The token is shown once. The server does not give it again.
    await expect(page.locator('input[value^="wkr_"]')).toHaveCount(0)

    await row.getByRole('switch', { name: 'Enabled' }).click()
    await expect(page.getByText('Runner disabled')).toBeVisible()
    await page.reload()
    await expect(page.getByRole('listitem').filter({ hasText: name }).first()).toContainText('Disabled')

    await page
      .getByRole('listitem')
      .filter({ hasText: name })
      .first()
      .getByRole('switch', { name: 'Enabled' })
      .click()
    await expect(page.getByText('Runner enabled')).toBeVisible()
    await page.reload()
    await expect(page.getByRole('listitem').filter({ hasText: name }).first()).not.toContainText('Disabled')
  })
})

test.describe('settings', () => {
  test('the project for suggestions is kept by the server', async ({ page }) => {
    const name = unique('ideas')
    await createProject(page, name)
    await page.goto('/en-US/settings')
    await page.getByLabel('Ideas about windkraft itself').selectOption({ label: name })
    await page.getByRole('button', { name: 'Save', exact: true }).click()
    await expect(page.getByText('Settings saved')).toBeVisible()
    await page.reload()
    await expect(page.getByLabel('Ideas about windkraft itself').locator('option:checked')).toHaveText(name)
  })

  test('an agent profile name that exists is refused next to its field', async ({ page }) => {
    await page.goto('/en-US/settings?tab=profiles')
    await page.getByRole('button', { name: 'New profile' }).click()
    const dialog = page.getByRole('dialog', { name: 'New agent profile' })
    await dialog.getByLabel('Name').fill('claude-sonnet')
    await dialog.getByLabel('Model').fill('sonnet')
    await dialog.getByRole('button', { name: 'Create profile' }).click()
    await expect(dialog.getByText('This value is already in use.')).toBeVisible()
    await expect(dialog.getByLabel('Name')).toBeFocused()
  })
})
