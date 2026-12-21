// SPDX-License-Identifier: Elastic-2.0

import { useMutation, useQueryCache } from '@pinia/colada'
import type { Schemas } from '@windkraft/api-client'

/** The body of a successful answer. The client throws for every failure. */
function body<T>(result: { data?: T }): T {
  if (result.data === undefined) throw new Error('The API answered without a body')
  return result.data
}

/**
 * Every change to an initiative. A change reads the initiative and the list again when it ends,
 * with or without success: after a `conflict` the view shows the newer version.
 */
export function useInitiativeMutations() {
  const { $api } = useNuxtApp()
  const cache = useQueryCache()

  function refresh() {
    for (const root of ['initiative', 'initiatives']) void cache.invalidateQueries({ key: [root] })
  }

  const create = useMutation({
    mutation: async (input: Schemas['CreateInitiative']) =>
      body(await $api.POST('/initiatives', { body: input })),
    onSettled: refresh,
  })

  const answer = useMutation({
    mutation: async (input: { id: string; answers: Schemas['AnswerRound'] }) =>
      body(
        await $api.POST('/initiatives/{initiative_id}/answers', {
          params: { path: { initiative_id: input.id } },
          body: input.answers,
        }),
      ),
    onSettled: refresh,
  })

  const approve = useMutation({
    mutation: async (input: { id: string; version: number; sha256: string }) =>
      body(
        await $api.POST('/initiatives/{initiative_id}/approve', {
          params: { path: { initiative_id: input.id } },
          body: { version: input.version, sha256: input.sha256 },
        }),
      ),
    onSettled: refresh,
  })

  const requestChanges = useMutation({
    mutation: async (input: { id: string; version: number; comment: string }) =>
      body(
        await $api.POST('/initiatives/{initiative_id}/request-changes', {
          params: { path: { initiative_id: input.id } },
          body: { version: input.version, comment: input.comment },
        }),
      ),
    onSettled: refresh,
  })

  const cancel = useMutation({
    mutation: async (id: string) =>
      body(
        await $api.POST('/initiatives/{initiative_id}/cancel', {
          params: { path: { initiative_id: id } },
        }),
      ),
    onSettled: refresh,
  })

  return { create, answer, approve, requestChanges, cancel }
}
