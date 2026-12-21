// SPDX-License-Identifier: Elastic-2.0

import { useMutation, useQueryCache } from '@pinia/colada'

/** The body of a successful answer. The client throws for every failure. */
function body<T>(result: { data?: T }): T {
  if (result.data === undefined) throw new Error('The API answered without a body')
  return result.data
}

/** Sends a message to be sorted. The list of messages is read again when it ends. */
export function usePostMessage() {
  const { $api } = useNuxtApp()
  const cache = useQueryCache()
  return useMutation({
    mutation: async (text: string) => body(await $api.POST('/messages', { body: { body: text } })),
    onSettled: () => void cache.invalidateQueries({ key: ['messages'] }),
  })
}

/** Sorts a message again after its sorting failed. */
export function useRetryMessage() {
  const { $api } = useNuxtApp()
  const cache = useQueryCache()
  return useMutation({
    mutation: async (id: string) =>
      body(await $api.POST('/messages/{message_id}/retry', { params: { path: { message_id: id } } })),
    onSettled: () => void cache.invalidateQueries({ key: ['messages'] }),
  })
}
