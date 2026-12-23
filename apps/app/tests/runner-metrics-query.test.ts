// SPDX-License-Identifier: Elastic-2.0

import { PiniaColada, useInfiniteQuery, useQuery, useQueryCache } from '@pinia/colada'
import { createPinia } from 'pinia'
import { computed, createApp, effectScope, nextTick, toValue, watch } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useRunnerListQuery, useRunnerMetricsQuery } from '../app/composables/useQueries'

// The auto-imports of Nuxt that the queries name.
beforeEach(() => {
  vi.stubGlobal('computed', computed)
  vi.stubGlobal('nextTick', nextTick)
  vi.stubGlobal('toValue', toValue)
  vi.stubGlobal('watch', watch)
  vi.stubGlobal('useInfiniteQuery', useInfiniteQuery)
  vi.stubGlobal('useQuery', useQuery)
})
afterEach(() => {
  vi.unstubAllGlobals()
})

/** The runner list and the metrics of one runner, as the overview reads them. */
async function setup() {
  const requests: string[] = []
  let runners = [{ id: 'r1' }]
  // While set, the list does not answer before it resolves, and fails when it resolves to false.
  let gate: Promise<boolean> | undefined

  const $api = {
    GET: vi.fn(async (path: string) => {
      requests.push(path)
      if (path !== '/runners') return { data: { samples: [] } }
      if (gate && !(await gate)) throw new Error('the list failed')
      return { data: { items: runners, next_cursor: null } }
    }),
  }
  vi.stubGlobal('useNuxtApp', () => ({ $api }))

  const app = createApp({})
  const pinia = createPinia()
  app.use(pinia)
  app.use(PiniaColada, {})

  // A scope stands for a mounted component: the one of the card ends when the card goes.
  const page = effectScope()
  const card = effectScope()
  const cache = app.runWithContext(() => {
    const list = page.run(() => useRunnerListQuery())!
    card.run(() => useRunnerMetricsQuery('r1', '24h'))
    // The card goes when the list no longer has its runner, as the overview draws it.
    page.run(() =>
      watch(list.items, (items) => {
        if (!items.some((runner) => runner.id === 'r1')) card.stop()
      }),
    )
    return useQueryCache(pinia)
  })
  await settle()
  requests.length = 0

  return {
    requests,
    cache,
    holdList() {
      let answer: (ok: boolean) => void = () => {}
      gate = new Promise((resolve) => {
        answer = resolve
      })
      return async (ok = true) => {
        answer(ok)
        await settle()
      }
    },
    deleteRunner() {
      runners = []
    },
  }
}

/** Lets every answer that is ready arrive. */
const settle = () => new Promise((resolve) => setTimeout(resolve))

const metrics = '/runners/{runner_id}/metrics'

describe('useRunnerMetricsQuery', () => {
  it.each([
    ['the runners', { key: ['runners'] }],
    ['everything', undefined],
  ])('reads the metrics after the list on an invalidation of %s', async (_, filters) => {
    const { requests, cache, holdList } = await setup()
    const answer = holdList()

    void cache.invalidateQueries(filters)
    await settle()
    expect(requests).toEqual(['/runners'])

    await answer()
    expect(requests).toEqual(['/runners', metrics])
  })

  it('sends no request for a runner that the new list lacks', async () => {
    const { requests, cache, holdList, deleteRunner } = await setup()
    const answer = holdList()
    deleteRunner()

    void cache.invalidateQueries({ key: ['runners'] })
    await settle()
    await answer()

    expect(requests).toEqual(['/runners'])
  })

  it('reads the metrics when the list fails', async () => {
    const { requests, cache, holdList } = await setup()
    const answer = holdList()

    void cache.invalidateQueries({ key: ['runners'] }).catch(() => {})
    await settle()
    await answer(false)

    expect(requests).toEqual(['/runners', metrics])
  })
})
