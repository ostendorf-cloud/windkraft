// SPDX-License-Identifier: Elastic-2.0

import type { Locator, Page } from '@playwright/test'
import { expect, signIn, test } from './fixtures'

test.beforeEach(async ({ page: _page, context }) => {
  await signIn(context)
})

/** Every graph with text in the given part of the page. */
const graphs = (scope: Locator) => scope.locator('svg:has(text)')

/**
 * What the labels of one graph look like on the screen: the smallest size, how many time labels there are
 * and how many of them touch, and how many labels leave the drawing.
 */
const measure = (graph: Locator) =>
  graph.evaluate((element) => {
    const svg = element as SVGSVGElement
    const frame = svg.getBoundingClientRect()
    const labels = [...svg.querySelectorAll('text')]
    const sizes = labels.map(
      (label) => parseFloat(getComputedStyle(label).fontSize) * label.getScreenCTM()!.a,
    )
    const boxes = labels.map((label) => label.getBoundingClientRect())
    const times = boxes
      .filter((_, i) => labels[i]!.getAttribute('text-anchor') === 'middle')
      .sort((a, b) => a.left - b.left)
    return {
      times: times.length,
      smallest: Math.min(...sizes),
      overlaps: times.filter((box, i) => i > 0 && box.left < times[i - 1]!.right).length,
      outside: boxes.filter(
        (box) =>
          box.left < frame.left - 0.5 ||
          box.right > frame.right + 0.5 ||
          box.top < frame.top - 0.5 ||
          box.bottom > frame.bottom + 0.5,
      ).length,
    }
  })

/** Checks every graph of `scope`, of which there are at least `count`. */
async function expectReadable(page: Page, count: number, scope = page.locator('body')) {
  await expect.poll(() => graphs(scope).count()).toBeGreaterThanOrEqual(count)
  for (const graph of await graphs(scope).all()) {
    // The width is measured after the first drawing, so the answer can take a moment.
    await expect(async () => {
      const found = await measure(graph)
      expect(found.times).toBeGreaterThan(0)
      expect(found.smallest).toBeGreaterThanOrEqual(11.5)
      expect(found.overlaps).toBe(0)
      expect(found.outside).toBe(0)
    }).toPass({ timeout: 5000 })
  }
  await expect
    .poll(() =>
      page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth),
    )
    .toBe(0)
}

// The pages with graphs and the number of graphs each one shows at least.
const views = [
  { name: 'activity', path: '/activity', count: 2 },
  { name: 'hold-ups', path: '/activity?view=hold-ups', count: 6 },
  { name: 'usage', path: '/usage?range=24h', count: 3 },
  { name: 'the overview', path: '?details=accounts', count: 2 },
]

for (const locale of ['en-US', 'de-DE']) {
  test.describe(`at phone width in ${locale}`, () => {
    test.use({ viewport: { width: 360, height: 800 } })

    for (const view of views) {
      test(`the labels of the graphs are readable on ${view.name}`, async ({ page }) => {
        await page.goto(`/${locale}${view.path}`)
        await expectReadable(page, view.count)
      })
    }
  })
}

test.describe('at phone width in the metrics dialog', () => {
  test.use({ viewport: { width: 360, height: 800 } })

  test('the labels of the graphs of a runner are readable', async ({ page }) => {
    await page.goto('/en-US/runners')
    await page.getByRole('button', { name: 'Actions for workstation' }).click()
    await page.getByRole('menuitem', { name: 'Metrics' }).click()
    const dialog = page.getByRole('dialog', { name: 'Metrics of workstation' })
    await expectReadable(page, 3, dialog)
  })
})

test.describe('on the smallest phone', () => {
  test.use({ viewport: { width: 320, height: 800 } })

  test('the labels of the hold-ups are readable', async ({ page }) => {
    await page.goto('/en-US/activity?view=hold-ups')
    await expectReadable(page, 6)
  })
})

test('the labels keep their size when the window gets narrow', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/en-US/activity?view=hold-ups')
  await expectReadable(page, 6)
  await page.setViewportSize({ width: 360, height: 800 })
  await expectReadable(page, 6)
})
