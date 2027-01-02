<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
// Where a task stands in its workflow: the name of the step and one part of a bar for each step. The steps
// before it are full, the step itself is half full.
const props = defineProps<{ name: string; index?: number; total?: number }>()
const { t } = useI18n()
const parts = computed(() =>
  Array.from({ length: props.index === undefined ? 0 : (props.total ?? 0) }, (_, at) =>
    at < props.index! ? 'full' : at === props.index ? 'half' : 'empty',
  ),
)
</script>

<template>
  <div class="min-w-0">
    <!-- `relative` holds the hidden text: it stands after the name, which can be wider than the screen. -->
    <p class="relative mb-1.5 truncate text-xs text-foreground/85" :title="name">
      {{ name }}
      <span v-if="parts.length" class="sr-only">{{
        t('task.progress.place', { step: (index ?? 0) + 1, total: total ?? 0 })
      }}</span>
    </p>
    <div v-if="parts.length" class="flex gap-1" aria-hidden="true">
      <span
        v-for="(part, at) in parts"
        :key="at"
        class="h-[5px] min-w-0.5 flex-1 overflow-hidden rounded-[3px] bg-muted"
        ><span
          class="block h-full bg-primary"
          :class="{ full: 'w-full', half: 'w-[55%]', empty: 'w-0' }[part]"
      /></span>
    </div>
  </div>
</template>
