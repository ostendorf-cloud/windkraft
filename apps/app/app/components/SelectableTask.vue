<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// A task row with a checkbox in front, for lists where tasks are chosen.
defineProps<{
  task: Schemas['TaskSummary']
  selected: boolean
  projectName?: string
  selectable?: boolean
  marked?: boolean
}>()
const emit = defineEmits<{ mark: [on: boolean] }>()
const { t } = useI18n()
</script>

<template>
  <div class="flex items-center gap-1">
    <!-- The label around the checkbox gives it a target large enough for a finger. -->
    <label v-if="selectable" class="flex size-11 shrink-0 items-center justify-center">
      <UiCheckbox
        :model-value="marked"
        :aria-label="t('releases.choose', { number: task.number })"
        @update:model-value="(on: unknown) => emit('mark', on === true)"
      />
    </label>
    <TaskRow class="min-w-0 flex-1" :task="task" :selected="selected" :project-name="projectName" />
  </div>
</template>
