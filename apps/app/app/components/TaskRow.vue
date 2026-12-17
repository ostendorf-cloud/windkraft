<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// One task in its short form. The row is a link: the selection lives in the URL.
const props = defineProps<{
  task: Schemas['TaskSummary']
  selected: boolean
  projectName?: string
  /** The kind of reason, for the inbox. */
  note?: string
}>()

const { t } = useI18n()
const enumLabel = useEnumLabel()
const route = useRoute()

const to = computed(() => ({ query: { ...route.query, task: props.task.id } }))
const suggestion = computed(() =>
  props.task.suggestion_target
    ? t('task.suggestion', { target: enumLabel('task.suggestionTarget', props.task.suggestion_target) })
    : null,
)
const priority = computed(() => enumLabel('task.priority', props.task.priority))
</script>

<template>
  <NuxtLink
    :to="to"
    class="flex min-h-14 flex-wrap items-center gap-x-4 gap-y-1 rounded-control border px-4 py-3 hover:bg-muted aria-[current=true]:border-border-strong aria-[current=true]:bg-muted"
    :aria-current="selected ? 'true' : undefined"
  >
    <span class="w-14 shrink-0 text-sm text-muted-foreground tabular-nums">#{{ task.number }}</span>
    <span class="min-w-0 flex-1 basis-48">
      <span class="block truncate font-medium">{{ task.title }}</span>
      <span v-if="projectName || note" class="block truncate text-sm text-muted-foreground">
        {{ [projectName, note].filter(Boolean).join(' · ') }}
      </span>
    </span>
    <span class="flex items-center gap-2">
      <span class="text-sm text-muted-foreground">{{ priority }}</span>
      <BaseBadge v-if="suggestion">{{ suggestion }}</BaseBadge>
      <TaskStateBadge :state="task.state" />
    </span>
  </NuxtLink>
</template>
