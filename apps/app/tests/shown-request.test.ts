// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'
import { computed, nextTick, ref, shallowRef, toValue, watch } from 'vue'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useShownRequest } from '../app/composables/useShownRequest'

// The composable uses the auto-imports of Nuxt. The test provides what it names.
beforeEach(() => {
  for (const [name, value] of Object.entries({ computed, shallowRef, toValue, watch })) {
    vi.stubGlobal(name, value)
  }
})
afterEach(() => {
  vi.unstubAllGlobals()
})

function version(request: string | null, text = 'Old', id = 'a'): Schemas['Task'] {
  return {
    id,
    title: `${text} title`,
    description: `${text} plan`,
    pending_request: request ? { id: request, kind: 'approval', outcomes: ['approve'] } : undefined,
  } as Schemas['Task']
}

function setup(first: Schemas['Task'] | undefined = version('r1')) {
  const id = ref('a')
  const task = shallowRef(first)
  return { id, task, ...useShownRequest(id, task) }
}

describe('useShownRequest', () => {
  it('takes what the server says first, and after a task without a request', async () => {
    const { task, shown, changed } = setup(version(null))
    expect(shown.value).toBeNull()
    task.value = version(null)
    await nextTick()
    expect(shown.value).toBeNull()
    task.value = version('r1')
    await nextTick()
    expect(shown.value?.description).toBe('Old plan')
    expect(changed.value).toBe(false)
  })

  it('follows the live task while the request stays', async () => {
    const { task, shown, changed } = setup()
    task.value = version('r1', 'Edited')
    await nextTick()
    expect(shown.value?.title).toBe('Edited title')
    expect(changed.value).toBe(false)
  })

  it('keeps the version the person saw until they load the new one', async () => {
    const { task, shown, changed, showNew } = setup()
    task.value = version('r2', 'New')
    await nextTick()
    // An answer given now goes with the old request.
    expect(shown.value?.request.id).toBe('r1')
    expect(shown.value?.title).toBe('Old title')
    expect(shown.value?.description).toBe('Old plan')
    expect(changed.value).toBe(true)

    showNew()
    expect(shown.value?.request.id).toBe('r2')
    expect(shown.value?.description).toBe('New plan')
    expect(changed.value).toBe(false)
  })

  it('takes another task as the server says', async () => {
    const { id, task, shown, changed } = setup()
    id.value = 'b'
    task.value = version('r2', 'Other', 'b')
    await nextTick()
    expect(shown.value?.request.id).toBe('r2')
    expect(changed.value).toBe(false)
  })

  it.each(['before', 'after'])('takes the request after the own answer, read %s it', async (order) => {
    const { task, shown, changed, answered } = setup()
    if (order === 'after') answered('r1')
    task.value = version('r2', 'Next')
    await nextTick()
    if (order === 'before') answered('r1')
    expect(shown.value?.request.id).toBe('r2')
    expect(changed.value).toBe(false)
  })

  it('counts the text of the own edit as shown', async () => {
    const { task, shown, changed, edited } = setup()
    const saved = version('r2', 'Mine')
    task.value = saved
    edited(saved)
    await nextTick()
    expect(shown.value?.description).toBe('Mine plan')
    expect(changed.value).toBe(false)
  })

  it('shows the live task once no request is open', async () => {
    const { task, shown, changed } = setup()
    task.value = version(null, 'Done')
    await nextTick()
    expect(shown.value).toBeNull()
    expect(changed.value).toBe(false)
  })
})
