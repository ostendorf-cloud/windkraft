// SPDX-License-Identifier: Elastic-2.0

import { apiOrigin, expect, signIn, test } from './fixtures'

const name = `build-${'x'.repeat(54)}`

const cases = [
  {
    locale: 'en-US',
    actions: /^Actions for /,
    edit: 'Edit',
    save: 'Save',
    only: 'Only at certain hours',
    add: 'Add hours',
    from: 'Start',
    to: 'End',
    workdays: ['Mon', 'Tue', 'Wed', 'Thu', 'Fri'],
    saturday: 'Sat',
    badge: 'Outside its hours',
    again: /Takes work again \S+/,
    details: 'Show details',
    line: 'Mon–Fri 18:00–23:00',
  },
  {
    locale: 'de-DE',
    actions: /^Aktionen für /,
    edit: 'Bearbeiten',
    save: 'Speichern',
    only: 'Nur zu bestimmten Zeiten',
    add: 'Zeiten hinzufügen',
    from: 'Beginn',
    to: 'Ende',
    workdays: ['Mo', 'Di', 'Mi', 'Do', 'Fr'],
    saturday: 'Sa',
    badge: 'Außerhalb der Zeiten',
    again: /Nimmt wieder Arbeit an: \S+/,
    details: 'Details zeigen',
    line: 'Mo–Fr 18:00–23:00',
  },
]

for (const text of cases) {
  test(`set two windows of a runner and remove the hours, ${text.locale}`, async ({ context, page }) => {
    await signIn(context)
    await page.route(`${apiOrigin}/v1/runners?*`, async (route) => {
      const response = await route.fetch()
      const body = await response.json()
      body.items[0].name = name
      body.items[0].connected = false
      body.items[0].last_seen_at = '2026-01-05T10:00:00Z'
      await route.fulfill({ response, json: body })
    })
    await page.setViewportSize({ width: 360, height: 740 })
    const fits = async () =>
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
    const openEdit = async () => {
      await page.getByRole('button', { name: text.actions }).click()
      await page.getByRole('menuitem', { name: text.edit }).click()
    }

    await page.goto(`/${text.locale}/runners`)
    await expect(page.getByRole('heading', { name })).toBeVisible()
    const disconnected = page.getByTestId('runner-disconnected')
    const before = await disconnected.count()
    await openEdit()
    const dialog = page.getByRole('dialog')
    await dialog.getByRole('switch', { name: text.only }).click()
    await dialog.getByRole('button', { name: text.add }).click()
    const second = dialog.getByTestId('runner-hours-window').nth(1)
    // A new window starts with the working days: the second one gets Saturday only.
    for (const day of text.workdays) await second.getByRole('button', { name: day, exact: true }).click()
    await second.getByRole('button', { name: text.saturday, exact: true }).click()
    await second.getByLabel(text.from).fill('00:00')
    await second.getByLabel(text.to).fill('00:00')
    await fits()
    // A narrower time field cuts off AM and PM of a 12-hour clock: each is as wide as its content.
    for (const input of await dialog.locator('input[type=time]').all()) {
      const cut = await input.evaluate((element) => {
        const copy = element.cloneNode() as HTMLInputElement
        copy.style.width = 'max-content'
        element.parentElement!.append(copy)
        const missing = copy.getBoundingClientRect().width - element.getBoundingClientRect().width
        copy.remove()
        return missing
      })
      expect(cut).toBeLessThanOrEqual(0)
    }
    const written = page.waitForRequest((request) => request.method() === 'PUT')
    await dialog.getByRole('button', { name: text.save }).click()
    expect((await written).postDataJSON().hours.windows).toEqual([
      { days: ['mon', 'tue', 'wed', 'thu', 'fri'], from: '18:00', to: '23:00' },
      { days: ['sat'], from: '00:00', to: '00:00' },
    ])
    await expect(dialog).toHaveCount(0)

    await expect(page.getByTestId('runner-state').first()).toContainText(text.badge)
    await expect(page.getByTestId('runner-pause')).toContainText(text.again)
    // Outside its hours a machine that is off is no fault.
    await expect(disconnected).toHaveCount(before - 1)
    await expect(page.getByRole('heading', { name })).toBeVisible()
    await page.getByRole('button', { name: text.actions }).click()
    await page.getByRole('menuitem', { name: text.details }).click()
    await expect(page.getByTestId('runner-details')).toContainText(text.line)
    await fits()

    await openEdit()
    await dialog.getByRole('switch', { name: text.only }).click()
    const removed = page.waitForRequest((request) => request.method() === 'PUT')
    await dialog.getByRole('button', { name: text.save }).click()
    expect((await removed).postDataJSON().hours).toBeNull()
    await expect(page.getByTestId('runner-state').first()).not.toContainText(text.badge)
    await expect(page.getByTestId('runner-pause')).toHaveCount(0)
  })
}
