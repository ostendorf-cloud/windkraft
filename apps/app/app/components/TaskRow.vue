<!-- SPDX-License-Identifier: Elastic-2.0 -->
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
const running = computed(() => props.task.step_status === 'running')
const suggestion = computed(() =>
  props.task.suggestion_target
    ? t('task.suggestion', { target: enumLabel('task.suggestionTarget', props.task.suggestion_target) })
    : null,
)
const waiting = computed(() =>
  props.task.open_conditions > 0
    ? t('task.conditions.waits', { count: props.task.open_conditions }, props.task.open_conditions)
    : null,
)
const priority = computed(() => enumLabel('task.priority', props.task.priority))
</script>

<template>
  <UiItem as-child variant="outline" size="sm" class="data-[selected=true]:bg-accent">
    <NuxtLink :to="to" :data-selected="selected" :aria-current="selected ? 'true' : undefined">
      <UiItemMedia class="w-5">
        <RotorMark v-if="running" turning />
      </UiItemMedia>
      <UiItemContent>
        <UiItemTitle>
          <span class="tabular-nums text-muted-foreground">#{{ task.number }}</span>
          <span class="truncate">{{ task.title }}</span>
        </UiItemTitle>
        <UiItemDescription v-if="projectName || note || waiting">
          {{ [projectName, note, waiting].filter(Boolean).join(' · ') }}
        </UiItemDescription>
      </UiItemContent>
      <UiItemActions>
        <span class="text-sm text-muted-foreground">{{ priority }}</span>
        <UiBadge v-if="suggestion" variant="secondary">{{ suggestion }}</UiBadge>
        <TaskStateBadge :state="task.state" />
      </UiItemActions>
    </NuxtLink>
  </UiItem>
</template>
