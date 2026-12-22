<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'
import type { RouteLocationRaw } from 'vue-router'

// One group of a release. A group shows at most its first 50 tasks and links to the task list.
defineProps<{
  group: ReleaseGroup
  tasks: Schemas['TaskSummary'][]
  count: number
  level: 'h2' | 'h3'
  selected: string | null
  more: RouteLocationRaw
  selectable?: boolean
  marked?: string[]
}>()
const emit = defineEmits<{ mark: [id: string, on: boolean] }>()
const { t } = useI18n()
</script>

<template>
  <section class="flex flex-col gap-2" :aria-label="t(`releases.group.${group}`)">
    <component :is="level" class="text-sm font-medium text-muted-foreground">
      {{ t(`releases.group.${group}`) }} ({{ count }})
    </component>
    <ul class="flex flex-col gap-2">
      <li v-for="task in tasks" :key="task.id">
        <SelectableTask
          :task="task"
          :selected="selected === task.id"
          :selectable="selectable"
          :marked="marked?.includes(task.id)"
          @mark="(on: boolean) => emit('mark', task.id, on)"
        />
      </li>
    </ul>
    <p v-if="count > tasks.length" class="text-sm text-muted-foreground">
      {{ t('releases.shown', { shown: tasks.length, count }) }}
      <NuxtLink :to="more" class="text-primary underline underline-offset-4">{{
        t('releases.more')
      }}</NuxtLink>
    </p>
  </section>
</template>
