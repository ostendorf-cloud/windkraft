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
  /** The orchestrator has an open proposal for the task. */
  proposes?: boolean
  /** How urgent the item is, in the inbox. */
  level?: Schemas['NotificationLevel']
}>()

const { t } = useI18n()
const enumLabel = useEnumLabel()
const route = useRoute()

const to = computed(() => ({ query: { ...route.query, task: props.task.id, proposal: undefined } }))
const running = computed(() => props.task.step_status === 'running')
const suggestion = computed(() =>
  props.task.suggestion_target
    ? t('task.suggestion', { target: enumLabel('task.suggestionTarget', props.task.suggestion_target) })
    : null,
)
const priority = computed(() => priorityPlace(props.task, (value) => enumLabel('task.priority', value), t))
const waits = computed(() => {
  const value = waitingFor(props.task)
  if (!value) return null
  const text = t('dependencies.row', { numbers: value.numbers })
  return value.more > 0 ? `${text} +${value.more}` : text
})
const release = computed(() => {
  const value = taskRelease(props.task)
  return value === nextRelease ? t('releases.next') : value
})
</script>

<template>
  <UiItem as-child variant="outline" size="sm" class="data-[selected=true]:bg-accent">
    <NuxtLink :to="to" :data-selected="selected" :aria-current="selected ? 'true' : undefined">
      <UiItemMedia class="w-5">
        <RotorMark v-if="running" turning />
      </UiItemMedia>
      <UiItemContent class="min-w-0 basis-48">
        <UiItemTitle class="w-full min-w-0 items-start">
          <span class="shrink-0 tabular-nums text-muted-foreground">#{{ task.number }}</span>
          <span class="min-w-0 wrap-anywhere">{{ task.title }}</span>
        </UiItemTitle>
        <UiItemDescription v-if="projectName || note" class="wrap-anywhere">
          {{ [projectName, note].filter(Boolean).join(' · ') }}
        </UiItemDescription>
        <!-- Plain text: the row is a link already, the links are on the page of the task. -->
        <UiItemDescription v-if="waits">{{ waits }}</UiItemDescription>
        <UiItemDescription v-if="task.hold" class="wrap-anywhere">
          {{ t('task.hold.held', { reason: task.hold.reason }) }}
        </UiItemDescription>
        <!-- A line of its own: a long reason is cut and would take the number with it. -->
        <UiItemDescription v-if="task.hold?.until_task">
          {{ t('task.hold.row', { number: task.hold.until_task.number }) }}
        </UiItemDescription>
        <UiItemDescription v-if="proposes">{{ t('inbox.proposes') }}</UiItemDescription>
      </UiItemContent>
      <UiItemActions class="max-w-full flex-wrap justify-end">
        <ItemLevelBadge v-if="level" :level="level" />
        <span class="text-sm text-muted-foreground">{{ priority }}</span>
        <UiBadge v-if="release" variant="outline">
          <span class="sr-only">{{ t('task.field.release') }}: </span>{{ release }}
        </UiBadge>
        <UiBadge v-if="suggestion" variant="secondary">{{ suggestion }}</UiBadge>
        <UiBadge v-if="task.created_by === 'system'" variant="secondary">
          {{ t('task.createdBySystem') }}
        </UiBadge>
        <UiBadge v-if="task.report_count > 1" variant="secondary">
          {{ t('reports.count', { count: task.report_count }) }}
        </UiBadge>
        <TaskStateBadge :state="task.state" />
      </UiItemActions>
    </NuxtLink>
  </UiItem>
</template>
