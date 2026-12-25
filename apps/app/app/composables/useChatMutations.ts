// SPDX-License-Identifier: Elastic-2.0

import { useMutation, useQueryCache } from '@pinia/colada'
import type { Schemas } from '@windkraft/api-client'

/** The body of a successful answer. The client throws for every failure. */
function body<T>(result: { data?: T }): T {
  if (result.data === undefined) throw new Error('The API answered without a body')
  return result.data
}

/** What a person does in the conversation and with the rules. */
export function useChatMutations() {
  const { $api } = useNuxtApp()
  const cache = useQueryCache()

  function refresh(...roots: string[]) {
    for (const root of roots) void cache.invalidateQueries({ key: [root] })
  }
  const conversation = () => refresh('orchestrator', 'orchestrator-messages', 'orchestrator-turns')

  const post = useMutation({
    mutation: async (input: Schemas['OrchestratorMessageCreate']) =>
      body(await $api.POST('/orchestrator/messages', { body: input })),
    onSettled: conversation,
  })

  const deleteFile = useMutation({
    mutation: async (id: string) => {
      await $api.DELETE('/orchestrator/files/{file_id}', { params: { path: { file_id: id } } })
    },
    onSettled: () => refresh('orchestrator-messages', 'orchestrator-message'),
  })

  const answer = useMutation({
    mutation: async (input: { id: string; answer: Schemas['OrchestratorQuestionAnswer'] }) =>
      body(
        await $api.POST('/orchestrator/questions/{question_id}/answer', {
          params: { path: { question_id: input.id } },
          body: input.answer,
        }),
      ),
    // A picked option is the answer of the person to its tasks.
    onSettled: () => {
      conversation()
      refresh('tasks', 'task', 'inbox', 'board', 'releases')
    },
  })

  const retry = useMutation({
    mutation: async (turnId: string) =>
      body(await $api.POST('/orchestrator/turns/{turn_id}/retry', { params: { path: { turn_id: turnId } } })),
    onSettled: conversation,
  })

  const rules = () => refresh('orchestrator-rules')

  const addRule = useMutation({
    mutation: async (input: Schemas['OrchestratorRuleCreate']) =>
      body(await $api.POST('/orchestrator/rules', { body: input })),
    onSettled: rules,
  })

  const changeRule = useMutation({
    mutation: async (input: { id: string; changes: Schemas['OrchestratorRuleUpdate'] }) =>
      body(
        await $api.PATCH('/orchestrator/rules/{rule_id}', {
          params: { path: { rule_id: input.id } },
          body: input.changes,
        }),
      ),
    onSettled: rules,
  })

  const deleteRule = useMutation({
    mutation: async (id: string) => {
      await $api.DELETE('/orchestrator/rules/{rule_id}', { params: { path: { rule_id: id } } })
    },
    onSettled: rules,
  })

  return { post, deleteFile, answer, retry, addRule, changeRule, deleteRule }
}
