// SPDX-License-Identifier: Elastic-2.0

import { readFile } from 'node:fs/promises'
import type { Page } from '@playwright/test'
import type { components } from '@windkraft/api-client'
import { chooseFromMenu, createProject, createTask, expect, test, unique } from './fixtures'

// The server answers 400 (a field error) and 409 on purpose. The browser logs them.
test.use({ allowStatuses: [400, 409] })

test.describe('projects', () => {
  test('a project is created, edited, archived and restored', async ({ page }) => {
    const name = unique('docs')
    await createProject(page, name)
    await page.reload()
    const row = page.getByRole('listitem').filter({ hasText: name }).first()
    await expect(row).toContainText(`git@github.com:example/${name}.git`)

    await chooseFromMenu(row, 'Edit')
    const dialog = page.getByRole('dialog', { name: 'Edit project' })
    await dialog.getByLabel('Default branch').fill('trunk')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Project saved')).toBeVisible()
    await page.reload()
    await expect(page.getByRole('listitem').filter({ hasText: name }).first()).toContainText('trunk')

    await chooseFromMenu(page.getByRole('listitem').filter({ hasText: name }).first(), 'Archive')
    const confirm = page.getByRole('alertdialog', { name: `Archive ${name}?` })
    await confirm.getByRole('button', { name: 'Archive project' }).click()
    await expect(page.getByText('Project archived')).toBeVisible()
    await page.reload()
    await expect(page.getByText(name)).toHaveCount(0)

    await page.getByLabel('Show', { exact: true }).selectOption('archived')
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
    await chooseFromMenu(page.getByRole('listitem').filter({ hasText: name }).first(), 'Archive')
    await page.getByRole('alertdialog').getByRole('button', { name: 'Archive project' }).click()
    await expect(page.getByText('The project cannot be archived while a task of it is open')).toBeVisible()
  })
})

test.describe('priority groups', () => {
  test('a group is created, a project is put into it and a task shows its place', async ({ page }) => {
    const project = unique('grouped')
    const title = unique('Placed task')
    const group = unique('Customer work')
    await createProject(page, project)
    await createTask(page, project, title)

    await page.goto('/en-US/projects')
    const section = page.getByRole('region', { name: 'Priority groups' })
    await section.getByRole('button', { name: 'Add group' }).click()
    const dialog = page.getByRole('dialog', { name: 'Add group' })
    await dialog.getByLabel('Name').fill(group)
    await dialog.getByRole('button', { name: 'Add group' }).click()
    await expect(dialog).toBeHidden()
    const row = page.getByRole('listitem').filter({ hasText: project }).first()
    await row.getByLabel('Priority group', { exact: true }).selectOption({ label: group })
    await expect(page.getByText('Priority group changed')).toBeVisible()

    await page.goto('/en-US/tasks')
    const task = page.getByRole('link', { name: new RegExp(title) })
    await expect(task).toContainText('Group 1, Normal')
    await task.click()
    await page.getByRole('button', { name: 'More', exact: true }).click()
    await expect(page.getByTestId('task-place')).toHaveText('Group 1, Normal')

    // The other tests share the database: without groups the rows show the priority alone again.
    await page.goto('/en-US/projects')
    await chooseFromMenu(section.getByRole('listitem').filter({ hasText: group }), 'Remove')
    await page.getByRole('alertdialog').getByRole('button', { name: 'Remove group' }).click()
    await expect(section.getByText('Without priority groups')).toBeVisible()
  })
})

// The real server of this suite, see playwright.real.config.ts.
const apiUrl = process.env.E2E_API_URL!

// Calls the API with the session of the page, which must show the app.
const call = (page: Page, method: string, path: string, body?: unknown) =>
  page.evaluate(
    async ([api, m, p, b]) => {
      const response = await fetch(`${api}/v1${p}`, {
        method: m,
        credentials: 'include',
        headers: b ? { 'Content-Type': 'application/json' } : {},
        body: b || undefined,
      })
      const text = await response.text()
      return { status: response.status, body: text ? JSON.parse(text) : null }
    },
    [apiUrl, method, path, body ? JSON.stringify(body) : ''] as const,
  )

test.describe('workflows', () => {
  const yaml = (name: string) =>
    [
      `name: ${name}`,
      'steps:',
      '  - key: implement',
      '    name: Implement',
      '    type: agent',
      '    agent:',
      '      run:',
      '        provider: claude',
      '        model: sonnet',
      '      instruction: Implement the plan.',
      '    outcomes:',
      '      - key: implemented',
      '        to: done',
    ].join('\n')

  // The page sends the YAML to the API, so that the request has the session and the origin of the app.
  const importYaml = (page: Page, text: string) =>
    page.evaluate(
      async ([api, data]) => {
        const response = await fetch(`${api}/v1/workflows/import`, {
          method: 'POST',
          credentials: 'include',
          headers: { 'Content-Type': 'application/yaml' },
          body: data,
        })
        return { status: response.status, body: (await response.json()) as { errors?: unknown[] } }
      },
      [apiUrl, text] as const,
    )

  test('a YAML with an error is refused by the server at its path', async ({ page }) => {
    await page.goto('/en-US/workflows')
    const result = await importYaml(page, yaml(unique('Broken')).replace('to: done', 'to: nowhere'))
    expect(result.status).toBe(400)
    // The server also names the step that does not exist, in `detail`.
    expect(result.body.errors).toContainEqual(
      expect.objectContaining({ field: 'steps[0].outcomes[0].to', code: 'unknown_step' }),
    )
  })

  test('the built-in workflow comes with the release and takes a run for a step', async ({ page }) => {
    await page.goto('/en-US/workflows')
    await page.getByRole('link', { name: /^Default/ }).click()
    await expect(page.getByRole('heading', { name: 'Default', level: 1 })).toBeVisible()
    await expect(page.getByText(/^Built in, /)).toBeVisible()
    const flow = page.getByRole('region', { name: 'Flow' })
    await flow.getByText('Rules of every step').click()
    await expect(flow.getByTestId('workflow-rules')).toContainText('How you work')

    await page.getByRole('button', { name: 'Change what runs Implement' }).click()
    const dialog = page.getByRole('dialog', { name: 'What runs Implement' })
    await dialog.getByRole('switch', { name: 'Use the default of the installation' }).click()
    await dialog.getByLabel('Model').fill('sonnet')
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Saved', { exact: true })).toBeVisible()
  })

  test('an imported workflow shows read-only with its instruction and is exported', async ({ page }) => {
    const name = unique('Imported')
    await page.goto('/en-US/workflows')
    expect((await importYaml(page, yaml(name))).status).toBe(201)
    await page.reload()
    await page.getByRole('link', { name: new RegExp(name) }).click()
    await expect(page.getByRole('heading', { name, level: 1 })).toBeVisible()
    const flow = page.getByRole('region', { name: 'Flow' })
    await flow.getByText('Instruction Implement', { exact: true }).click()
    await expect(flow.getByText('Implement the plan.')).toBeVisible()
    await expect(flow).toContainText('Work: the agent may add tasks and suggestions')
    await expect(page.getByRole('button', { name: 'Save workflow' })).toHaveCount(0)

    const download = page.waitForEvent('download')
    await page.getByRole('button', { name: 'YAML', exact: true }).click()
    await page.getByRole('button', { name: 'Download YAML' }).click()
    const file = await download
    expect(file.suggestedFilename()).toMatch(/\.yaml$/)
    const text = await readFile(await file.path(), 'utf8')
    expect(text).toContain(name)
    expect(text).toContain('Implement the plan.')
  })

  test('Default is customized and a changed instruction is still there after a reload', async ({ page }) => {
    const instruction = unique('Build it with tests')
    await page.goto('/en-US/workflows')
    await page.getByRole('link', { name: /^Default .*Built in/ }).click()
    await page.getByRole('button', { name: 'Customize' }).click()
    await expect(page.getByRole('heading', { name: /^Edit Default \(own/, level: 1 })).toBeVisible()
    const step = page.getByRole('group', { name: /: Implement$/ })
    await step.getByRole('button', { expanded: false }).click()
    await step.getByLabel('Instruction').fill(instruction)
    const opening = page.getByRole('group', { name: /: Open PR$/ })
    await opening.getByRole('button', { expanded: false }).click()
    const publish = opening.getByRole('checkbox', { name: 'Let the runner open the pull request' })
    await expect(publish).toBeChecked()
    const opened = opening.getByLabel('Outcome key').first()
    await expect(opened).toHaveValue('opened')
    await opened.fill('published')
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(opening.getByText('Add the opened outcome to open_pr.')).toBeVisible()
    await opened.fill('opened')
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(page.getByText('Saved as revision 2')).toBeVisible()

    await page.reload()
    await step.getByRole('button', { expanded: false }).click()
    await expect(step.getByLabel('Instruction')).toHaveValue(instruction)
    await opening.getByRole('button', { expanded: false }).click()
    await expect(opened).toHaveValue('opened')
    await expect(publish).toBeChecked()

    await publish.press('Space')
    await page.getByRole('button', { name: 'Save workflow' }).click()
    await expect(page.getByText('Saved as revision 3')).toBeVisible()
    await page.reload()
    await opening.getByRole('button', { expanded: false }).click()
    await expect(publish).not.toBeChecked()

    await page.getByRole('link', { name: 'Back to the workflow' }).click()
    await page.getByRole('link', { name: 'Compare with current default' }).click()
    await expect(page.locator('[data-kind="added"]').filter({ hasText: instruction })).toBeVisible()
  })
})

test.describe('runners', () => {
  test('a runner is created, its token shows once, and it is paused and resumed', async ({ page }) => {
    const name = unique('box')
    await page.goto('/en-US/runners')
    await page.getByRole('button', { name: 'Set up a runner' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'Set up a runner' })
    await dialog.getByLabel('Name').fill(name)
    await dialog.getByLabel('Slots for claude').fill('2')
    await dialog.getByLabel('Runner priority').fill('7')
    await dialog.getByRole('button', { name: 'Create runner' }).click()

    const token = page.getByRole('dialog', { name: 'Token of the new runner' })
    await expect(token.getByLabel('Token')).toHaveValue(/^wkr_/)
    await token.getByRole('button', { name: 'I have copied it' }).click()
    await expect(token).toBeHidden()

    await page.reload()
    const row = page.getByRole('listitem').filter({ hasText: name }).first()
    await expect(row.getByTestId('runner-program-claude')).toContainText('0 of 2')
    await chooseFromMenu(row, 'Show details')
    await expect(row).toContainText('Runner priority 7')
    // The token is shown once. The server does not give it again.
    await expect(page.locator('input[value^="wkr_"]')).toHaveCount(0)

    await chooseFromMenu(row, 'Pause')
    await expect(page.getByText('Runner paused')).toBeVisible()
    await page.reload()
    await expect(page.getByRole('listitem').filter({ hasText: name }).first()).toContainText(
      'Paused: the machine can be switched off',
    )

    await chooseFromMenu(page.getByRole('listitem').filter({ hasText: name }).first(), 'Resume')
    await expect(page.getByText('Runner resumed')).toBeVisible()
    await page.reload()
    await expect(page.getByRole('listitem').filter({ hasText: name }).first()).not.toContainText('Paused')
    // Resume wrote the whole runner and kept the priority.
    await chooseFromMenu(page.getByRole('listitem').filter({ hasText: name }).first(), 'Show details')
    await expect(page.getByRole('listitem').filter({ hasText: name }).first()).toContainText(
      'Runner priority 7',
    )

    // Hours are saved and read back, and switching them off removes them.
    const openEdit = async () => {
      const item = page.getByRole('listitem').filter({ hasText: name }).first()
      await item.getByRole('button', { name: `Actions for ${name}` }).click()
      await page.getByRole('menuitem', { name: 'Edit' }).click()
      return page.getByRole('dialog', { name: 'Edit runner' })
    }
    let edit = await openEdit()
    await edit.getByRole('switch', { name: 'Only at certain hours' }).click()
    await edit.getByLabel('Start').fill('06:15')
    await edit.getByLabel('End').fill('07:45')
    await edit.getByLabel('Time zone').fill('Europe/Berlin')
    await edit.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Runner saved')).toBeVisible()
    await page.reload()
    edit = await openEdit()
    await expect(edit.getByRole('switch', { name: 'Only at certain hours' })).toBeChecked()
    await expect(edit.getByLabel('Start')).toHaveValue('06:15')
    await expect(edit.getByLabel('End')).toHaveValue('07:45')
    await expect(edit.getByLabel('Time zone')).toHaveValue('Europe/Berlin')
    await edit.getByRole('switch', { name: 'Only at certain hours' }).click()
    await edit.getByRole('button', { name: 'Save' }).click()
    await expect(edit).toHaveCount(0)

    // A paused runner can be deleted. Its entry is gone, also after a reload.
    const entry = page.getByRole('listitem').filter({ hasText: name }).first()
    await chooseFromMenu(entry, 'Pause')
    await entry.getByRole('button', { name: `Actions for ${name}` }).click()
    await page.getByRole('menuitem', { name: 'Delete' }).click()
    await page.getByRole('alertdialog').getByRole('button', { name: 'Delete runner' }).click()
    await expect(page.getByText('Runner deleted')).toBeVisible()
    await page.reload()
    await expect(page.getByRole('button', { name: 'Set up a runner' }).first()).toBeVisible()
    await expect(page.getByRole('listitem').filter({ hasText: name })).toHaveCount(0)
  })
})

test.describe('what blocks runs', () => {
  const overviewEntry = (page: Page, account: string) =>
    page.getByTestId('overview-blockers-accounts').getByRole('listitem').filter({ hasText: account })

  interface Runner {
    id: string
    name: string
  }

  test('a runner reports incomplete Codex credentials and recovers', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 800 })
    await page.goto('/en-US/runners')
    const name = unique('codex')
    const created = await call(page, 'POST', '/runners', {
      name,
      enabled: true,
      read_access: true,
      capacity: [{ agent_type: 'codex', slots: 1 }],
    })
    expect(created.status).toBe(201)
    const runner = created.body.runner as Runner
    // Node accepts request headers in the WebSocket options.
    const options = { headers: { Authorization: `Bearer ${created.body.token}` } }
    const socket = new WebSocket(
      apiUrl.replace(/^http/, 'ws') + '/v1/runner/connect',
      options as unknown as string[],
    )
    try {
      await new Promise<void>((resolve, reject) => {
        socket.onerror = () => reject(new Error('runner connection failed'))
        socket.onopen = () =>
          socket.send(
            JSON.stringify({
              type: 'hello',
              protocol: 5,
              version: '0.0.1',
              agent_types: ['codex'],
              runs: [],
              checks: [],
              workspaces: [],
              problems: [],
            }),
          )
        socket.onmessage = () => resolve()
      })
      const report = (status: object) =>
        socket.send(
          JSON.stringify({ type: 'sign_in_status', statuses: [{ agent_type: 'codex', ...status }] }),
        )
      report({ state: 'signed_out', reason: 'incomplete_credentials' })
      await page.reload()
      const row = page.getByRole('listitem').filter({ hasText: name }).first()
      await expect(row.getByTestId('codex-sign-out')).toContainText('incomplete')
      report({ state: 'signed_in', kind: 'subscription' })
      await chooseFromMenu(row, 'Show details')
      await expect(row.getByTestId('sign-in-codex')).toHaveText('Signed in')
      await expect(row.getByTestId('codex-sign-out')).toHaveCount(0)
    } finally {
      socket.close()
      await remove(page, { runner })
    }
  })

  // A runner and an account with unknown billing that is linked to it: the account blocks runs.
  // Each step reports what it created, so that the cleanup also works after a failed step.
  async function block(page: Page, account: string, created: { runner?: Runner; account?: string }) {
    const runner = await call(page, 'POST', '/runners', {
      name: unique('blocked'),
      enabled: true,
      read_access: true,
      capacity: [{ agent_type: 'claude', slots: 1 }],
    })
    expect(runner.status).toBe(201)
    created.runner = runner.body.runner as Runner
    const write = { family: 'anthropic', reserve_percent: 0, public_projects: false }
    expect(
      (await call(page, 'POST', '/provider-accounts', { name: account, billing: 'unknown', ...write }))
        .status,
    ).toBe(201)
    created.account = account
    const link = `/provider-accounts/${account}/runners/${created.runner.id}?replace=true`
    expect((await call(page, 'PUT', link)).status).toBe(200)
  }

  // The other tests share the database.
  async function remove(page: Page, { runner, account }: { runner?: Runner; account?: string }) {
    if (runner) {
      const replaced = await call(page, 'PUT', `/runners/${runner.id}`, {
        name: runner.name,
        enabled: false,
        read_access: true,
        capacity: [{ agent_type: 'claude', slots: 1 }],
      })
      expect(replaced.status).toBe(200)
      expect((await call(page, 'DELETE', `/runners/${runner.id}`)).status).toBe(204)
    }
    if (account) {
      expect((await call(page, 'DELETE', `/provider-accounts/${account}`)).status).toBe(204)
    }
  }

  for (const previous of [false, true]) {
    test(
      previous
        ? 'Open PR uses the agent on a 0.17 runner'
        : 'Open PR shows the verified reason, a published link and the draft wait',
      async ({ page }) => {
        test.setTimeout(90_000)
        const project = unique('publication')
        await createProject(page, project)
        const projects = await call(page, 'GET', '/projects?limit=200')
        const projectId = projects.body.items.find((item: { name: string }) => item.name === project).id
        const account = unique('publication')
        const created = await call(page, 'POST', '/runners', {
          name: unique('runner'),
          enabled: true,
          read_access: true,
          capacity: [{ agent_type: 'claude', slots: 1 }],
        })
        expect(created.status).toBe(201)
        const runner = created.body.runner as Runner
        const options = { headers: { Authorization: `Bearer ${created.body.token}` } }
        const socket = new WebSocket(
          apiUrl.replace(/^http/, 'ws') + '/v1/runner/connect',
          options as unknown as string[],
        )
        const send = (frame: object) => socket.send(JSON.stringify(frame))
        const reason = unique('The setting already exists')
        const head = 'a'.repeat(40)
        const diff = 'v1:' + 'b'.repeat(64)
        let empty = true
        let draft = false
        const publications: string[] = []
        let releaseDraft: (() => void) | undefined
        let publishedDraft = false
        let legacyJob = false
        try {
          await new Promise<void>((resolve, reject) => {
            socket.onerror = () => reject(new Error('runner connection failed'))
            socket.onopen = () =>
              send({
                type: 'hello',
                protocol: 5,
                version: previous ? '0.17.0' : '0.0.1',
                features: previous
                  ? ['accounts', 'repositories', 'checked_cleanup', 'pre_review']
                  : ['publication_v1'],
                agent_types: ['claude'],
                runs: [],
                checks: [],
                workspaces: [],
                problems: [],
              })
            socket.onmessage = () => resolve()
          })
          expect(
            (
              await call(page, 'POST', '/provider-accounts', {
                name: account,
                family: 'anthropic',
                reserve_percent: 0,
                billing: 'subscription',
                public_projects: true,
              })
            ).status,
          ).toBe(201)
          expect(
            (await call(page, 'PUT', `/provider-accounts/${account}/runners/${runner.id}?replace=true`))
              .status,
          ).toBe(200)
          send({
            type: 'sign_in_status',
            statuses: [{ agent_type: 'claude', state: 'signed_in', kind: 'subscription' }],
          })
          socket.onmessage = ({ data }) => {
            const frame = JSON.parse(data)
            const { run_id, lease, step_key } = frame
            if (frame.type === 'pre_review') {
              send({ type: 'pre_review_finished', check_id: frame.check_id, lease, status: 'indeterminate' })
              return
            }
            if (frame.type === 'check') {
              const finish = () =>
                send({ type: 'check_finished', check_id: frame.check_id, lease, outcome: 'ok' })
              if (publishedDraft && frame.action === 'merge_pull_request') releaseDraft = finish
              else finish()
              return
            }
            if (frame.type !== 'start') return
            send({ type: 'started', run_id, lease })
            const settings = JSON.stringify({ labels: ['from-plan'], draft: !draft })
            const publicText = empty
              ? { reason }
              : { summary: 'Updated settings', why: 'Requested', tests: 'Passed' }
            const results: Record<string, object> = {
              research: { outcome: 'no_questions', comment: 'Clear.' },
              plan: {
                outcome: 'planned',
                comment: 'Ready.',
                description: `Verify settings.\nPR settings: ${settings}`,
                branch: `feat/settings-${frame.task_number}`,
              },
              implement: { outcome: 'implemented', comment: `PR public: ${JSON.stringify(publicText)}` },
              review: { outcome: 'approved', comment: empty ? 'PR verified empty' : 'PR verified' },
              security: { outcome: 'approved', comment: 'Safe.' },
              open_pr: empty
                ? { outcome: 'verified_empty', comment: reason }
                : {
                    outcome: 'opened',
                    comment: 'Published.',
                    pull_request_url: `https://github.com/example/${project}/pull/${frame.task_number}`,
                  },
            }
            if (step_key === 'security' && draft)
              send({
                type: 'sign_in_status',
                statuses: [{ agent_type: 'claude', state: 'signed_out', reason: 'incomplete_credentials' }],
              })
            if (step_key === 'open_pr') {
              publications.push(frame.agent_type)
              if (frame.agent_type === 'runner') {
                const input = JSON.parse(frame.brief)
                publishedDraft = input.Draft
                expect(input.Labels ?? []).toEqual([])
              } else
                legacyJob =
                  frame.push && frame.brief.includes('Push the task branch and open the pull request')
            }
            const pushed = !empty && ['implement', 'review', 'security', 'open_pr'].includes(step_key)
            send({
              type: 'finished',
              run_id,
              lease,
              result: JSON.stringify(results[step_key]),
              checked_head: head,
              diff_identity: diff,
              change_identity: diff,
              pushed: pushed && step_key === 'implement',
              pushed_commit: pushed ? head : undefined,
              branch_moved: pushed && step_key === 'implement',
            })
          }
          for (const kind of previous ? ['ready'] : ['empty', 'ready', 'draft']) {
            empty = kind === 'empty'
            draft = kind === 'draft'
            const title = unique('Verify') + 'a'.repeat(120)
            const task = await call(page, 'POST', '/tasks', {
              project_id: projectId,
              title,
              description: `Verify.\nPR settings: ${JSON.stringify({ labels: [], draft })}`,
            })
            expect(task.status).toBe(201)
            const path = `/tasks/${task.body.id}`
            const read = async () => (await call(page, 'GET', path)).body
            await expect
              .poll(async () => {
                const task = await read()
                return task.pending_request?.id
                  ? 'ready'
                  : [
                      task.state,
                      task.step_key,
                      task.step_status,
                      task.attention_reason,
                      task.attention_detail,
                    ].join(' ')
              })
              .toBe('ready')
            expect(
              (
                await call(page, 'POST', path + '/respond', {
                  request_id: (await read()).pending_request.id,
                  outcome: 'approve',
                })
              ).status,
            ).toBe(200)
            if (draft) {
              await expect.poll(() => Boolean(releaseDraft)).toBe(true)
              expect(publishedDraft).toBe(true)
              expect((await read()).step_key).toBe('merge')
            }
            await expect
              .poll(async () => {
                const task = await read()
                return task.state === 'needs_attention' ? task.attention_detail : task.state
              })
              .toBe(draft ? 'active' : 'done')
            const comments = (await call(page, 'GET', path + '/comments')).body.items
            expect(comments).toContainEqual(
              expect.objectContaining({
                step_key: 'open_pr',
                kind: 'result',
                outcome: empty ? 'verified_empty' : 'opened',
              }),
            )
            await page.setViewportSize({ width: 360, height: 740 })
            await page.goto('/en-US' + path)
            if (previous) {
              await page.reload()
              await expect(
                page.getByText('An agent opened the pull request because the runner could not publish it.', {
                  exact: true,
                }),
              ).toBeVisible()
              await page.goto('/de-DE' + path)
              await expect(
                page.getByText(
                  'Ein Agent hat den Pull Request geöffnet, weil der Runner ihn nicht öffnen konnte.',
                  { exact: true },
                ),
              ).toBeVisible()
              await page.goto('/en-US' + path)
            }
            const link = page.getByRole('link', { name: 'Open the pull request' })
            if (empty) {
              await expect(page.getByText(reason).first()).toBeVisible()
              await expect(link).toHaveCount(0)
            } else {
              await expect(link).toHaveAttribute('href', (await read()).pull_request_url)
              if (draft) {
                publishedDraft = false
                releaseDraft?.()
                await expect.poll(async () => (await read()).state).toBe('done')
              }
            }
          }
          expect(publications).toEqual(previous ? ['claude'] : ['runner', 'runner', 'runner'])
          expect(legacyJob).toBe(previous)
        } finally {
          socket.close()
          expect(
            (
              await call(page, 'PUT', `/runners/${runner.id}`, {
                name: runner.name,
                enabled: false,
                read_access: true,
                capacity: [{ agent_type: 'claude', slots: 1 }],
              })
            ).status,
          ).toBe(200)
        }
      },
    )
  }
  test('an account with unknown billing is named until its billing is set', async ({ page }) => {
    const account = unique('unbilled')
    const created: { runner?: Runner; account?: string } = {}
    await page.goto('/en-US')
    try {
      await block(page, account, created)

      const entry = overviewEntry(page, account)
      await page.getByTestId('overview-blockers-accounts').getByRole('button').click()
      await expect(entry).toBeVisible()
      // The entry goes without a reload.
      const patched = await call(page, 'PATCH', `/provider-accounts/${account}`, { billing: 'subscription' })
      expect(patched.status).toBe(200)
      await expect(entry).toHaveCount(0)
    } finally {
      await remove(page, created)
    }
  })

  test('an account without a limit pause agrees with the scheduler', async ({ page }) => {
    const account = unique('available')
    const created: { runner?: Runner; account?: string } = {}
    await page.goto('/en-US/settings?tab=work')
    try {
      await block(page, account, created)
      const scheduler = await call(page, 'GET', '/scheduler')
      expect(scheduler.status).toBe(200)
      expect(scheduler.body.limit_pauses).not.toContainEqual(expect.objectContaining({ account }))
      await expect(page.getByText('No account is paused at the moment.')).toBeVisible()
      const accounts = await call(page, 'GET', '/provider-accounts')
      expect(accounts.body.items).toContainEqual(
        expect.objectContaining({ name: account, paused_until: null }),
      )
      await page.goto('/en-US/providers')
      const row = page.getByTestId(`provider-account-${account}`)
      await expect(row).toBeVisible()
      await expect(row).not.toContainText('Paused until')
    } finally {
      await remove(page, created)
    }
  })

  test('a change made before the event stream opens is shown', async ({ page }) => {
    const account = unique('unbilled')
    const created: { runner?: Runner; account?: string } = {}
    let release = () => {}
    const held = new Promise<void>((resolve) => {
      release = resolve
    })
    await page.route('**/v1/events', async (route) => {
      await held
      await route.continue()
    })
    const firstRead = page.waitForResponse((response) => response.url().endsWith('/v1/run-blockers'))
    await page.goto('/en-US')
    await (await firstRead).finished()
    try {
      // The line counts the problems. Another test may have left one.
      const line = page.getByTestId('overview-blockers-accounts')
      const before = await line.allTextContents()
      await block(page, account, created)
      expect(await line.allTextContents()).toEqual(before)
      release()
      await expect.poll(() => line.allTextContents()).not.toEqual(before)
      await line.getByRole('button').click()
      await expect(overviewEntry(page, account)).toBeVisible()
    } finally {
      release()
      await remove(page, created)
    }
  })

  test('the metrics of a deleted runner are not read again', async ({ page }) => {
    const account = unique('unbilled')
    const created: { runner?: Runner; account?: string } = {}
    let release = () => {}
    const held = new Promise<void>((resolve) => {
      release = resolve
    })
    await page.goto('/en-US?details=runners')
    try {
      await block(page, account, created)
      const { id, name } = created.runner!
      const metrics = `/v1/runners/${id}/metrics`

      // Installed only now: the stream of the first page is not held.
      await page.route('**/v1/events', async (route) => {
        await held
        await route.continue()
      })
      const firstRead = page.waitForResponse((response) => new URL(response.url()).pathname === metrics)
      await page.reload()
      await (await firstRead).finished()
      const card = page.getByTestId('overview-host').filter({ hasText: name })
      await expect(card).toBeVisible()

      // Without the stream the page does not learn of the delete.
      await remove(page, created)
      created.runner = undefined
      created.account = undefined

      const reads: string[] = []
      page.on('request', (request) => {
        if (new URL(request.url()).pathname === metrics) reads.push(request.url())
      })
      // The open of the stream reads everything again.
      release()
      await expect(card).toHaveCount(0)
      expect(reads).toEqual([])
    } finally {
      release()
      await remove(page, created)
    }
  })
})

test.describe('accounts of a runner', () => {
  test('two accounts of one program get their own slots on a runner', async ({ page }) => {
    const runner = unique('box')
    await page.goto('/en-US/runners')
    await page.getByRole('button', { name: 'Set up a runner' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'Set up a runner' })
    await dialog.getByLabel('Name').fill(runner)
    await dialog.getByLabel('Slots for claude').fill('1')
    await dialog.getByRole('button', { name: 'Create runner' }).click()
    await page
      .getByRole('dialog', { name: 'Token of the new runner' })
      .getByRole('button', { name: 'I have copied it' })
      .click()

    const accounts = [unique('claude'), unique('claude')]
    for (const account of accounts) {
      await page.goto('/en-US/providers')
      const card = page.getByTestId('provider-claude')
      await card.getByRole('button', { name: /Add account/ }).click()
      const add = page.getByRole('dialog', { name: 'Add an account for Claude Code' })
      await add.getByLabel('Account name').fill(account)
      await add.getByRole('checkbox', { name: runner }).check()
      await add.getByRole('button', { name: 'Add account' }).click()
      await expect(page.getByText('Account added')).toBeVisible()
    }

    await page.goto('/en-US/runners')
    const row = page.getByRole('listitem').filter({ hasText: runner }).first()
    await row.getByRole('button', { name: `Actions for ${runner}` }).click()
    await page.getByRole('menuitem', { name: 'Edit' }).click()
    const form = page.getByRole('dialog', { name: 'Edit runner' })
    await form.getByLabel(`Slots for claude, account ${accounts[1]}`).fill('3')
    await form.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByText('Runner saved')).toBeVisible()

    await page.reload()
    await row.getByRole('button', { name: `Actions for ${runner}` }).click()
    await page.getByRole('menuitem', { name: 'Edit' }).click()
    await expect(form.getByLabel(`Slots for claude, account ${accounts[0]}`)).toHaveValue('1')
    await expect(form.getByLabel(`Slots for claude, account ${accounts[1]}`)).toHaveValue('3')
  })
})

test.describe('renaming an account', () => {
  test('a workflow that names the account shows its new name', async ({ page }) => {
    const account = unique('old')
    const renamed = unique('new')
    const workflow = unique('flow')
    const post = (path: string, body: unknown) =>
      page.evaluate(
        async ([url, b]) => {
          const response = await fetch(url, {
            method: 'POST',
            credentials: 'include',
            headers: { 'Content-Type': 'application/json' },
            body: b,
          })
          return { status: response.status, body: await response.json() }
        },
        [`${apiUrl}/v1${path}`, JSON.stringify(body)] as const,
      )
    await page.goto('/en-US')
    expect(
      (
        await post('/provider-accounts', {
          name: account,
          family: 'anthropic',
          billing: 'subscription',
          reserve_percent: 0,
          public_projects: false,
        })
      ).status,
    ).toBe(201)
    const created = await post('/workflows', {
      name: workflow,
      steps: [
        {
          key: 'build',
          name: 'Build',
          type: 'agent',
          agent: { run: { provider: 'claude', account }, instruction: 'Build it.' },
          outcomes: [{ key: 'ok', to: 'next' }],
        },
      ],
    })
    expect(created.status).toBe(201)

    await page.goto('/en-US/providers')
    await chooseFromMenu(page.getByTestId(`provider-account-${account}`), 'Edit')
    const dialog = page.getByRole('dialog', { name: `Change the account ${account}` })
    await dialog.getByLabel('Account name').fill(renamed)
    await dialog.getByRole('button', { name: 'Save' }).click()
    await expect(page.getByTestId(`provider-account-${renamed}`)).toBeVisible()

    const read = await page.evaluate(
      async (url) => (await fetch(url, { credentials: 'include' })).json(),
      `${apiUrl}/v1/workflows/${created.body.id}`,
    )
    expect(read.steps[0].agent.run.account).toBe(renamed)
    await page.goto(`/en-US/workflows/${created.body.id}`)
    await expect(page.getByText(renamed).first()).toBeVisible()
  })
})

test.describe('removing an account', () => {
  test('a retained budget prevents reuse in the create dialog', async ({ page }) => {
    const account = unique('retired')
    await page.goto('/en-US')
    const budgets = await call(page, 'GET', '/budgets')
    expect(budgets.status).toBe(200)
    const previous = (budgets.body as components['schemas']['Budget'][]).map(
      ({ account, monthly_usd, daily_usd }) => ({ account, monthly_usd, daily_usd }),
    )
    const created = await call(page, 'POST', '/provider-accounts', {
      name: account,
      family: 'anthropic',
      billing: 'api',
      reserve_percent: 0,
      public_projects: false,
    })
    expect(created.status).toBe(201)
    let removed = false
    try {
      expect((await call(page, 'PUT', '/budgets', [...previous, { account, monthly_usd: 10 }])).status).toBe(
        200,
      )
      expect((await call(page, 'DELETE', `/provider-accounts/${account}`)).status).toBe(204)
      removed = true
      await page.goto('/en-US/providers')
      await page
        .getByTestId('provider-claude')
        .getByRole('button', { name: /Add account/ })
        .click()
      const dialog = page.getByRole('dialog')
      const name = dialog.getByLabel('Account name')
      await name.fill(account)
      await dialog.getByRole('button', { name: 'Add account' }).click()
      await expect(dialog).toContainText('Earlier records still use this name. Choose another one.')
      await expect(name).toHaveValue(account)
      await expect(page.getByTestId(`provider-account-${account}`)).toHaveCount(0)
      const accounts = await call(page, 'GET', '/provider-accounts')
      expect(accounts.status).toBe(200)
      expect(accounts.body.items).not.toContainEqual(expect.objectContaining({ name: account }))
    } finally {
      expect((await call(page, 'PUT', '/budgets', previous)).status).toBe(200)
      if (!removed) await call(page, 'DELETE', `/provider-accounts/${account}`)
    }
  })

  test('a workflow that names the account is named in the refusal', async ({ page }) => {
    const account = unique('named')
    const workflow = unique('flow')
    await page.goto('/en-US')
    const created = await call(page, 'POST', '/provider-accounts', {
      name: account,
      family: 'anthropic',
      billing: 'subscription',
      reserve_percent: 0,
      public_projects: false,
    })
    expect(created.status).toBe(201)
    const step = {
      key: 'build',
      name: 'Build',
      type: 'agent',
      agent: { run: { provider: 'claude', account }, instruction: 'Build it.' },
      outcomes: [{ key: 'ok', to: 'next' }],
    }
    expect((await call(page, 'POST', '/workflows', { name: workflow, steps: [step] })).status).toBe(201)

    await page.goto('/en-US/providers')
    await chooseFromMenu(page.getByTestId(`provider-account-${account}`), 'Remove')
    await page.getByRole('alertdialog').getByRole('button', { name: 'Remove' }).click()
    await expect(page.getByText(`The account ${account} is named by`)).toContainText(workflow)
    await expect(page.getByText('Reload and try again')).toHaveCount(0)
  })

  test('a refused removal keeps the runner and its slots, an accepted one takes both', async ({ page }) => {
    const account = unique('kept')
    let runner: { id: string; name: string } | undefined
    let workflow: string | undefined
    let added = false
    // The slots of the account on the runner, or nothing when it is not on it.
    const slots = async () => {
      const read = await call(page, 'GET', `/runners/${runner!.id}`)
      return (read.body.capacity as { account?: string; slots: number }[]).find((c) => c.account === account)
        ?.slots
    }
    await page.goto('/en-US')
    try {
      const created = await call(page, 'POST', '/runners', {
        name: unique('keeps'),
        enabled: true,
        read_access: true,
        capacity: [{ agent_type: 'claude', slots: 2 }],
      })
      expect(created.status).toBe(201)
      runner = created.body.runner as { id: string; name: string }
      const write = {
        family: 'anthropic',
        billing: 'subscription',
        reserve_percent: 0,
        public_projects: false,
      }
      expect((await call(page, 'POST', '/provider-accounts', { name: account, ...write })).status).toBe(201)
      added = true
      const link = `/provider-accounts/${account}/runners/${runner.id}?replace=true`
      expect((await call(page, 'PUT', link)).status).toBe(200)
      const flow = unique('names')
      const named = await call(page, 'POST', '/workflows', {
        name: flow,
        steps: [
          {
            key: 'build',
            name: 'Build',
            type: 'agent',
            agent: { run: { provider: 'claude', account }, instruction: 'Build it.' },
            outcomes: [{ key: 'ok', to: 'next' }],
          },
        ],
      })
      expect(named.status).toBe(201)
      workflow = named.body.id as string

      await page.goto('/en-US/providers')
      const row = page.getByTestId(`provider-account-${account}`)
      const onRunner = row.getByTestId(`account-runner-${runner.name}`)
      await expect(onRunner).toBeVisible()
      const remove = async () => {
        await chooseFromMenu(row, 'Remove')
        const answer = page.waitForResponse(
          (response) =>
            response.request().method() === 'DELETE' && response.url().includes('/provider-accounts/'),
        )
        await page.getByRole('alertdialog').getByRole('button', { name: 'Remove' }).click()
        return (await answer).status()
      }

      expect(await remove()).toBe(409)
      await expect(page.getByText(`The account ${account} is named by`)).toContainText(flow)
      await page.reload()
      await expect(onRunner).toBeVisible()
      expect(await slots()).toBe(2)

      expect((await call(page, 'DELETE', `/workflows/${workflow}`)).status).toBe(204)
      workflow = undefined
      expect(await remove()).toBe(204)
      added = false
      await expect(row).toHaveCount(0)
      await page.reload()
      await expect(page.getByTestId('default-run')).toBeVisible()
      await expect(row).toHaveCount(0)
      expect(await slots()).toBeUndefined()
    } finally {
      // The other tests share the database.
      if (workflow) await call(page, 'DELETE', `/workflows/${workflow}`)
      if (runner) {
        await call(page, 'PUT', `/runners/${runner.id}`, {
          name: runner.name,
          enabled: false,
          read_access: true,
          capacity: [],
        })
        await call(page, 'DELETE', `/runners/${runner.id}`)
      }
      if (added) await call(page, 'DELETE', `/provider-accounts/${account}?detach=true`)
    }
  })
})

test.describe('settings', () => {
  test('a token keeps its task creation access after reload at phone width', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 })
    await page.goto('/en-US/account?panel=api-keys')
    const name = unique('alerts')
    await page.getByRole('button', { name: 'New token', exact: true }).click()
    const dialog = page.getByRole('dialog', { name: 'New API token' })
    await dialog.getByLabel('Name').fill(name)
    await dialog.getByLabel('Access').selectOption('create_tasks')
    await expect(dialog).toContainText('A new task can start an agent run')
    expect(await dialog.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
    await dialog.getByRole('button', { name: 'Create token' }).click()
    await page
      .getByRole('dialog', { name: 'Your new API token' })
      .getByRole('button', { name: 'I have copied it' })
      .click()
    await page.reload()
    const list = page.getByRole('list', { name: 'Your API tokens' })
    await expect(list.getByRole('listitem').filter({ hasText: name })).toContainText('Access: Create tasks')
    expect(await list.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true)
  })

  test('a step warning must be below its stop', async ({ page }) => {
    await page.goto('/en-US/settings?tab=work')
    await page.getByLabel('Warn at weighted tokens').fill('300000')
    await page.getByLabel('Stop at weighted tokens').fill('300000')
    await page.getByLabel('Stop at weighted tokens').blur()
    await expect(page.getByText(/Set the warning below the stop for every step/)).toBeVisible()
    await expect(page.getByLabel('Warn at weighted tokens')).toHaveValue('300000')
  })
  test('the project for suggestions is kept by the server', async ({ page }) => {
    const name = unique('ideas')
    await createProject(page, name)
    await page.goto('/en-US/settings?tab=work')
    await page.getByLabel('Ideas about Windkraft itself').selectOption({ label: name })
    await expect(page.getByText('Settings saved')).toBeVisible()
    await page.reload()
    await expect(page.getByLabel('Ideas about Windkraft itself').locator('option:checked')).toHaveText(name)
  })

  test('a project that the settings name is not archived, and the refusal says why', async ({ page }) => {
    const name = unique('named')
    await createProject(page, name)
    const target = page.getByLabel('Ideas about Windkraft itself')
    await page.goto('/en-US/settings?tab=work')
    await target.selectOption({ label: name })
    await expect(page.getByText('Settings saved')).toBeVisible()

    await page.goto('/en-US/projects')
    await chooseFromMenu(page.getByRole('listitem').filter({ hasText: name }).first(), 'Archive')
    await page.getByRole('alertdialog').getByRole('button', { name: 'Archive project' }).click()
    await expect(page.getByText('The project cannot be archived while the settings name it')).toBeVisible()
    await expect(page.getByText('open tasks')).toHaveCount(0)

    // The database is shared with the other tests.
    await page.goto('/en-US/settings?tab=work')
    await target.selectOption({ label: 'None' })
    await expect(page.getByText('Settings saved')).toBeVisible()
  })

  test('the default of the installation stays after a reload', async ({ page }) => {
    await page.goto('/en-US/providers')
    const card = page.getByTestId('default-run')
    await card.getByRole('switch', { name: 'No default' }).click()
    await card.getByLabel('Provider').selectOption({ label: 'Codex' })
    await card.getByLabel('Model').fill('gpt-5.5')
    await card.getByRole('button', { name: 'Save the default' }).click()
    await expect(page.getByText('Default saved')).toBeVisible()
    await page.reload()
    await expect(page.getByTestId('default-run').getByLabel('Model')).toHaveValue('gpt-5.5')
  })
})

test.describe('notifications', () => {
  test('quiet hours are stored by the server', async ({ page }) => {
    await page.goto('/en-US/settings')
    const quiet = page.getByRole('switch', { name: 'Quiet hours' })
    const switched = page.waitForResponse(
      (r) => r.url().endsWith('/me/notifications') && r.request().method() === 'PUT',
    )
    await quiet.click()
    await switched
    await expect(quiet).toBeEnabled()
    await page.getByLabel('From').fill('23:15')
    // The switch has saved already and said so: wait for the answer to this save before the reload.
    const stored = page.waitForResponse(
      (r) => r.url().endsWith('/me/notifications') && r.request().method() === 'PUT',
    )
    await page.getByLabel('From').press('Enter')
    expect((await stored).status()).toBe(204)
    await page.reload()
    await expect(quiet).toBeChecked()
    await expect(page.getByLabel('From')).toHaveValue('23:15')
    // The account is shared by the tests of the worker: leave it as it was.
    await quiet.click()
    await expect(page.getByLabel('From')).toBeHidden()
  })
})

test.describe('opinions', () => {
  test('the models are saved in the settings and a round is started with them', async ({ page }) => {
    const name = unique('opinions')
    const title = unique('Ask about')
    await createProject(page, name)
    await createTask(page, name, title)

    await page.goto('/en-US/settings?tab=work')
    const card = page.locator('#opinions form')
    await expect(page.getByTestId('opinions-auto')).toContainText('starts a round by itself')
    await card.getByRole('button', { name: 'Add model' }).click()
    await card.getByRole('button', { name: 'Add model' }).click()
    await card.getByRole('group', { name: 'Model 2' }).getByLabel('Model', { exact: true }).fill('opus')
    await page.keyboard.press('Tab')
    await expect(page.getByText('Models saved').last()).toBeVisible()

    await page.goto('/en-US/tasks')
    await page.getByRole('link', { name: title }).first().click()
    const section = page.getByTestId('task-opinions')
    await page.getByRole('button', { name: 'More', exact: true }).click()
    await section.getByRole('button', { name: 'Ask several models' }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Start the round' }).click()
    await expect(page.getByText('Round started')).toBeVisible()
    await page.reload()
    await page.getByRole('button', { name: 'More', exact: true }).click()
    await expect(section.getByTestId('opinion-models').getByRole('listitem')).toHaveCount(2)
    await expect(section.getByTestId('opinion-models')).toContainText('opus')

    // The setting is shared by the run: leave it empty.
    await page.goto('/en-US/settings?tab=work')
    await card.getByRole('button', { name: 'Remove model 2' }).click()
    await card.getByRole('button', { name: 'Remove model 1' }).click()
    await page.keyboard.press('Tab')
    await expect(page.getByText('Models saved').last()).toBeVisible()
  })
})

test.describe('the usage review', () => {
  test('the weekly review is switched on and stays on after a reload', async ({ page }) => {
    await page.goto('/en-US/settings?tab=usage')
    const card = page.getByTestId('settings-usage-review')
    const weekly = card.getByRole('switch', { name: 'Review the usage every Monday at 06:00 UTC' })
    await weekly.click()
    await expect(page.getByText('The usage review setting was saved')).toBeVisible()
    await page.reload()
    await expect(weekly).toBeChecked()
    // The other tests of this installation expect it off.
    await weekly.click()
    await expect(page.getByText('The usage review setting was saved').last()).toBeVisible()
  })
})

test('the usage summary reads the selected step', async ({ page }) => {
  await page.goto('/de-DE/usage?step=review')
  await expect(page.getByTestId('usage-attribution')).toContainText('Tokens bis zum Abschluss')
  const request = page.waitForRequest((req) => new URL(req.url()).pathname === '/v1/usage/summary')
  await page.reload()
  expect(new URL((await request).url()).searchParams.get('step')).toBe('review')
})

test('a task keeps an explicit token allowance after reload', async ({ page }) => {
  const name = unique('allowance')
  const title = unique('Change allowance')
  await createProject(page, name)
  await createTask(page, name, title)
  await page.getByRole('link', { name: new RegExp(title) }).click()
  const more = page.getByRole('button', { name: 'More', exact: true })
  const edit = page.getByRole('button', { name: 'Edit the task' })
  await more.click()
  await edit.click()
  const dialog = page.getByRole('dialog', { name: 'Edit task' })
  const field = dialog.getByLabel('Weighted tokens per task')
  await field.fill('8')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog).toBeHidden()
  await page.reload()
  await more.click()
  await edit.click()
  await expect(field).toHaveValue('8')
})
