// SPDX-License-Identifier: Elastic-2.0

import { PiniaColada } from '@pinia/colada'
import { createPinia } from 'pinia'
import { createApp, effectScope } from 'vue'
import { afterEach, expect, it, vi } from 'vitest'
import { useTaskMutations } from '../app/composables/useTaskMutations'
import { createOptimisticTracker } from '../app/utils/optimistic'

afterEach(() => {
  vi.unstubAllGlobals()
})

// The handlers of the buttons ask `isLoading` before they send, also for a second press in the same tick.
it('a mutation is loading as soon as it is called, until its answer', async () => {
  const answer = Promise.withResolvers<object>()
  const POST = vi.fn(() => answer.promise)
  vi.stubGlobal('createOptimisticTracker', createOptimisticTracker)
  vi.stubGlobal('useNuxtApp', () => ({ $api: { POST } }))
  const app = createApp({})
  app.use(createPinia())
  app.use(PiniaColada)
  const { acknowledge } = app.runWithContext(() => effectScope().run(() => useTaskMutations())!)

  const press = async () => {
    if (!acknowledge.isLoading.value) await acknowledge.mutateAsync('a')
  }
  const presses = [press(), press()]
  expect(acknowledge.isLoading.value).toBe(true)
  answer.resolve({})
  await Promise.all(presses)
  expect(POST).toHaveBeenCalledTimes(1)
  expect(acknowledge.isLoading.value).toBe(false)
})
