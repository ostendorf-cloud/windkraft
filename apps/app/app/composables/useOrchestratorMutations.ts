// SPDX-License-Identifier: Elastic-2.0

import { useMutation, useQueryCache } from '@pinia/colada'
import type { Schemas } from '@windkraft/api-client'

/** The body of a successful answer. The client throws for every failure. */
function body<T>(result: { data?: T }): T {
  if (result.data === undefined) throw new Error('The API answered without a body')
  return result.data
}

/** What a person does with the orchestrator. */
export function useOrchestratorMutations() {
  const { $api } = useNuxtApp()
  const cache = useQueryCache()

  function refresh(...roots: string[]) {
    for (const root of ['orchestrator', 'orchestrator-log', 'orchestrator-messages', ...roots])
      void cache.invalidateQueries({ key: [root] })
  }
  // A decision on an entry can change tasks, workflows and budgets.
  const decided = () => refresh('tasks', 'task', 'inbox', 'board', 'releases', 'workflows', 'budgets')

  const update = useMutation({
    mutation: async (changes: Schemas['OrchestratorUpdate']) =>
      body(await $api.PATCH('/orchestrator', { body: changes })),
    // The mode decides which list of the inbox an item stands in.
    onSettled: () => refresh('inbox'),
  })

  // The token is returned once. It goes to the caller and is kept nowhere else.
  async function createToken(): Promise<string> {
    const result = body(await $api.POST('/orchestrator/token'))
    refresh()
    return result.token
  }

  const revokeToken = useMutation({
    mutation: async () => {
      await $api.DELETE('/orchestrator/token')
    },
    onSettled: () => refresh(),
  })

  const accept = useMutation({
    mutation: async (id: string) =>
      body(await $api.POST('/orchestrator/log/{entry_id}/accept', { params: { path: { entry_id: id } } })),
    onSettled: decided,
  })

  const decline = useMutation({
    mutation: async (input: { id: string; comment: string }) =>
      body(
        await $api.POST('/orchestrator/log/{entry_id}/decline', {
          params: { path: { entry_id: input.id } },
          body: input.comment ? { comment: input.comment } : {},
        }),
      ),
    onSettled: decided,
  })

  const takeBack = useMutation({
    mutation: async (input: { id: string; comment: string; confirm: boolean }) =>
      body(
        await $api.POST('/orchestrator/log/{entry_id}/take-back', {
          params: { path: { entry_id: input.id } },
          body: { ...(input.comment ? { comment: input.comment } : {}), confirm: input.confirm },
        }),
      ),
    onSettled: decided,
  })

  return { update, createToken, revokeToken, accept, decline, takeBack }
}
