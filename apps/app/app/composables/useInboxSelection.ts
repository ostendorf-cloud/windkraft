// SPDX-License-Identifier: Elastic-2.0

import type { Schemas } from '@windkraft/api-client'

/**
 * The selected item of an inbox, in the URL: `task` for a task, `proposal` for a proposal of the
 * orchestrator. `selected` is the ID of the item either way.
 */
export function useInboxSelection() {
  const route = useRoute()
  const router = useRouter()
  const task = useQueryParam('task')
  const proposal = useQueryParam('proposal')
  const selected = computed(() => proposal.value ?? task.value)

  /** After an answer the next item of the list is selected, or none for an item of the orchestrator. */
  function selectNext(items: readonly Schemas['InboxItem'][], audience?: Schemas['AttentionAudience']) {
    const next = audience === 'orchestrator' ? null : nextInboxItem(items, selected.value)
    void router.replace({
      query: {
        ...route.query,
        task: next?.kind === 'task' ? next.id : undefined,
        proposal: next?.kind === 'proposal' ? next.id : undefined,
      },
    })
  }

  return { task, proposal, selected, selectNext }
}
