// SPDX-License-Identifier: Elastic-2.0

import { PiniaColada, useInfiniteQuery, useQuery, useQueryCache } from '@pinia/colada'
import { createPinia } from 'pinia'
import { computed, createApp, effectScope, nextTick, ref, toValue, watch } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useAllReleasesQuery, useReleaseListQuery } from '../app/composables/useQueries'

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

/** Lets every answer that is ready arrive. */
const settle = () => new Promise((resolve) => setTimeout(resolve))

/** The two lists of the releases page. Each answer names what the request asked for. */
async function setup(start: string | null) {
  const requests: string[] = []
  const $api = {
    GET: vi.fn(async (_path: string, options: { params: { path?: { project_id: string } } }) => {
      const asked = options.params.path?.project_id ?? 'all'
      requests.push(asked)
      return { data: { items: [{ release: `of ${asked}` }], next_cursor: null } }
    }),
  }
  vi.stubGlobal('useNuxtApp', () => ({ $api }))

  const project = ref(start)
  const app = createApp({})
  const pinia = createPinia()
  app.use(pinia)
  app.use(PiniaColada, { queryOptions: { staleTime: 10_000 } })
  const scope = effectScope()
  const { list, all, cache } = app.runWithContext(() =>
    scope.run(() => ({
      list: useReleaseListQuery(project),
      all: useAllReleasesQuery(() => project.value === null),
      cache: useQueryCache(pinia),
    })),
  )!
  await settle()

  return {
    requests,
    versions: () => list.items.value.map((item) => item.release),
    allVersions: () => all.items.value.map((item) => item.release),
    /** Changes the project just before the refetch: Vue has not yet moved the query to its new key. */
    async changeAndInvalidate(to: string | null) {
      project.value = to
      void cache.invalidateQueries({ key: ['releases'] })
      await settle()
    },
    async choose(to: string | null) {
      project.value = to
      await settle()
    },
  }
}

describe('the release lists, when the project changes just before a refetch', () => {
  it('keep the releases of a project on the way to all projects', async () => {
    const { versions, allVersions, changeAndInvalidate, choose } = await setup('a')
    await changeAndInvalidate(null)
    expect(allVersions()).toEqual(['of all'])
    // Without a project the list stays empty: it must not get the releases of all projects.
    expect(versions()).toEqual([])
    await choose('a')
    expect(versions()).toEqual(['of a'])
  })

  it('keep the releases of all projects on the way to one', async () => {
    const { requests, versions, allVersions, changeAndInvalidate, choose } = await setup(null)
    await changeAndInvalidate('a')
    expect(versions()).toEqual(['of a'])
    expect(requests).toEqual(['all', 'a'])
    await choose(null)
    expect(allVersions()).toEqual(['of all'])
  })

  it('keep the releases of one project on the way to another', async () => {
    const { versions, changeAndInvalidate, choose } = await setup('a')
    await changeAndInvalidate('b')
    expect(versions()).toEqual(['of b'])
    await choose('a')
    expect(versions()).toEqual(['of a'])
  })
})

it.each([
  [null, ['all']],
  ['', []],
])('asks for the releases of no project when the project is %j', async (start, expected) => {
  const { requests, versions } = await setup(start)
  expect(requests).toEqual(expected)
  expect(versions()).toEqual([])
})
