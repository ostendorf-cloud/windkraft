// SPDX-License-Identifier: Elastic-2.0

import { useMutation, useQueryCache } from '@pinia/colada'
import type { Schemas } from '@windkraft/api-client'
import type { Performed } from '~/utils/performed'

/** The body of a successful answer. The client throws for every failure. */
function body<T>(result: { data?: T }): Performed<T> {
  if (result.data === undefined) throw new Error('The API answered without a body')
  return result.data as Performed<T>
}

/**
 * Every change to a task. A change reads the lists again when it ends, with or
 * without success. Only the priority is shown before the answer arrives, and
 * it goes back when the server refuses.
 */
export function useTaskMutations() {
  const { $api } = useNuxtApp()
  const cache = useQueryCache()

  function refresh() {
    for (const root of ['tasks', 'task', 'inbox', 'board', 'releases'])
      void cache.invalidateQueries({ key: [root] })
  }

  const priorityChanges = createOptimisticTracker<Schemas['Priority'] | undefined>()

  const create = useMutation({
    mutation: async (input: Schemas['TaskCreate']) => body(await $api.POST('/tasks', { body: input })),
    onSettled: refresh,
  })

  const update = useMutation({
    mutation: async (input: { id: string; changes: Schemas['TaskUpdate'] }) =>
      body(
        await $api.PATCH('/tasks/{task_id}', {
          params: { path: { task_id: input.id } },
          body: input.changes,
        }),
      ),
    // The page shows the saved text at once. A read that is on its way would bring back the old one.
    onSuccess(task, input) {
      cache.cancelQueries({ key: ['task', input.id] })
      cache.setQueryData(['task', input.id], task)
    },
    onSettled: refresh,
  })

  const closeSecret = useMutation({
    mutation: async (input: { id: string; resolution: Schemas['CaughtSecretResolution'] }) => {
      await $api.POST('/inbox/secrets/{secret_id}/close', {
        params: { path: { secret_id: input.id } },
        body: { resolution: input.resolution },
      })
    },
    onSettled: refresh,
  })

  const setPriority = useMutation({
    mutation: async (input: { id: string; priority: Schemas['Priority'] }) =>
      body(
        await $api.PATCH('/tasks/{task_id}', {
          params: { path: { task_id: input.id } },
          body: { priority: input.priority },
        }),
      ),
    onMutate(input) {
      const key = ['task', input.id]
      // A read that is on its way would bring back the old value over the new one.
      cache.cancelQueries({ key })
      const current = cache.getQueryData<Schemas['Task']>(key)
      const change = priorityChanges.begin(input.id, current?.priority)
      if (current) cache.setQueryData(key, { ...current, priority: input.priority })
      return { change }
    },
    onError(_error, input, context) {
      const original = context?.change !== undefined ? priorityChanges.fail(input.id, context.change) : null
      const current = cache.getQueryData<Schemas['Task']>(['task', input.id])
      if (original && current) cache.setQueryData(['task', input.id], { ...current, priority: original })
    },
    onSettled(_data, _error, input) {
      priorityChanges.settle(input.id)
      refresh()
    },
  })

  // `null` takes the tasks out of their release.
  const setTargetRelease = useMutation({
    mutation: async (input: { ids: string[]; release: string | null }) =>
      body(
        await $api.POST('/tasks/target-release', {
          body: { task_ids: input.ids, target_release: input.release },
        }),
      ),
    onSettled: refresh,
  })

  const publishRelease = useMutation({
    mutation: async (input: { projectId: string; version: string; publishedAt?: string }) =>
      body(
        await $api.POST('/projects/{project_id}/releases/{release}/publish', {
          params: { path: { project_id: input.projectId, release: input.version } },
          body: input.publishedAt ? { published_at: input.publishedAt } : {},
        }),
      ),
    onSettled: refresh,
  })

  const checkRelease = useMutation({
    mutation: async (input: { projectId: string; version: string }) =>
      body(
        await $api.POST('/projects/{project_id}/releases/{release}/check', {
          params: { path: { project_id: input.projectId, release: input.version } },
        }),
      ),
    onSettled: refresh,
  })

  type Plain = 'defer' | 'activate' | 'retry' | 'startAnyway' | 'reopen'
  function plain(action: Plain) {
    const paths = {
      defer: '/tasks/{task_id}/defer',
      activate: '/tasks/{task_id}/activate',
      retry: '/tasks/{task_id}/retry',
      startAnyway: '/tasks/{task_id}/start-anyway',
      reopen: '/tasks/{task_id}/reopen',
    } as const
    return useMutation({
      mutation: async (id: string) =>
        body(await $api.POST(paths[action], { params: { path: { task_id: id } } })),
      onSettled: refresh,
    })
  }

  // A cancel may say why the task is not needed. Without a reason it sends no body.
  const cancel = useMutation({
    mutation: async (input: { id: string; reason?: Schemas['CancelReason'] }) =>
      body(
        await $api.POST('/tasks/{task_id}/cancel', {
          params: { path: { task_id: input.id } },
          ...(input.reason ? { body: { reason: input.reason } } : {}),
        }),
      ),
    onSettled: refresh,
  })

  // A finished task leaves the section "Done" of the inbox. The answer has no body.
  const acknowledge = useMutation({
    mutation: async (id: string) => {
      await $api.POST('/tasks/{task_id}/acknowledge', { params: { path: { task_id: id } } })
    },
    onSettled: refresh,
  })

  const acknowledgeAll = useMutation({
    mutation: async () => {
      await $api.POST('/inbox/done/acknowledge')
    },
    onSettled: refresh,
  })

  const passOn = useMutation({
    mutation: async (input: { id: string; reason: string }) =>
      body(
        await $api.POST('/tasks/{task_id}/pass-on', {
          params: { path: { task_id: input.id } },
          body: { reason: input.reason },
        }),
      ),
    onSettled: refresh,
  })

  const hold = useMutation({
    mutation: async (input: { id: string; hold: Schemas['TaskHoldCreate'] }) =>
      body(
        await $api.POST('/tasks/{task_id}/hold', {
          params: { path: { task_id: input.id } },
          body: input.hold,
        }),
      ),
    onSettled: refresh,
  })

  const endHold = useMutation({
    mutation: async (id: string) =>
      body(await $api.DELETE('/tasks/{task_id}/hold', { params: { path: { task_id: id } } })),
    onSettled: refresh,
  })

  const move = useMutation({
    mutation: async (input: { id: string; step_key: string }) =>
      body(
        await $api.POST('/tasks/{task_id}/move', {
          params: { path: { task_id: input.id } },
          body: { step_key: input.step_key },
        }),
      ),
    onSettled: refresh,
  })

  const rebind = useMutation({
    mutation: async (input: { id: string; runner_id: string | null }) =>
      body(
        await $api.POST('/tasks/{task_id}/rebind', {
          params: { path: { task_id: input.id } },
          body: { runner_id: input.runner_id },
        }),
      ),
    onSettled: refresh,
  })

  const respond = useMutation({
    mutation: async (input: { id: string; response: Schemas['HumanResponse'] }) =>
      body(
        await $api.POST('/tasks/{task_id}/respond', {
          params: { path: { task_id: input.id } },
          body: input.response,
        }),
      ),
    onSettled: refresh,
  })

  const comment = useMutation({
    mutation: async (input: { id: string; body: string }) =>
      body(
        await $api.POST('/tasks/{task_id}/comments', {
          params: { path: { task_id: input.id } },
          body: { body: input.body },
        }),
      ),
    onSettled: () => {
      void cache.invalidateQueries({ key: ['task'] })
    },
  })

  const askModels = useMutation({
    mutation: async (input: { taskId: string; models: Schemas['RunChoice'][] }) =>
      body(
        await $api.POST('/tasks/{task_id}/opinions', {
          params: { path: { task_id: input.taskId } },
          body: { models: input.models },
        }),
      ),
    onSettled: (_data, _error, input) => {
      void cache.invalidateQueries({ key: ['task', input.taskId] })
    },
  })

  return {
    askModels,
    closeSecret,
    create,
    update,
    setTargetRelease,
    publishRelease,
    checkRelease,
    setPriority,
    defer: plain('defer'),
    activate: plain('activate'),
    retry: plain('retry'),
    cancel,
    startAnyway: plain('startAnyway'),
    reopen: plain('reopen'),
    acknowledge,
    acknowledgeAll,
    passOn,
    hold,
    endHold,
    move,
    rebind,
    respond,
    comment,
  }
}
