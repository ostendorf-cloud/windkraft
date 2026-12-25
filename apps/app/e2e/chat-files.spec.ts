// SPDX-License-Identifier: Elastic-2.0

import type { APIRequestContext, Page } from '@playwright/test'
import { accessibilityFindings, apiOrigin, expect, signIn, test } from './fixtures'
import { longTitle } from './mock-orchestrator.ts'

test.beforeEach(async ({ page: _page, context }) => {
  await signIn(context)
})

const fill = (request: APIRequestContext, query = '') => request.post(`${apiOrigin}/__mock/chat?${query}`)

// One transparent pixel.
const png = Buffer.from(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==',
  'base64',
)
const log = {
  name: `${longTitle.replaceAll(' ', '')}.log`,
  mimeType: 'text/plain',
  buffer: Buffer.from('boom'),
}
const shot = { name: 'screen.png', mimeType: 'image/png', buffer: png }

const sideways = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)

/** Drops or pastes a text file into the field, as the browser does. */
async function give(page: Page, how: 'drop' | 'paste', name: string) {
  await page.getByRole('textbox', { name: 'What should happen?' }).evaluate(
    (field, [kind, fileName]) => {
      const data = new DataTransfer()
      data.items.add(new File(['from the clipboard'], fileName!, { type: 'text/plain' }))
      const init = { bubbles: true, cancelable: true }
      field.dispatchEvent(
        kind === 'drop'
          ? new DragEvent('drop', { ...init, dataTransfer: data })
          : new ClipboardEvent('paste', { ...init, clipboardData: data }),
      )
    },
    [how, name],
  )
}

test('a paste with text and a picture of it goes into the field as text', async ({ page, request }) => {
  await fill(request)
  await page.goto('/en-US/chat')
  await expect(page.getByRole('button', { name: 'Attach files' })).toBeVisible()
  const prevented = await page.getByRole('textbox', { name: 'What should happen?' }).evaluate((field) => {
    const data = new DataTransfer()
    data.setData('text/plain', 'a cell of a table')
    data.items.add(new File(['picture'], 'image.png', { type: 'image/png' }))
    const event = new ClipboardEvent('paste', { bubbles: true, cancelable: true, clipboardData: data })
    field.dispatchEvent(event)
    return event.defaultPrevented
  })
  // Not prevented: the browser inserts the text itself.
  expect(prevented).toBe(false)
  await expect(page.getByRole('list', { name: 'Files' })).toHaveCount(0)
})

test('a person attaches files, sends them, shows a picture and deletes a file', async ({ page, request }) => {
  await page.setViewportSize({ width: 360, height: 740 })
  await fill(request)
  await page.goto('/en-US/chat')
  await page.getByTestId('chat-file-input').setInputFiles([shot, log])
  await give(page, 'drop', 'dropped.txt')
  await give(page, 'paste', 'pasted.txt')
  const field = page.getByRole('list', { name: 'Files' }).last()
  await expect(field.getByRole('listitem')).toHaveCount(4)
  await expect(field.getByText('Ready to send')).toHaveCount(4)
  await page.getByRole('button', { name: 'Remove dropped.txt' }).click()
  await expect(field.getByRole('listitem')).toHaveCount(3)
  expect(await sideways(page)).toBe(0)
  expect(await accessibilityFindings(page)).toEqual([])

  await page.getByRole('textbox', { name: 'What should happen?' }).fill('See the files.')
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  const sent = page.getByRole('article').last()
  await expect(sent.getByRole('listitem')).toHaveCount(3)
  await expect(sent.getByRole('link', { name: `Download ${log.name}` })).toHaveAttribute(
    'href',
    /\/v1\/orchestrator\/files\//,
  )
  await expect(sent.getByRole('button', { name: `Show ${log.name}` })).toHaveCount(0)
  expect(await sideways(page)).toBe(0)

  await sent.getByRole('button', { name: 'Show screen.png' }).click()
  const dialog = page.getByRole('dialog')
  await expect(dialog.getByRole('img', { name: 'screen.png' })).toHaveAttribute(
    'src',
    /^data:image\/png;base64,/,
  )
  await page.keyboard.press('Escape')
  await expect(dialog).toHaveCount(0)

  await sent.getByRole('button', { name: 'Delete file screen.png' }).click()
  const confirm = page.getByRole('alertdialog')
  await expect(confirm).toContainText('cannot be undone')
  await expect(confirm).toContainText('dumps')
  await confirm.getByRole('button', { name: 'Delete file' }).click()
  await expect(sent.getByText('Deleted by a person')).toBeVisible()
  await expect(sent.getByRole('button', { name: 'Show screen.png' })).toHaveCount(0)
})

// The server refuses a file, or fails once. The browser logs both.
test.describe('an upload that fails', () => {
  test.use({ allowStatuses: [400, 503] })

  test('a file that is not taken says why, and the text stays', async ({ page, request }) => {
    await fill(request)
    await page.goto('/en-US')
    const text = page.getByRole('textbox', { name: 'What should happen?' })
    await text.fill('Keep me.')
    const input = page.getByTestId('chat-file-input')
    await input.setInputFiles({
      name: 'big.log',
      mimeType: 'text/plain',
      buffer: Buffer.alloc(10_485_761, 'a'),
    })
    await expect(page.getByRole('alert').filter({ hasText: 'larger than 10 MB' })).toBeVisible()
    await input.setInputFiles({
      name: 'tool.bin',
      mimeType: 'application/octet-stream',
      buffer: Buffer.from([0, 1]),
    })
    await expect(page.getByText('The file is not a PNG, JPEG, WebP, PDF or text file.')).toBeVisible()
    // A failed file is not left out without a word.
    await expect(page.getByRole('button', { name: 'Send', exact: true })).toBeDisabled()
    await page.getByRole('button', { name: 'Remove tool.bin' }).click()
    await input.setInputFiles([1, 2, 3, 4, 5, 6].map((n) => ({ ...log, name: `${n}.log` })))
    await expect(page.getByRole('alert').filter({ hasText: '5 files at most' })).toBeVisible()
    await expect(page.getByRole('list', { name: 'Files' }).getByRole('listitem')).toHaveCount(5)
    await expect(text).toHaveValue('Keep me.')
  })

  test('an upload that did not arrive can be tried again', async ({ page, request }) => {
    await fill(request)
    await page.goto('/en-US/chat')
    await page.route(
      '**/v1/orchestrator/files?*',
      (route) =>
        route.fulfill({
          status: 503,
          headers: {
            'Access-Control-Allow-Origin': new URL(page.url()).origin,
            'Access-Control-Allow-Credentials': 'true',
          },
        }),
      { times: 1 },
    )
    await page.getByTestId('chat-file-input').setInputFiles(shot)
    await expect(page.getByText('The server had an error. Try again later.')).toBeVisible()
    await page.getByRole('button', { name: 'Try again to upload screen.png' }).click()
    await expect(page.getByText('Ready to send')).toBeVisible()
  })
})

test('with the orchestrator off the field takes no file', async ({ page, request }) => {
  await fill(request, 'mode=off')
  await page.goto('/en-US/chat')
  await expect(page.getByRole('textbox', { name: 'What should happen?' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Attach files' })).toHaveCount(0)
})
