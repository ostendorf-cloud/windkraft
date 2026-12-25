// SPDX-License-Identifier: Elastic-2.0

import { afterEach, describe, expect, it, vi } from 'vitest'
import { useAdminMutations } from '../app/composables/useAdminMutations'

const invalidateQueries = vi.fn()

// The mutation keeps its options, so the test calls what runs after a request.
vi.mock('@pinia/colada', () => ({
  useMutation: (options: unknown) => options,
  useQueryCache: () => ({ invalidateQueries }),
}))

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('replaceWorkflow', () => {
  it('reloads the lists, an open task and the board', () => {
    vi.stubGlobal('useNuxtApp', () => ({ $api: {} }))
    const { replaceWorkflow } = useAdminMutations()

    ;(replaceWorkflow as unknown as { onSettled: () => void }).onSettled()

    expect(invalidateQueries.mock.calls.map(([filter]) => filter.key)).toEqual([
      ['workflows'],
      ['tasks'],
      ['task'],
      ['board'],
    ])
  })
})

describe('updateProviderAccount', () => {
  it('reloads the computers that report usage after a rename', () => {
    vi.stubGlobal('useNuxtApp', () => ({ $api: {} }))
    const { updateProviderAccount } = useAdminMutations()
    invalidateQueries.mockClear()

    ;(
      updateProviderAccount as unknown as {
        onSettled: (data: unknown, error: unknown, input: unknown) => void
      }
    ).onSettled(undefined, undefined, { name: 'claude-a', changes: { name: 'claude-b' } })

    expect(invalidateQueries.mock.calls.map(([filter]) => filter.key)).toContainEqual([
      'usage-reporters',
    ])
  })
})
