// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

/** The request a person was shown, with the text that belongs to it. */
export type ShownRequest = {
  taskId: string
  request: Schemas['HumanRequest']
  title: string
  description: string
}

function versionOf(task: Schemas['Task']): ShownRequest | null {
  const request = task.pending_request
  return request ? { taskId: task.id, request, title: task.title, description: task.description } : null
}

/**
 * The server gives a waiting request a new ID when its text or its questions change. The screen
 * keeps what the person was shown until they ask for the new version, so that no click answers
 * something they have not seen. Without an open request the live task shows.
 */
export function useShownRequest(
  taskId: MaybeRefOrGetter<string>,
  task: MaybeRefOrGetter<Schemas['Task'] | undefined>,
) {
  const held = shallowRef<ShownRequest | null>(null)
  // The request the person answered: what follows it needs no notice.
  let answeredId: string | undefined

  const live = () => {
    const current = toValue(task)
    return current && current.id === toValue(taskId) ? current : undefined
  }

  function follow() {
    const current = live()
    const next = current ? versionOf(current) : null
    const before = held.value
    const keep =
      before &&
      next &&
      before.taskId === next.taskId &&
      before.request.id !== next.request.id &&
      before.request.id !== answeredId
    if (!keep) held.value = next
  }
  watch([() => toValue(taskId), () => toValue(task)], follow, { immediate: true })

  const changed = computed(() => {
    const id = live()?.pending_request?.id
    return !!held.value && !!id && held.value.taskId === toValue(taskId) && held.value.request.id !== id
  })

  return {
    shown: computed(() =>
      held.value?.taskId === toValue(taskId) && live()?.pending_request ? held.value : null,
    ),
    changed,
    /** Takes the current version. */
    showNew() {
      const current = live()
      held.value = current ? versionOf(current) : null
    },
    answered(requestId: string) {
      answeredId = requestId
      follow()
    },
    /** The person wrote the text of their own edit, so it counts as shown. */
    edited(saved: Schemas['Task']) {
      if (saved.id === toValue(taskId)) held.value = versionOf(saved)
    },
  }
}
