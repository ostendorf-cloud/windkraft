<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// One row of the input of a review: what it is about, its numbers and, for a signal, the tasks with the most
// tokens. The names are those of accounts, steps and tasks and are shown as plain text.
const props = defineProps<{ row: Schemas['UsageReviewRow'] }>()

const { t } = useI18n()
const format = useFormat()
const localePath = useLocalePath()

const label = useEnumLabel()

const subject = computed(() => rowSubject(props.row))
const title = computed(() => {
  const { kind, name, family, further } = subject.value
  const text = t(`usageReview.row.${kind}`, { name: family ? label(family, name) : name })
  return further ? `${text} ${t('usageReview.furtherPlugins', further)}` : text
})
const numbers = computed(() => rowNumbers(props.row))
const tasks = computed(() => (props.row.top_tasks ?? []).filter((task) => task.task_id !== undefined))
function show(number: RowNumber): string {
  if (number.kind === 'cost') return format.cost(number.value)
  if (number.kind === 'share') return format.share(number.value)
  if (number.kind === 'bytes') return format.bytes(number.value)
  return format.number(number.value)
}
</script>

<template>
  <div class="flex min-w-0 flex-col gap-1 rounded-md border p-3 text-sm">
    <p class="font-medium wrap-anywhere">
      <NuxtLink v-if="row.task_id" :to="localePath(`/tasks/${row.task_id}`)" class="underline">
        {{ title }}
      </NuxtLink>
      <template v-else>{{ title }}</template>
    </p>
    <dl class="flex flex-wrap gap-x-4 gap-y-1">
      <div v-for="number in numbers" :key="number.key" class="flex gap-1">
        <dt class="text-muted-foreground">{{ t(`usageReview.number.${number.key}`) }}:</dt>
        <dd class="tabular-nums">{{ show(number) }}</dd>
      </div>
    </dl>
    <template v-if="tasks.length">
      <p class="text-muted-foreground">{{ t('usageReview.topTasks') }}</p>
      <ul class="flex min-w-0 flex-col gap-1">
        <li
          v-for="task in tasks"
          :key="task.task_id"
          :data-layout-record="`${row.id}-${task.task_id}`"
          class="flex min-w-0 flex-wrap gap-x-2"
        >
          <NuxtLink :to="localePath(`/tasks/${task.task_id}`)" class="min-w-0 underline wrap-anywhere">
            #{{ task.task_number }} {{ task.name }}
          </NuxtLink>
          <span class="tabular-nums text-muted-foreground">{{ format.number(task.tokens) }}</span>
        </li>
      </ul>
    </template>
  </div>
</template>
