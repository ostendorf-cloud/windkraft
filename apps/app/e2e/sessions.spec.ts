import AxeBuilder from '@axe-core/playwright'
import type { Page } from '@playwright/test'
import { apiOrigin, expect, signIn, taskId, test } from './fixtures'

const liveSession = '0192f0a0-0000-7000-8000-000000000600'
const doneSession = '0192f0a0-0000-7000-8000-000000000601'
const liveRun = '0192f0a0-0000-7000-8000-000000000701'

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

    await page.getByLabel('Show').selectOption('running')
    await expect(page).toHaveURL(/scope=running/)
    await expect(page.getByRole('link', { name: /Fix login redirect/ })).toBeHidden()
    await page.getByLabel('Show').selectOption('all')

    await page.getByLabel('Runner').selectOption({ label: 'workstation' })
    await expect(page).toHaveURL(/runner=/)
    await expect(running).toBeVisible()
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

  test('a run is stopped after a question', async ({ page }) => {
    await page.goto(`/en-US/sessions/${liveSession}`)
    await page.getByRole('button', { name: 'Stop the run' }).click()
    const dialog = page.getByRole('alertdialog', { name: 'Stop the run?' })
    await expect(dialog).toContainText('The task then needs attention')
    await dialog.getByRole('button', { name: 'Stop the run' }).click()
    await expect(page.getByText('Run stopped')).toBeVisible()
    await expect(page.getByRole('button', { name: 'Stop the run' })).toHaveCount(0)
  })

  test('the task detail links to the terminal of the step that runs', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(1)}`)
    await page.getByRole('link', { name: 'Open the terminal' }).click()
    await expect(page).toHaveURL(new RegExp(`/sessions/${liveSession}\\?run=${liveRun}`))
    await expect(terminal(page, 2)).toBeVisible()
  })
})

test.describe('the terminal', () => {
  test('a finished run is read from its recording, in several steps, with colours', async ({ page }) => {
    await page.goto(`/en-US/sessions/${doneSession}`)
    const region = terminal(page, 1)
    await expect(region).toBeVisible()
    await expect(page.getByRole('status').filter({ hasText: 'Finished' })).toBeVisible()
    // The recording is larger than one answer of the mock: the client read until the size.
    await expect(region).toContainText('step 400:')
    await expect(region).toContainText('finished')

    // Colours come from the tokens of the app and change with the theme.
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
    await expect(page.getByText('80×24')).toBeVisible()
    await region.focus()
    await expect(region).toBeFocused()
    await region.evaluate((el) => (el.scrollTop = 0))
    await page.keyboard.press('PageDown')
    await expect.poll(() => region.evaluate((el) => el.scrollTop)).toBeGreaterThan(0)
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
    await page.getByRole('link', { name: 'Tasks' }).click()
    await expect.poll(open).toBe(0)
  })
})

test.describe('system comments with a code', () => {
  test('a known code shows the text of the app in the language of the person', async ({ page }) => {
    await page.goto(`/de-DE/tasks/${taskId(1)}`)
    await expect(
      page.getByText('Der Lauf wurde an einem Nutzungslimit angehalten. Er startet nach der Pause neu.'),
    ).toBeVisible()
    // An unknown code and no code show the body of the server.
    await expect(page.getByText('A note of a kind the app does not know.')).toBeVisible()
    await expect(page.getByText('A note without a code.')).toBeVisible()
  })

  test('in English a known code shows the text of the app too', async ({ page }) => {
    await page.goto(`/en-US/tasks/${taskId(1)}`)
    await expect(
      page.getByText('The run stopped at a usage limit. It starts again after the pause.'),
    ).toBeVisible()
  })
})

test.describe('web push', () => {
  test.use({ allowStatuses: [404] })

  // A browser in a test cannot reach a push service. The page gets a stand-in for the parts of the browser
  // that web push needs, and counts what the app asks of it.
  async function fakePush(page: Page) {
    await page.addInitScript(() => {
      const w = window as unknown as Record<string, unknown>
      const state = { asked: 0, subscribeKey: 0, subscription: null as unknown }
      w.__push = state
      const subscription = {
        endpoint: 'https://push.example.test/abc',
        toJSON() {
          return { endpoint: this.endpoint, keys: { p256dh: 'p256dh-key', auth: 'auth-key' } }
        },
        async unsubscribe() {
          state.subscription = null
          return true
        },
      }
      const registration = {
        pushManager: {
          getSubscription: async () => state.subscription,
          subscribe: async (options: { applicationServerKey: Uint8Array }) => {
            state.subscribeKey = options.applicationServerKey.length
            state.subscription = subscription
            return subscription
          },
        },
      }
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
    await expect(page.getByText('Push is not configured on this server.')).toBeVisible()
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
        const result = await new AxeBuilder({ page }).analyze()
        expect(
          result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`),
        ).toEqual([])
      })
    }
  }
})
