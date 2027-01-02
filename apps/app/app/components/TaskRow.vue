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
  time?: string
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

// The short facts come first, so that a long reason cannot push them out of the cut line.
const line = computed(() => {
  const { hold } = props.task
  return [
    props.projectName,
    waits.value,
    hold?.until_task && t('task.hold.row', { number: hold.until_task.number }),
    props.proposes && t('inbox.proposes'),
    props.note,
    hold && t('task.hold.held', { reason: hold.reason }),
  ]
})
</script>

<template>
  <ListRow
    :data-item="task.id"
    :to="to"
    :selected="selected"
    :number="task.number"
    :title="task.title"
    :line="line"
    :time="time"
    clamp
  >
    <template #media>
      <RotorMark v-if="running" turning />
    </template>
    <template #badges>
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
    </template>
  </ListRow>
</template>
