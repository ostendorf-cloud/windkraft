<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The original of a duplicate and the tasks that reported this one again. Titles are untrusted
// text and show as text.
const props = defineProps<{ task: Schemas['Task']; level: 'h2' | 'h3' }>()

const { t } = useI18n()
const localePath = useLocalePath()

const reported = computed(() => props.task.report_count > 1)
const groups = computed(() => [
  ...(props.task.duplicate_of
    ? [
        {
          key: 'duplicateOf',
          title: t('reports.duplicateOf'),
          links: [{ task: props.task.duplicate_of, duplicate: false }],
        },
      ]
    : []),
  ...(reported.value
    ? [
        {
          key: 'reportedBy',
          title: t('reports.count', { count: props.task.report_count }),
          links: props.task.reports,
        },
      ]
    : []),
])
</script>

<template>
  <section v-if="groups.length" class="flex flex-col gap-4" :aria-label="t('reports.title')">
    <div v-for="group in groups" :key="group.key" class="flex flex-col gap-2">
      <component :is="level" class="text-sm font-semibold">{{ group.title }}</component>
      <ul class="flex flex-col gap-2" :aria-label="group.title">
        <li v-for="link in group.links" :key="link.task.id" class="flex min-w-0 flex-col gap-1 text-sm">
          <NuxtLink
            :to="localePath(`/tasks/${link.task.id}`)"
            class="min-w-0 text-primary underline underline-offset-4 wrap-anywhere"
          >
            <span class="tabular-nums">#{{ link.task.number }}</span> {{ link.task.title }}
          </NuxtLink>
          <span class="flex flex-wrap items-center gap-2">
            <TaskStateBadge :state="link.task.state" />
            <UiBadge v-if="link.duplicate" variant="outline">{{ t('reports.closed') }}</UiBadge>
          </span>
        </li>
      </ul>
    </div>
  </section>
</template>
