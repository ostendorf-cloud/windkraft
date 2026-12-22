// SPDX-License-Identifier: Elastic-2.0

import { computed, reactive, ref } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { pickViewStatus, useQueryParam } from '../app/composables/useViewState'
import { useFormat } from '../app/composables/useFormat'
import { statesForFilter, stepStatusesForFilter } from '../app/composables/useTaskFilters'

// The composables use the auto-imports of Nuxt. The test provides what they name.
beforeEach(() => {
  vi.stubGlobal('computed', computed)
})
afterEach(() => {
  vi.unstubAllGlobals()
})

describe('statesForFilter', () => {
  it('maps open to every state but done and canceled', () => {
    const states = statesForFilter('open')
    expect(states).toEqual(['backlog', 'new', 'active', 'needs_attention'])
    expect(states).not.toContain('done')
    expect(states).not.toContain('canceled')
  })

  it('maps a single state to itself', () => {
    expect(statesForFilter('active')).toEqual(['active'])
  })

  it('ignores an unknown value and none', () => {
    expect(statesForFilter('nope')).toBeUndefined()
    expect(statesForFilter(null)).toBeUndefined()
  })
})

describe('stepStatusesForFilter', () => {
  it('maps running to a live run or check, and waiting to the step status waiting', () => {
    expect(stepStatusesForFilter('running')).toEqual(['running', 'checking'])
    expect(stepStatusesForFilter('waiting')).toEqual(['waiting'])
    expect(statesForFilter('running')).toBeUndefined()
  })

  it('ignores every other value', () => {
    expect(stepStatusesForFilter('active')).toBeUndefined()
    expect(stepStatusesForFilter(null)).toBeUndefined()
  })
})

describe('pickViewStatus', () => {
  it('shows loading until the first answer', () => {
    expect(pickViewStatus('pending', 0)).toBe('loading')
  })

  it('shows an error without a list', () => {
    expect(pickViewStatus('error', 0)).toBe('error')
  })

  it('keeps the list when a refresh or a load more fails', () => {
    expect(pickViewStatus('error', 3)).toBe('content')
  })

  it('tells empty from content', () => {
    expect(pickViewStatus('success', 0)).toBe('empty')
    expect(pickViewStatus('success', 2)).toBe('content')
  })
})

describe('useQueryParam', () => {
  function setup(query: Record<string, unknown>) {
    const route = reactive({ query })
    const replace = vi.fn()
    vi.stubGlobal('useRoute', () => route)
    vi.stubGlobal('useRouter', () => ({ replace }))
    return { route, replace }
  }

  it('reads a value from the URL', () => {
    setup({ task: 'abc' })
    expect(useQueryParam('task').value).toBe('abc')
  })

  it('reads the first of several values and treats an empty one as none', () => {
    setup({ task: ['a', 'b'], empty: '' })
    expect(useQueryParam('task').value).toBe('a')
    expect(useQueryParam('empty').value).toBeNull()
    expect(useQueryParam('missing').value).toBeNull()
  })

  it('writes a value and keeps the other parameters', () => {
    const { replace } = setup({ state: 'active' })
    useQueryParam('task').value = 'abc'
    expect(replace).toHaveBeenCalledWith({ query: { state: 'active', task: 'abc' } })
  })

  it('removes a parameter with null', () => {
    const { replace } = setup({ task: 'abc', state: 'active' })
    useQueryParam('task').value = null
    expect(replace).toHaveBeenCalledWith({ query: { task: undefined, state: 'active' } })
  })
})

describe('useFormat', () => {
  function format(locale: string) {
    vi.stubGlobal('useI18n', () => ({ locale: ref(locale) }))
    return useFormat()
  }

  it('formats a number with the locale', () => {
    expect(format('de-DE').number(1234.5)).toBe('1.234,5')
    expect(format('en-US').number(1234.5)).toBe('1,234.5')
  })

  it('formats a relative time with the locale', () => {
    const now = Date.parse('2026-12-17T12:00:00Z')
    expect(format('en-US').relative('2026-12-17T10:00:00Z', now)).toBe('2 hours ago')
    expect(format('de-DE').relative('2026-12-17T10:00:00Z', now)).toBe('vor 2 Stunden')
    expect(format('en-US').relative('2026-12-17T12:00:30Z', now)).toBe('in 30 seconds')
  })

  it('answers an empty text for a missing time', () => {
    const f = format('en-US')
    expect(f.dateTime(null)).toBe('')
    expect(f.relative(undefined)).toBe('')
  })

  it('formats a date and time with the locale', () => {
    expect(format('de-DE').dateTime('2026-12-17T10:00:00Z')).toContain('2026')
  })
})
