<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The progress of a release: "x of y done", the percentage and a bar split by the groups. The
// legend names every group with its count, so the color is not the only carrier.
const props = defineProps<{ counts: Schemas['ReleaseCounts'] }>()
const { t } = useI18n()
const format = useFormat()

const progress = computed(() => releaseProgress(props.counts))
const segments = computed(() => progressSegments(props.counts))
const colors = {
  done: 'var(--primary)',
  late: 'var(--destructive)',
  running: 'var(--usage-input)',
  waiting: 'var(--usage-cache-write)',
  not_started: 'var(--input)',
} as const
</script>

<template>
  <div class="flex flex-col gap-1.5 text-sm">
    <p class="flex flex-wrap justify-between gap-x-3 tabular-nums">
      <span>{{ t('releases.progress', { done: progress.done, total: progress.total }) }}</span>
      <span class="text-muted-foreground">{{ format.percent(progress.percent) }}</span>
    </p>
    <svg
      viewBox="0 0 100 8"
      preserveAspectRatio="none"
      class="h-2 w-full overflow-hidden rounded-sm"
      aria-hidden="true"
      focusable="false"
    >
      <rect x="0" y="0" width="100" height="8" class="fill-muted" />
      <rect
        v-for="segment in segments"
        :key="segment.group"
        :x="segment.start"
        y="0"
        :width="segment.width"
        height="8"
        :fill="colors[segment.group]"
      />
    </svg>
    <ul class="flex flex-wrap gap-x-4 gap-y-1 text-muted-foreground">
      <li v-for="segment in segments" :key="segment.group" class="flex items-center gap-1.5">
        <span class="size-2 rounded-full" :style="{ background: colors[segment.group] }" aria-hidden="true" />
        {{ t(`releases.group.${segment.group}`) }} {{ counts[segment.group] }}
      </li>
    </ul>
  </div>
</template>
