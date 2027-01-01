<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { Navigation } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// One item of the inbox: a waiting task, a proposal of the orchestrator or a caught secret, the last
// two with or without a task. A secret has buttons and a row of its own. Any other row is a link: the selection lives in the URL. Every text of the orchestrator shows as text.
const props = defineProps<{ item: Schemas['InboxItem']; selected: string | null }>()

const { t } = useI18n()
const label = useEnumLabel()
const format = useFormat()
const route = useRoute()

const note = computed(() =>
  inboxNote(props.item, label, (since) => t('inbox.noReactionSince', { time: format.dateTime(since) })),
)
const selected = computed(() => props.selected === props.item.id)
const to = computed(() => ({ query: { ...route.query, task: undefined, proposal: props.item.id } }))
const operation = computed(() => {
  const name = props.item.proposal?.operation ?? ''
  const key = operationKeys[name]
  return key ? t(key) : name
})
const about = computed(() => {
  const task = props.item.task
  return [props.item.project_name, task && `#${task.number} ${task.title}`, note.value]
})
</script>

<template>
  <InboxSecretRow
    v-if="item.secret"
    :item="item"
    :secret="item.secret"
    :selected="props.selected !== null && props.selected === item.task?.id"
  />
  <InboxProposalRow
    v-else-if="item.kind === 'proposal' && !item.task"
    :data-item="item.id"
    :item="item"
    :to="to"
    :selected="selected"
    :title="t('inbox.proposal.title', { operation })"
    :line="about"
  />
  <ListRow
    v-else-if="item.kind === 'proposal'"
    :data-item="item.id"
    :to="to"
    :selected="selected"
    :title="t('inbox.proposal.title', { operation })"
    :line="about"
    clamp
  >
    <template #media>
      <Navigation class="size-4" aria-hidden="true" />
    </template>
    <template #badges>
      <ItemLevelBadge :level="item.level" />
    </template>
  </ListRow>
  <TaskRow
    v-else-if="item.task"
    :task="item.task"
    :selected="selected"
    :project-name="item.project_name ?? undefined"
    :note="note"
    :proposes="item.open_proposals > 0"
    :level="item.level"
  />
</template>
