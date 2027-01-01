// SPDX-License-Identifier: Elastic-2.0

import type { Page, Route } from '@playwright/test'
import { accessibilityFindings, apiOrigin, chooseFromMenu, expect, signIn, taskId, test } from './fixtures'
import { ids, longLines, screenRows } from './mock-sessions'

const liveSession = '0192f0a0-0000-7000-8000-000000000600'
const doneSession = '0192f0a0-0000-7000-8000-000000000601'
const liveRun = '0192f0a0-0000-7000-8000-000000000701'
const legacyProject = '0192f0a0-0000-7000-8000-000000000011'

test.beforeEach(async ({ context }) => {
  await signIn(context)
})

const terminal = (page: Page, attempt: number) =>
  page.getByRole('region', { name: `Terminal output of attempt ${attempt}` })
const control = (path: string) => `${apiOrigin}/__mock/live/${path}`

test.describe('sessions', () => {
  test('the list shows the sessions, marks the running one and filters', async ({ page }) => {
    await page.goto('/en-US/sessions')
    const running = page.getByRole('link', { name: /Add cursor pagination/ })
    await expect(running).toBeVisible()
    await expect(running.locator('svg.rotor-turning')).toHaveCount(1)
    await expect(
      page.getByRole('link', { name: /Fix login redirect/ }).locator('svg.rotor-turning'),
    ).toHaveCount(0)

    await expect(running).toContainText('High thinking')
    await expect(page.getByRole('link', { name: /Fix login redirect/ })).not.toContainText('thinking')

    await page.getByLabel('Show', { exact: true }).selectOption('running')
    await expect(page).toHaveURL(/scope=running/)
    await expect(page.getByRole('link', { name: /Fix login redirect/ })).toBeHidden()
    await page.getByLabel('Show', { exact: true }).selectOption('all')

    await page.getByLabel('Runner').selectOption({ label: 'workstation' })
    await expect(page).toHaveURL(/runner=/)
    await expect(running).toBeVisible()
  })

  test('the rows and the session page name the project, and the filter is in the URL', async ({ page }) => {
    await page.goto('/en-US/sessions')
    const shop = page.getByRole('link', { name: /Add cursor pagination/ })
    const legacy = page.getByRole('link', { name: /Fix login redirect/ })
    await expect(shop.locator('[data-slot=item-description]')).toHaveText(/^\s*shop-api ·/)
    await expect(legacy.locator('[data-slot=item-description]')).toHaveText(/^\s*shop-legacy ·/)

    await page.getByLabel('Project').selectOption({ label: 'shop-api' })
    await expect(page).toHaveURL(/project=/)
    await expect(legacy).toBeHidden()
    await page.reload()
    await expect(shop).toBeVisible()
    await expect(legacy).toBeHidden()
    await expect(page.getByLabel('Project').locator('option:checked')).toHaveText('shop-api')

    await shop.click()
    await expect(page.locator('header p')).toHaveText(/^\s*shop-api ·/)
  })

  test('a project of the URL that is in no list keeps its entry', async ({ page }) => {
    await page.goto(`/en-US/sessions?project=${legacyProject}`)
    await expect(page.getByRole('link', { name: /Fix login redirect/ })).toBeVisible()
    await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeHidden()
    await expect(page.getByLabel('Project').locator('option:checked')).toHaveText('shop-legacy')
  })

  test('a turn of an earlier chat without a task and a sorting have their own tab title', async ({
    page,
  }) => {
    const change = (fields: Record<string, unknown>) => async (route: Route) => {
      const response = await route.fetch()
      await route.fulfill({ response, json: { ...(await response.json()), ...fields } })
    }
    const turn = { task_id: null, task_number: null, task_title: null }
    await page.route(`${apiOrigin}/v1/sessions/${liveSession}`, change({ ...turn, projects: [] }))
    await page.goto(`/en-US/sessions/${liveSession}`)
    await expect(page).toHaveTitle(/Earlier chat/)
    await expect(page).not.toHaveTitle(/null/)
    await page.goto(`/de-DE/sessions/${liveSession}`)
    await expect(page.getByRole('heading', { name: 'Früherer Chat', level: 1 })).toBeVisible()

    await page.route(
      `${apiOrigin}/v1/sessions/${doneSession}`,
      change({ ...turn, message_id: taskId(13), projects: [] }),
    )
    await page.goto(`/en-US/sessions/${doneSession}`)
    await expect(page).toHaveTitle(/Sorting/)
    await expect(page).not.toHaveTitle(/null/)
  })

  test('a session of a chat without a project fits a phone in the dark theme', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 800 })
    await page.emulateMedia({ colorScheme: 'dark' })
    const chat = { task_id: null, task_number: null, task_title: null, projects: [] }
    await page.route(`${apiOrigin}/v1/sessions?*`, async (route) => {
      const response = await route.fetch()
      const body = await response.json()
      body.items[0] = { ...body.items[0], ...chat }
      await route.fulfill({ response, json: body })
    })
    await page.route(`${apiOrigin}/v1/sessions/${liveSession}`, async (route) => {
      const response = await route.fetch()
      await route.fulfill({ response, json: { ...(await response.json()), ...chat } })
    })
    const overflow = () =>
      page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)

    await page.goto('/en-US/sessions')
    await expect(page.getByRole('link', { name: /Earlier chat/ })).toBeVisible()
    expect(await overflow()).toBeLessThanOrEqual(0)
    expect(await accessibilityFindings(page)).toEqual([])

    await page.getByRole('link', { name: /Earlier chat/ }).click()
    await expect(page.getByRole('heading', { name: 'Earlier chat', level: 1 })).toBeVisible()
    expect(await overflow()).toBeLessThanOrEqual(0)
    expect(await accessibilityFindings(page)).toEqual([])
  })

  test('a long project name stays inside its row on a phone', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 })
    const name = 'x'.repeat(150)
    await page.route(`${apiOrigin}/v1/sessions?*`, async (route) => {
      const response = await route.fetch()
      const body = await response.json()
      body.items[0].projects = [{ id: '0192f0a0-0000-7000-8000-000000000010', name }]
      await route.fulfill({ response, json: body })
    })
    await page.goto('/en-US/sessions')
    const row = page.getByRole('link', { name: /Add cursor pagination/ })
    const description = row.locator('[data-slot=item-description]')
    await expect(description).toContainText(name)
    const outer = (await row.boundingBox())!
    const inner = (await description.boundingBox())!
    expect(inner.x + inner.width).toBeLessThanOrEqual(outer.x + outer.width + 0.5)
    // Nothing of the line is cut off.
    expect(await description.evaluate((el) => el.scrollHeight - el.clientHeight)).toBeLessThanOrEqual(0)
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)
  })

  test('the filter for one task lives in the URL and can be cleared', async ({ page }) => {
    await page.goto(`/en-US/sessions?task=${taskId(2)}`)
    await expect(page.getByRole('link', { name: /Fix login redirect/ })).toBeVisible()
    await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeHidden()
    await page.getByRole('button', { name: /One task only/ }).click()
    await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeVisible()
    await expect(page).not.toHaveURL(/task=/)
  })

  test('the detail shows the runs with their state, outcome and failure', async ({ page }) => {
    await page.goto(`/en-US/sessions/${liveSession}`)
    await expect(page.getByRole('heading', { name: /Add cursor pagination/, level: 1 })).toBeVisible()
    const runs = page.getByRole('list').filter({ hasText: 'Attempt 1' })
    await expect(runs).toContainText('Attempt 1')
    await expect(runs).toContainText('Exited with an error code')
    await expect(runs).toContainText('The agent stopped with an error.')
    await expect(runs).toContainText('Exit code 2')
    await expect(runs).toContainText('Attempt 2')
    await expect(page.getByRole('link', { name: 'Open the task' })).toHaveAttribute(
      'href',
      /\/en-US\/tasks\//,
    )
  })

  test('a run whose program named no model shows its models as unknown', async ({ page }) => {
    const usage = {
      requests: 1,
      costed_requests: 0,
      input_tokens: 120,
      output_tokens: 30,
      cache_read_tokens: 0,
      cache_creation_tokens: 0,
      cache_share: 0,
      cost_usd: 0,
      models: [],
      approximate: true,
    }
    await page.route(`${apiOrigin}/v1/sessions/${liveSession}`, async (route) => {
      const response = await route.fetch()
      const body = await response.json()
      body.runs = body.runs.map((run: object, i: number) =>
        i === 0 ? { ...run, usage } : { ...run, usage: null },
      )
      await route.fulfill({ response, json: body })
    })

    await page.goto(`/en-US/sessions/${liveSession}`)
    await expect(page.getByTestId('run-usage')).toHaveAttribute('title', /Models: unknown\./)

    await page.goto(`/de-DE/sessions/${liveSession}`)
    await expect(page.getByTestId('run-usage')).toHaveAttribute('title', /Modelle: unbekannt\./)
  })

  test('a run is stopped after a question', async ({ page }) => {
    await page.goto(`/en-US/sessions/${liveSession}`)
    // Only the running run has a menu.
    const runs = page.getByRole('region', { name: 'Runs' }).getByRole('listitem')
    const menu = runs.getByRole('button', { name: /^Actions for / })
    await expect(menu).toHaveCount(1)
    await chooseFromMenu(
      runs.filter({ has: page.getByRole('button', { name: /^Actions for / }) }),
      'Stop the run',
    )
    const dialog = page.getByRole('alertdialog', { name: 'Stop the run?' })
    await expect(dialog).toContainText('The task then needs attention')
    await dialog.getByRole('button', { name: 'Stop the run' }).click()
    await expect(page.getByText('Run stopped')).toBeVisible()
    await expect(menu).toHaveCount(0)
  })

  test('the task detail links to the terminal of the step that runs', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(1)}`)
    await page.getByRole('link', { name: 'Open the terminal' }).click()
    await expect(page).toHaveURL(new RegExp(`/sessions/${liveSession}\\?run=${liveRun}`))
    await expect(terminal(page, 2)).toBeVisible()
  })
})

test.describe('the rules of a run', () => {
  test('a run shows the workflow version and the release, an older one its skills commit', async ({
    page,
  }) => {
    await page.goto(`/en-US/sessions/${liveSession}`)
    await expect(page.getByText('Release 0.9.0')).toBeVisible()
    await expect(page.getByRole('link', { name: 'Workflow revision 3' })).toHaveAttribute(
      'href',
      /\/en-US\/workflows\/0192f0a0-0000-7000-8000-000000000020$/,
    )

    await page.goto(`/en-US/sessions/${doneSession}`)
    await expect(page.getByText('Rules: https://github.com/example/skills at 3f2a9c1')).toBeVisible()
    await expect(page.getByText(/Release /)).toHaveCount(0)
  })
})

test.describe('the terminal', () => {
  test('a finished run is read from its recording, in several steps, with colors', async ({ page }) => {
    await page.goto(`/en-US/sessions/${doneSession}`)
    const region = terminal(page, 1)
    await expect(region).toBeVisible()
    await expect(page.getByRole('status').filter({ hasText: 'Finished' })).toBeVisible()
    // The recording is larger than one answer of the mock: the client read until the size.
    await expect(region).toContainText('step 400:')
    await expect(region).toContainText('finished')

    // Colors come from the tokens of the app and change with the theme.
    await region.evaluate((el) => (el.scrollTop = 0))
    await expect(region).toContainText('green line and red line')
    const green = region.getByText('green line')
    const color = await green.evaluate((el) => getComputedStyle(el).color)
    const plain = await region
      .getByText('step 1:')
      .first()
      .evaluate((el) => getComputedStyle(el).color)
    expect(color).not.toBe(plain)
  })

  test('the terminal has the fixed size of the run and can be reached with the keyboard', async ({
    page,
  }) => {
    await page.goto(`/en-US/sessions/${doneSession}`)
    const region = terminal(page, 1)
    await expect(region).toBeVisible()
    await expect(page.getByText('200×50')).toBeVisible()
    // Output that still loads would move the view to the end.
    await expect(region).toContainText('finished')
    await region.focus()
    await expect(region).toBeFocused()
    await region.evaluate((el) => (el.scrollTop = 0))
    await expect(region).toContainText('windkraft agent starting')
    // Chromium drops a key that is pressed while the smooth scroll of the key before still finishes.
    await region.evaluate((el) =>
      el.addEventListener('scrollend', () => {
        if (el.scrollTop > 0) el.setAttribute('data-scrolled', '')
      }),
    )
    await page.keyboard.press('PageDown')
    await expect(region).toHaveAttribute('data-scrolled')
    // Scrolling back is possible, and the first line is still there.
    await page.keyboard.press('Home')
    await expect(region).toContainText('windkraft agent starting')
  })

  test('the output of a live run follows, and stops following when asked', async ({ page, request }) => {
    await page.goto(`/en-US/sessions/${liveSession}`)
    const region = terminal(page, 2)
    await expect(page.getByRole('status').filter({ hasText: 'Live' })).toBeVisible()
    await expect(region).toContainText('live run started')

    await request.post(control('append?text=' + encodeURIComponent('tick 1\r\n')))
    await expect(region).toContainText('tick 1')

    // Many lines while following: the view stays at the end.
    await request.post(
      control(
        'append?text=' + encodeURIComponent(Array.from({ length: 60 }, (_, n) => `more ${n}\r\n`).join('')),
      ),
    )
    await expect(region).toContainText('more 59')
    const atEnd = () => region.evaluate((el) => el.scrollHeight - el.scrollTop - el.clientHeight < 2)
    await expect.poll(atEnd).toBe(true)

    // Not following: the view stays where it is.
    await page.getByRole('switch', { name: 'Follow output' }).click()
    await region.evaluate((el) => (el.scrollTop = 0))
    await request.post(
      control(
        'append?text=' + encodeURIComponent(Array.from({ length: 60 }, (_, n) => `later ${n}\r\n`).join('')),
      ),
    )
    await page.waitForTimeout(300)
    expect(await region.evaluate((el) => el.scrollTop)).toBe(0)
    await page.getByRole('switch', { name: 'Follow output' }).click()
    await expect.poll(atEnd).toBe(true)

    await request.post(control('end'))
    await expect(page.getByRole('status').filter({ hasText: 'Finished' })).toBeVisible()
  })

  test('a dropped connection opens again from the offset and no byte shows twice', async ({
    page,
    request,
  }) => {
    await page.goto(`/en-US/sessions/${liveSession}`)
    const region = terminal(page, 2)
    await expect(page.getByRole('status').filter({ hasText: 'Live' })).toBeVisible()
    await request.post(control('append?text=' + encodeURIComponent('before drop\r\n')))
    await expect(region).toContainText('before drop')

    await request.post(control('drop'))
    await expect(page.getByRole('status').filter({ hasText: 'Connection lost' })).toBeVisible()
    await request.post(control('append?text=' + encodeURIComponent('while away\r\n')))
    await expect(page.getByRole('status').filter({ hasText: 'Live' })).toBeVisible({ timeout: 10000 })
    await expect(region).toContainText('while away')
    await request.post(control('append?text=' + encodeURIComponent('after drop\r\n')))
    await expect(region).toContainText('after drop')

    const text = await region.innerText()
    expect(text.match(/before drop/g)).toHaveLength(1)
    expect(text.match(/live run started/g)).toHaveLength(1)
  })

  test('one connection per run: leaving the page closes it', async ({ page, request }) => {
    await page.goto(`/en-US/sessions/${liveSession}`)
    await expect(page.getByRole('status').filter({ hasText: 'Live' })).toBeVisible()
    const open = async () => ((await (await request.get(control('sockets'))).json()) as { open: number }).open
    await expect.poll(open).toBe(1)
    await page.getByRole('link', { name: 'Tasks', exact: true }).click()
    await expect.poll(open).toBe(0)
  })
})

test.describe('the terminal, harder cases', () => {
  const rowText = (page: Page, row: number) =>
    page.locator(`[data-row="${row}"]`).evaluate((el) => (el.textContent ?? '').trimEnd())

  test('has a dark surface with one palette in both themes', async ({ page }) => {
    for (const scheme of ['light', 'dark'] as const) {
      await page.emulateMedia({ colorScheme: scheme })
      await page.goto(`/en-US/sessions/${doneSession}`)
      const region = terminal(page, 1)
      await expect(region).toContainText('finished')
      expect(await region.evaluate((el) => getComputedStyle(el).backgroundColor)).toBe('rgb(13, 17, 23)')
      const green = region.getByText('green line')
      await region.press('Home')
      await expect(green).toBeVisible()
      expect(await green.evaluate((el) => getComputedStyle(el).color)).toBe('rgb(86, 211, 100)')
    }
  })

  test('draws a wide character in a box of two columns', async ({ page }) => {
    await page.goto(`/en-US/sessions/${doneSession}`)
    const region = terminal(page, 1)
    // The recording scrolls the terminal to its end when it arrives.
    await expect(region).toContainText('finished')
    await region.press('Home')
    const wide = region.getByText('漢', { exact: true })
    await expect(wide).toBeVisible()
    const column = await region.evaluate((el) => {
      const probe = document.createElement('span')
      probe.textContent = 'x'.repeat(20)
      probe.style.whiteSpace = 'pre'
      el.appendChild(probe)
      const width = probe.getBoundingClientRect().width / 20
      probe.remove()
      return width
    })
    const box = await wide.boundingBox()
    expect(Math.abs(box!.width - 2 * column)).toBeLessThan(1)
  })

  test('follow turns off when the person scrolls away and on when the end is reached', async ({ page }) => {
    await page.goto(`/en-US/sessions/${liveSession}`)
    const region = terminal(page, 2)
    const follow = page.getByRole('switch', { name: 'Follow output' })
    await expect(page.getByRole('status').filter({ hasText: 'Live' })).toBeVisible()
    await expect(follow).toBeChecked()
    await page.request.post(
      control(
        'append?text=' + encodeURIComponent(Array.from({ length: 80 }, (_, n) => `row ${n}\r\n`).join('')),
      ),
    )
    await expect(region).toContainText('row 79')
    await expect(follow).toBeChecked()

    await region.evaluate((el) => (el.scrollTop = 0))
    await expect(follow).not.toBeChecked()
    await region.evaluate((el) => (el.scrollTop = el.scrollHeight))
    await expect(follow).toBeChecked()
  })

  test('says that lines are not shown, downloads the whole recording and copies all', async ({
    page,
    context,
  }) => {
    await context.grantPermissions(['clipboard-read', 'clipboard-write'], {
      origin: process.env.E2E_APP_ORIGIN!,
    })
    await page.goto(`/en-US/sessions/${ids.longSession}`)
    const region = terminal(page, 1)
    await expect(page.getByRole('status').filter({ hasText: 'Finished' })).toBeVisible({ timeout: 15000 })
    await expect(page.getByText(/The first \d+ lines are not shown/)).toBeVisible()
    await expect(region).toContainText(`line ${longLines}`)

    const downloading = page.waitForEvent('download')
    await page.getByRole('button', { name: 'Download the recording' }).click()
    const file = await downloading
    expect(file.suggestedFilename()).toBe('run-1.log')
    const { readFile } = await import('node:fs/promises')
    const text = await readFile((await file.path())!, 'utf8')
    expect(text.startsWith('line 1\r\nline 2\r\n')).toBe(true)
    expect(text.trimEnd().endsWith(`line ${longLines}`)).toBe(true)

    await page.getByRole('button', { name: 'Copy all' }).click()
    await expect(page.getByText('Copied to the clipboard')).toBeVisible()
    const copied = await page.evaluate(() => navigator.clipboard.readText())
    expect(copied).toContain(`line ${longLines}`)
    expect(copied.startsWith('line 1\n')).toBe(false)
  })

  test('shows a full-screen redraw at 200 by 50 as the expected rows', async ({ page }) => {
    await page.goto(`/en-US/sessions/${ids.screenSession}`)
    const region = terminal(page, 1)
    await expect(page.getByText('200×50')).toBeVisible()
    await expect(page.getByRole('status').filter({ hasText: 'Finished' })).toBeVisible()
    await region.evaluate((el) => (el.scrollTop = 0))
    await expect(region).toContainText('full screen program')
    for (let row = 1; row <= 8; row += 1) {
      expect(await rowText(page, row - 1), `row ${row}`).toBe(screenRows[row] ?? '')
    }
    // The alternate screen has no scrollback: exactly 50 rows, and the last one is the status bar.
    await region.evaluate((el) => (el.scrollTop = el.scrollHeight))
    await expect(page.locator('[data-row="49"]')).toBeAttached()
    expect(await rowText(page, 49)).toBe(screenRows[50])
    await expect(page.locator('[data-row="50"]')).toHaveCount(0)
  })

  test('closes the websocket when the page goes away and opens it again from the offset', async ({
    page,
    request,
  }) => {
    await page.goto(`/en-US/sessions/${liveSession}`)
    const region = terminal(page, 2)
    await expect(page.getByRole('status').filter({ hasText: 'Live' })).toBeVisible()
    const open = async () => ((await (await request.get(control('sockets'))).json()) as { open: number }).open
    await expect.poll(open).toBe(1)

    await page.evaluate(() => window.dispatchEvent(new Event('pagehide')))
    await expect.poll(open).toBe(0)
    await request.post(control('append?text=' + encodeURIComponent('while hidden\r\n')))
    await page.evaluate(() => window.dispatchEvent(new Event('pageshow')))
    await expect(region).toContainText('while hidden')
    await expect.poll(open).toBe(1)
    expect((await region.innerText()).match(/while hidden/g)).toHaveLength(1)
  })

  test.describe('failures', () => {
    test.use({ allowStatuses: [404, 429] })

    test('an expired recording has a text of its own', async ({ page }) => {
      await page.goto(`/en-US/sessions/${ids.troubleSession}?run=${ids.expiredRun}`)
      await expect(
        page.getByRole('alert').filter({ hasText: 'The recording is no longer kept' }),
      ).toBeVisible()
    })

    test('a download of a recording that is gone says that it failed', async ({ page }) => {
      await page.goto(`/en-US/sessions/${ids.troubleSession}?run=${ids.expiredRun}`)
      await page.getByRole('button', { name: 'Download the recording' }).click()
      await expect(page.getByText('The recording could not be downloaded')).toBeVisible()
    })

    test('a run without output has a text of its own', async ({ page }) => {
      await page.goto(`/en-US/sessions/${ids.troubleSession}?run=${ids.emptyRun}`)
      await expect(page.getByText('The run wrote no output.')).toBeVisible()
      await expect(page.getByRole('status').filter({ hasText: 'No output' })).toBeVisible()
    })

    test('a refused connection ends in an error and does not reconnect forever', async ({ page }) => {
      await page.goto(`/en-US/sessions/${ids.troubleSession}?run=${ids.limitRun}`)
      await expect(
        page.getByRole('alert').filter({ hasText: 'The server refused the live connection' }),
      ).toBeVisible({
        timeout: 15000,
      })
      await expect(page.getByRole('status').filter({ hasText: 'connecting again' })).toHaveCount(0)
    })

    test('a run the server does not know ends in an error', async ({ page }) => {
      // The mock drops the run after the first read of the session.
      await page.goto(`/en-US/sessions/${ids.ghostSession}?run=${ids.ghostRun}`)
      await expect(page.getByRole('alert').filter({ hasText: 'This run was not found.' })).toBeVisible({
        timeout: 15000,
      })
    })
  })
})

test.describe('system comments with a code', () => {
  test('a known code shows the text of the app in the language of the person', async ({ page }) => {
    await page.goto(`/de-DE/tasks/${taskId(1)}`)
    await expect(
      page.getByText('Der Lauf wurde an einem Nutzungslimit angehalten. Nach der Pause startet er erneut.'),
    ).toBeVisible()
    // An unknown code and no code show the body of the server.
    await expect(page.getByText('A note of a kind the app does not know.')).toBeVisible()
    await expect(page.getByText('A note without a code.')).toBeVisible()
  })

  test('every code the engine writes has a text, with the detail of the server below it', async ({
    page,
  }) => {
    await page.goto(`/en-US/tasks/${taskId(1)}`)
    const comments = page.getByRole('region', { name: 'Comments' })
    const item = (text: string) => comments.getByRole('listitem').filter({ hasText: text })
    await expect(item('The run failed and is repeated once.')).toContainText('The agent exited with code 2.')
    await expect(item('The task continues on another runner from the pushed branch.')).not.toContainText(
      'the scheduler chooses',
    )
    await expect(item('The step changed while the task was there.')).not.toContainText(
      'The step changed. The task',
    )
    await expect(item('The result named new tasks, suggestions or reports.')).toHaveCount(1)
    await expect(item('The result reported this task again:')).toContainText('#9: Cache the order list')
    await expect(item('A report was not counted:')).toContainText('#99: There is no such task.')
    await expect(item('Closed as a duplicate of:')).toContainText('#3: Plan the export')
    await expect(item('but it was not closed:')).toContainText('Other tasks wait for this one.')
    await expect(item('Reopened by:')).toContainText('octocat')
    await expect(item('Retried by:')).toContainText('octocat')
    await expect(item('Moved to this step by:')).toContainText('octocat')
    await expect(item('The result created a new task.')).toContainText('#7: Split the importer')
    await expect(item('A suggestion became a task.')).toContainText('skill: #8 in shop-api: Add a lint rule')
    await expect(item('A suggestion stays as a note.')).toContainText('A hint about naming.')
    await expect(item('This one may be a duplicate.')).toContainText('#3: Plan the export')
    await expect(item('The step of the task no longer exists.')).toContainText(
      'The provider account "claude-opus" does not exist.',
    )
    await expect(item('The step keeps its approval and does not run')).not.toContainText('Review keeps')
    await expect(item('A changed line from the default branch is enough. It is reviewed again.')).toHaveCount(
      1,
    )
    await expect(item('The task went back for a conflict with the default branch.')).toContainText('2/10')
  })

  for (const scheme of ['light', 'dark'] as const) {
    for (const [locale, text] of [
      ['en-US', 'The runner found a secret in this run and kept it back.'],
      ['de-DE', 'Der Runner hat in diesem Lauf ein Geheimnis gefunden und es zurückgehalten.'],
    ] as const) {
      test(`a caught secret stays inside a phone, ${scheme} ${locale}`, async ({ page }) => {
        await page.emulateMedia({ colorScheme: scheme })
        await page.setViewportSize({ width: 360, height: 800 })
        await page.goto(`/${locale}/tasks/${taskId(1)}`)
        const item = page.getByRole('listitem').filter({ hasText: text })
        await expect(item).toContainText('A_VARIABLE_WITH_A_VERY_LONG_NAME')
        const overflow = await page.evaluate(
          () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
        )
        expect(overflow).toBeLessThanOrEqual(0)
      })
    }
  }

  for (const scheme of ['light', 'dark'] as const) {
    for (const [locale, text] of [
      ['en-US', 'Work that was not pushed stays on the old runner until the task is done or canceled.'],
      [
        'de-DE',
        'Was nicht gepusht ist, bleibt auf dem alten Runner, bis die Aufgabe erledigt oder abgebrochen ist.',
      ],
    ] as const) {
      test(`the runner that keeps work stays inside a phone, ${scheme} ${locale}`, async ({ page }) => {
        await page.emulateMedia({ colorScheme: scheme })
        await page.setViewportSize({ width: 360, height: 800 })
        await page.goto(`/${locale}/tasks/${taskId(1)}`)
        const item = page.getByRole('listitem').filter({ hasText: text })
        await expect(item).toContainText('build-runner-with-a-very-long-name')
        const overflow = await page.evaluate(
          () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
        )
        expect(overflow).toBeLessThanOrEqual(0)
      })
    }
  }

  test('the same texts exist in German', async ({ page }) => {
    await page.goto(`/de-DE/tasks/${taskId(1)}`)
    await expect(page.getByText('Der Lauf ist fehlgeschlagen und wird einmal wiederholt.')).toBeVisible()
    await expect(page.getByText('Das Ergebnis hat eine neue Aufgabe angelegt.')).toBeVisible()
    await expect(page.getByText('seine Freigabe gilt weiter')).toBeVisible()
    await expect(
      page.getByText(
        'Dafür genügt schon eine geänderte Zeile aus dem Standard-Branch. Oder der Vergleich war nicht möglich. Die Änderung wird deshalb erneut geprüft.',
      ),
    ).toBeVisible()
    await expect(
      page.getByText('Die Aufgabe läuft auf einem anderen Runner mit dem gepushten Branch weiter.'),
    ).toBeVisible()
    await expect(page.getByText('Der Schritt der Aufgabe existiert nicht mehr.')).toBeVisible()
  })

  test('in English a known code shows the text of the app too', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(1)}`)
    await expect(
      page.getByText('The run stopped at a usage limit. It starts again after the pause.'),
    ).toBeVisible()
  })
})

test.describe('web push', () => {
  // 404: no key. 401: the page asks once more after the sign-out.
  test.use({ allowStatuses: [404, 401] })

  // A browser in a test cannot reach a push service. The page gets a stand-in for the parts of the browser
  // that web push needs, and counts what the app asks of it.
  async function fakePush(page: Page) {
    await page.addInitScript(() => {
      const w = window as unknown as Record<string, unknown>
      const kept = () => sessionStorage.getItem('fake-subscription') === '1'
      const state = { asked: 0, subscribeKey: 0, subscription: null as unknown }
      w.__push = state
      const subscription = {
        endpoint: 'https://push.example.test/abc',
        toJSON() {
          return { endpoint: this.endpoint, keys: { p256dh: 'p256dh-key', auth: 'auth-key' } }
        },
        async unsubscribe() {
          state.subscription = null
          sessionStorage.removeItem('fake-subscription')
          return true
        },
      }
      const registration = {
        pushManager: {
          getSubscription: async () => state.subscription,
          subscribe: async (options: { applicationServerKey: Uint8Array }) => {
            state.subscribeKey = options.applicationServerKey.length
            state.subscription = subscription
            sessionStorage.setItem('fake-subscription', '1')
            return subscription
          },
        },
      }
      if (kept()) state.subscription = subscription
      Object.defineProperty(window, 'PushManager', { value: function PushManager() {}, configurable: true })
      const notification = Object.assign(function () {}, {
        permission: 'default',
        requestPermission: async () => {
          state.asked += 1
          notification.permission = 'granted'
          return 'granted'
        },
      })
      Object.defineProperty(window, 'Notification', { value: notification, configurable: true })
      Object.defineProperty(navigator, 'serviceWorker', {
        value: {
          register: async () => registration,
          ready: Promise.resolve(registration),
          getRegistration: async () => registration,
        },
        configurable: true,
      })
    })
  }

  const asked = (page: Page) =>
    page.evaluate(() => (window as unknown as { __push: { asked: number } }).__push.asked)
  const subscriptions = async (request: import('@playwright/test').APIRequestContext) =>
    (await (await request.get(`${apiOrigin}/__mock/push/subscriptions`)).json()) as {
      endpoint: string
      keys: { p256dh: string; auth: string }
      locale: string
    }[]

  test('the permission is asked after the click, the subscription has the key and the locale, and off deletes it', async ({
    page,
    request,
  }) => {
    await fakePush(page)
    await page.goto('/de-DE/tasks')
    await page.getByRole('button', { name: /Kontomenü/ }).click()
    const item = page.getByRole('menuitemcheckbox', { name: 'Auf diesem Gerät benachrichtigen' })
    await expect(item).toBeVisible()
    await expect(item).not.toBeChecked()
    // Nothing was asked yet: not at load and not when the menu opened.
    expect(await asked(page)).toBe(0)

    await item.click()
    await expect(item).toBeChecked()
    expect(await asked(page)).toBe(1)
    const [subscription] = await subscriptions(request)
    expect(subscription).toEqual({
      endpoint: 'https://push.example.test/abc',
      keys: { p256dh: 'p256dh-key', auth: 'auth-key' },
      locale: 'de-DE',
    })
    // The key of the API goes to the browser as 65 bytes.
    expect(
      await page.evaluate(
        () => (window as unknown as { __push: { subscribeKey: number } }).__push.subscribeKey,
      ),
    ).toBe(65)

    await item.click()
    await expect(item).not.toBeChecked()
    expect(await subscriptions(request)).toEqual([])
  })

  const enable = async (page: Page) => {
    await page.getByRole('button', { name: /Account menu/ }).click()
    const item = page.getByRole('menuitemcheckbox', { name: 'Notify me on this device' })
    await item.click()
    await expect(item).toBeChecked()
    await page.keyboard.press('Escape')
    await expect(item).toBeHidden()
  }
  const browserHasSubscription = (page: Page) =>
    page.evaluate(
      () => (window as unknown as { __push: { subscription: unknown } }).__push.subscription !== null,
    )

  test('signing out removes the subscription on the server and in the browser', async ({ page, request }) => {
    await fakePush(page)
    await page.goto('/en-US/tasks')
    await enable(page)
    expect(await subscriptions(request)).toHaveLength(1)
    expect(await browserHasSubscription(page)).toBe(true)

    await page.getByRole('button', { name: /Account menu/ }).click()
    await page.getByRole('menuitem', { name: 'Sign out' }).click()
    await expect(page).toHaveURL(/\/en-US\/login/)
    expect(await subscriptions(request)).toEqual([])
    expect(await browserHasSubscription(page)).toBe(false)
  })

  test('a subscription of another person is removed and the setting shows off', async ({ page, request }) => {
    await fakePush(page)
    await page.goto('/en-US/tasks')
    await enable(page)
    expect(await subscriptions(request)).toHaveLength(1)

    // Another person is signed in on the same device.
    await request.post(`${apiOrigin}/__mock/other-user`)
    await page.reload()
    await page.getByRole('button', { name: /Account menu/ }).click()
    const item = page.getByRole('menuitemcheckbox', { name: 'Notify me on this device' })
    await expect(item).toBeVisible()
    await expect(item).not.toBeChecked()
    await expect.poll(() => browserHasSubscription(page)).toBe(false)
    expect(await subscriptions(request)).toEqual([])
  })

  test('a subscription of the person before does not stay when the session ended without a sign-out', async ({
    page,
    request,
    context,
  }) => {
    await fakePush(page)
    await page.goto('/en-US/tasks')
    await enable(page)
    expect(await browserHasSubscription(page)).toBe(true)

    // The session ends: no click on "Sign out". Another person signs in and never opens the menu.
    await context.clearCookies()
    await page.reload()
    await expect(page).toHaveURL(/\/en-US\/login/)
    await request.post(`${apiOrigin}/__mock/other-user`)
    await signIn(context)
    await page.goto('/en-US/tasks')
    await expect(page.getByRole('link', { name: /Add cursor pagination/ })).toBeVisible()
    await expect.poll(() => browserHasSubscription(page)).toBe(false)
    expect(await subscriptions(request)).toEqual([])
  })

  test('the browser subscription ends when the API says the session is gone', async ({ page, context }) => {
    await fakePush(page)
    await page.goto('/en-US/tasks')
    await enable(page)
    expect(await browserHasSubscription(page)).toBe(true)
    await context.clearCookies()
    await page
      .getByRole('navigation', { name: 'Main navigation' })
      .getByRole('link', { name: /^Inbox/ })
      .click()
    await expect(page).toHaveURL(/\/en-US\/login/)
    await expect.poll(() => browserHasSubscription(page)).toBe(false)
  })

  test('switching the language tells the server the new language', async ({ page, request }) => {
    await fakePush(page)
    await page.goto('/en-US/tasks')
    await enable(page)
    expect((await subscriptions(request))[0]?.locale).toBe('en-US')

    await page.getByRole('button', { name: /Account menu/ }).click()
    await page.getByRole('menuitem', { name: 'Language' }).click()
    await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
    await expect(page).toHaveURL(/\/de-DE\/tasks/)
    await expect.poll(async () => (await subscriptions(request))[0]?.locale).toBe('de-DE')
    expect(await subscriptions(request)).toHaveLength(1)
  })

  test('the settings switch subscribes and unsubscribes this browser', async ({ page, request }) => {
    await fakePush(page)
    await page.goto('/en-US/settings#notifications')
    const toggle = page.getByRole('switch', { name: 'Notify me in this browser' })
    await expect(toggle).not.toBeChecked()
    expect(await asked(page)).toBe(0)
    await toggle.click()
    await expect(toggle).toBeChecked()
    expect(await asked(page)).toBe(1)
    expect(await subscriptions(request)).toHaveLength(1)
    await toggle.click()
    await expect(toggle).not.toBeChecked()
    expect(await subscriptions(request)).toHaveLength(0)
  })

  test('settings explain when the app needs to be installed', async ({ page }) => {
    await page.addInitScript(() => {
      Reflect.deleteProperty(window, 'PushManager')
      Object.defineProperty(navigator, 'standalone', { value: false })
    })
    await page.goto('/en-US/settings#notifications')
    await expect(page.getByRole('switch', { name: 'Notify me in this browser' })).toBeDisabled()
    await expect(page.getByText(/On an iPhone or iPad/)).toBeVisible()
    await expect(page.getByText(/This browser cannot receive/)).toHaveCount(0)
  })

  test('without a key from the API the setting says that push is not configured', async ({
    page,
    request,
  }) => {
    await fakePush(page)
    await request.post(`${apiOrigin}/__mock/push/none`)
    await page.goto('/en-US/tasks')
    await page.getByRole('button', { name: /Account menu/ }).click()
    const item = page.getByRole('menuitemcheckbox', { name: 'Notify me on this device' })
    await expect(item).toBeDisabled()
    await expect(page.getByText('This server does not send push notifications.')).toBeVisible()
    await page.goto('/en-US/settings#notifications')
    await expect(page.getByRole('switch', { name: 'Notify me in this browser' })).toBeDisabled()
    await expect(page.getByText(/This server does not send push notifications/)).toBeVisible()
    expect(await asked(page)).toBe(0)
  })
})

test.describe('accessibility of the sessions and the terminal', () => {
  const views = [
    ['sessions', '/en-US/sessions'],
    ['session with a live run', `/en-US/sessions/${liveSession}`],
    ['session with a finished run', `/en-US/sessions/${doneSession}`],
  ] as const

  for (const scheme of ['light', 'dark'] as const) {
    for (const [name, path] of views) {
      test(`${name} has no finding in ${scheme} mode`, async ({ page }) => {
        await page.emulateMedia({ colorScheme: scheme })
        await page.goto(path)
        await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
        if (name === 'session with a finished run') await expect(terminal(page, 1)).toContainText('finished')
        if (name === 'session with a live run')
          await expect(page.getByRole('status').filter({ hasText: 'Live' })).toBeVisible()
        expect(await accessibilityFindings(page)).toEqual([])
      })
    }
  }
})

test.describe('what a run started with', () => {
  const doneTask = taskId(2)

  test('a run shows the size of its brief, its plugins and its skills, and opens to the names', async ({
    page,
  }) => {
    await page.goto(`/en-US/sessions/${doneSession}`)
    const context = page.getByTestId('run-context')
    const toggle = context.getByRole('button', { name: /2 plugins · 3 skills used/ })
    await expect(toggle).toContainText('Brief')
    await expect(context.getByText('conventions@example 1.4.0')).toBeHidden()
    await toggle.press('Enter')
    await expect(context.getByText('conventions@example 1.4.0')).toBeVisible()
    await expect(context.getByText('conventions:go')).toBeVisible()
    expect(await accessibilityFindings(page)).toEqual([])
  })

  test('none and unknown read differently', async ({ page }) => {
    await page.goto(`/en-US/sessions/${liveSession}`)
    // The failed run has none of both, the live run has no known value and shows nothing.
    const context = page.getByTestId('run-context')
    await expect(context).toHaveCount(1)
    await expect(context).toContainText('No plugins · No skills used')
    await expect(context.getByRole('button')).toHaveCount(0)
  })

  test('a long name stays inside the page on a phone, on the session and on the task', async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 800 })
    const overflow = () =>
      page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
    await page.goto(`/en-US/sessions/${doneSession}`)
    await page.getByTestId('run-context').getByRole('button').click()
    await expect(page.getByTestId('run-context').getByText('x'.repeat(200))).toBeVisible()
    await expect(page.getByTestId('run-context').getByText(`${'p'.repeat(192)}@example`)).toBeVisible()
    expect(await overflow()).toBeLessThanOrEqual(0)

    await page.goto(`/en-US/tasks/${doneTask}`)
    const names = page.getByTestId('task-run-names')
    await expect(names).toContainText('known for 4 of 8 runs')
    await expect(names).toContainText('Used skills: none')
    await expect(page.getByTestId('task-usage')).toContainText('40 kB average')
    expect(await overflow()).toBeLessThanOrEqual(0)
  })
})
