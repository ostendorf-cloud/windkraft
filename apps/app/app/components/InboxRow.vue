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
  return [props.item.project_name, task && `#${task.number} ${task.title}`].filter(Boolean).join(' · ')
})
</script>

<template>
  <InboxSecretRow
    v-if="item.secret"
    :item="item"
    :secret="item.secret"
    :selected="props.selected !== null && props.selected === item.task?.id"
  />
  <UiItem
    v-else-if="item.kind === 'proposal'"
    as-child
    variant="outline"
    size="sm"
    class="data-[selected=true]:bg-accent"
  >
    <NuxtLink :to="to" :data-selected="selected" :aria-current="selected ? 'true' : undefined">
      <UiItemMedia class="w-5">
        <Navigation class="size-4" aria-hidden="true" />
      </UiItemMedia>
      <UiItemContent class="min-w-0">
        <UiItemTitle class="w-full min-w-0 wrap-anywhere">
          {{ t('inbox.proposal.title', { operation }) }}
        </UiItemTitle>
        <UiItemDescription class="wrap-anywhere">{{ note }}</UiItemDescription>
        <UiItemDescription v-if="about" class="wrap-anywhere">{{ about }}</UiItemDescription>
      </UiItemContent>
      <UiItemActions>
        <ItemLevelBadge :level="item.level" />
      </UiItemActions>
    </NuxtLink>
  </UiItem>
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
