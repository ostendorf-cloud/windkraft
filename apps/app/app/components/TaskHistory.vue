<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'
import type { RouteLocationRaw } from 'vue-router'

// The way of a task through its workflow: the steps behind it with their agent and their time, the one it
// stands on, and the ones ahead.
const props = defineProps<{
  task: Schemas['Task']
  steps: Schemas['Step'][]
  sessions: Schemas['Session'][] | null
  terminal: RouteLocationRaw | null
  level: 'h2' | 'h3'
}>()

const { t } = useI18n()
const format = useFormat()
const enumLabel = useEnumLabel()
const now = useNow()

// The inbox knows since when a task waits for a person.
const inbox = useInboxQuery()
const orchestrated = useInboxQuery('orchestrator')
const waitingSince = computed(
  () =>
    [...inbox.items.value, ...orchestrated.items.value].find((item) => item.task?.id === props.task.id)
      ?.waiting_since ?? null,
)
const rows = computed(() =>
  taskHistory(props.steps, props.task, props.sessions, waitingSince.value, now.value).map((step) => ({
    ...step,
    note: [
      step.agents.map((agent) => t(`providers.name.${agent}`)).join(', '),
      step.state === 'waiting'
        ? t(
            props.task.attention_audience === 'orchestrator'
              ? 'task.history.waitsOrchestrator'
              : 'task.history.waits',
          )
        : step.state === 'current' && props.task.step_status
          ? enumLabel('task.stepStatus', props.task.step_status)
          : step.state === 'skipped'
            ? t('task.history.skipped')
            : '',
    ]
      .filter(Boolean)
      .join(', '),
    time: step.seconds === null ? '' : format.duration(step.seconds, { short: true }),
  })),
)
const dot: Record<HistoryStep['state'], string> = {
  done: 'bg-primary',
  current: 'bg-primary ring-3 ring-primary/30',
  waiting: 'bg-(--pace-soon)',
  next: 'border-2 border-input',
  skipped: 'border-2 border-input',
}
const spoken: Record<HistoryStep['state'], string> = {
  done: 'task.history.done',
  current: 'task.progress.current',
  waiting: 'task.progress.current',
  next: 'task.history.next',
  skipped: '',
}
</script>

<template>
  <section :aria-label="t('task.history.title')" data-testid="task-history">
    <component :is="level" class="text-[15px] font-semibold">{{ t('task.history.title') }}</component>
    <ol class="mt-1.5 text-sm" :aria-label="t('task.progress.label')">
      <li
        v-for="row in rows"
        :key="row.key"
        class="grid grid-cols-[1.375rem_minmax(0,1fr)_auto] items-baseline gap-3 py-2"
        :aria-current="row.state === 'current' || row.state === 'waiting' ? 'step' : undefined"
        :data-state="row.state"
      >
        <span class="ml-1 size-2.5 self-center rounded-full" :class="dot[row.state]" aria-hidden="true" />
        <span class="min-w-0 wrap-anywhere">
          <span class="text-[15px] font-medium">{{ row.name }}</span>
          <span v-if="spoken[row.state]" class="sr-only">{{ ' ' + t(spoken[row.state]) }}</span>
          <span v-if="row.note" class="text-muted-foreground">{{ ' ' + row.note }}</span>
          <template v-if="row.state === 'current' && terminal">
            {{ ' '
            }}<NuxtLink :to="terminal" class="inline-block text-primary underline underline-offset-4">{{
              t('task.openTerminal')
            }}</NuxtLink>
          </template>
        </span>
        <span class="text-muted-foreground tabular-nums">{{ row.time }}</span>
      </li>
    </ol>
  </section>
</template>
