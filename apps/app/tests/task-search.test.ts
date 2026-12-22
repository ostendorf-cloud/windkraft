// SPDX-License-Identifier: Elastic-2.0

import { computed, effectScope, nextTick, reactive, ref, watch, onScopeDispose } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { searchWords } from '../app/composables/useTaskFilters'
import { maxSearchLength, searchDelay, useTaskSearch } from '../app/composables/useTaskSearch'
import { useQueryParam } from '../app/composables/useViewState'

type Query = Record<string, string | undefined>

// A router that only changes the query of the route, as a navigation on one page does.
function setup(query: Query = {}) {
  const route = reactive({ path: '/tasks', query })
  const go = (to: { query: Query }) => {
    route.query = to.query
  }
  const push = vi.fn(go)
  const replace = vi.fn(go)
  vi.stubGlobal('useRoute', () => route)
  vi.stubGlobal('useRouter', () => ({ push, replace }))
  const scope = effectScope()
  const search = scope.run(() => useTaskSearch())!
  return { route, push, replace, scope, search }
}

describe('searchWords', () => {
  it('cuts a long address between characters, never inside one', () => {
    const long = `${'x'.repeat(maxSearchLength - 1)}🌬more`
    expect(searchWords(long)).toBe(`${'x'.repeat(maxSearchLength - 1)}🌬`)
    expect(searchWords('   ')).toBeUndefined()
  })
})

describe('useTaskSearch', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    for (const [name, value] of Object.entries({ computed, ref, watch, onScopeDispose, useQueryParam })) {
      vi.stubGlobal(name, value)
    }
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('pushes the first words and replaces them on further typing', () => {
    const { route, push, replace, search } = setup()
    search.type('lo')
    search.type('log')
    vi.advanceTimersByTime(searchDelay - 1)
    expect(push).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1)
    expect(push).toHaveBeenCalledOnce()
    expect(route.query.q).toBe('log')

    search.type('login ')
    vi.advanceTimersByTime(searchDelay)
    expect(replace).toHaveBeenCalledOnce()
    expect(route.query.q).toBe('login')
    // The space the person typed stays in the field.
    expect(search.text.value).toBe('login ')

    search.clear()
    expect(replace).toHaveBeenCalledTimes(2)
    expect(route.query.q).toBeUndefined()
    expect(push).toHaveBeenCalledOnce()
  })

  it('searches at once on commit', () => {
    const { route, search } = setup()
    search.type('now')
    search.commit()
    expect(route.query.q).toBe('now')
  })

  it('keeps a filter that changed while typing', () => {
    const { route, search } = setup()
    search.type('word')
    route.query = { state: 'done' }
    vi.advanceTimersByTime(searchDelay)
    expect(route.query).toEqual({ state: 'done', q: 'word' })
  })

  it('puts the words of the address back into the field', async () => {
    const { route, push, search } = setup({ q: 'first' })
    expect(search.text.value).toBe('first')
    search.type('second')
    // Back to an address without words, while the typing still rests.
    route.query = {}
    await nextTick()
    expect(search.text.value).toBe('')
    vi.advanceTimersByTime(searchDelay)
    expect(push).not.toHaveBeenCalled()

    route.query = { q: 'first' }
    await nextTick()
    expect(search.text.value).toBe('first')
  })

  it('does nothing after the page is left', () => {
    const { route, push, scope, search } = setup()
    search.type('word')
    scope.stop()
    vi.advanceTimersByTime(searchDelay)
    expect(push).not.toHaveBeenCalled()
    expect(route.query.q).toBeUndefined()
  })
})
