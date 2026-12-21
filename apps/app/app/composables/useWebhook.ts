// SPDX-License-Identifier: Elastic-2.0

import { useMutation, useQuery, useQueryCache } from '@pinia/colada'
import { ApiError, type Schemas } from '@windkraft/api-client'

/** The webhook of the signed-in person. `null` while there is none: the API answers 404 then. */
export function useWebhookQuery() {
  const { $api } = useNuxtApp()
  return useQuery({
    key: () => ['webhook'],
    query: async ({ signal }): Promise<Schemas['Webhook'] | null> => {
      try {
        const { data } = await $api.GET('/me/webhook', { signal })
        return data ?? null
      } catch (error) {
        if (error instanceof ApiError && error.status === 404) return null
        throw error
      }
    },
  })
}

/**
 * The changes of the webhook. The secret of a new or rotated webhook is returned to the caller and
 * kept nowhere else: the query library would keep the result of a mutation.
 */
export function useWebhookMutations() {
  const { $api } = useNuxtApp()
  const cache = useQueryCache()
  const refresh = () => cache.invalidateQueries({ key: ['webhook'] })

  async function save(input: Schemas['WebhookPut']): Promise<string | null> {
    const { data } = await $api.PUT('/me/webhook', { body: input })
    await refresh()
    return data?.secret ?? null
  }

  async function rotate(): Promise<string> {
    const { data } = await $api.POST('/me/webhook/secret')
    await refresh()
    if (!data) throw new Error('The API answered without a body')
    return data.secret
  }

  const remove = useMutation({
    mutation: async () => {
      await $api.DELETE('/me/webhook')
    },
    onSettled: () => refresh(),
  })

  return { save, rotate, remove }
}
