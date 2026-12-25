<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// How often the task was sent back to an earlier step. A task in its first round shows nothing.
const props = defineProps<{ taskId: string; level: 'h2' | 'h3' }>()
// The comments are on the same page: the link moves to the result that sent the task back.
const emit = defineEmits<{ show: [commentId: string] }>()

const { t } = useI18n()
const format = useFormat()
const enumLabel = useEnumLabel()
const rounds = useTaskRoundsQuery(() => props.taskId)
const returns = computed<Schemas['TaskReturn'][]>(() => rounds.data.value?.returns ?? [])
const failed = computed(() => rounds.status.value === 'error' && !rounds.data.value)
const describe = (item: Schemas['TaskReturn']) =>
  `${enumLabel('activity.results.returnReason', item.reason)} · ${format.dateTime(item.at)}`
</script>

<template>
  <section
    v-if="returns.length > 0 || failed"
    class="flex flex-col gap-3"
    :aria-label="t('task.rounds.title')"
    data-testid="task-rounds"
  >
    <component :is="level" class="leading-none font-semibold">{{ t('task.rounds.title') }}</component>
    <LoadError v-if="failed" :error="rounds.error.value" @retry="rounds.refetch()" />
    <p v-if="!failed" class="text-sm text-muted-foreground">
      {{ t('task.rounds.summary', { count: rounds.data.value?.rounds ?? 1 }) }}
    </p>
    <ol v-if="!failed" class="flex flex-col divide-y rounded-md border text-sm">
      <li v-for="(item, i) in returns" :key="item.comment_id" class="flex min-w-0 flex-col gap-1 p-3">
        <p class="font-medium wrap-anywhere">
          {{ t('task.rounds.entry', { round: i + 2, from: item.step_name, to: item.target_step_name }) }}
        </p>
        <p class="wrap-anywhere text-muted-foreground">
          {{ describe(item) }}
        </p>
        <p v-if="item.red_checks.length > 0" class="wrap-anywhere text-muted-foreground">
          {{ t('task.rounds.redChecks', { checks: item.red_checks.join(', ') }) }}
        </p>
        <button
          type="button"
          class="self-start text-primary underline underline-offset-4"
          @click="emit('show', item.comment_id)"
        >
          {{ t('task.rounds.comment') }}
        </button>
      </li>
    </ol>
  </section>
</template>
