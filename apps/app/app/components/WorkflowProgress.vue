<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// The steps of the workflow of a task as one compact line. The step the task stands on is marked.
const props = defineProps<{ steps: Schemas['Step'][]; current: string | null | undefined }>()
const { t } = useI18n()

const currentIndex = computed(() => props.steps.findIndex((step) => step.key === props.current))
</script>

<template>
  <ol class="flex flex-wrap items-center gap-1.5" :aria-label="t('task.progress.label')">
    <li
      v-for="(step, index) in steps"
      :key="step.key"
      :aria-current="index === currentIndex ? 'step' : undefined"
    >
      <UiBadge :variant="index === currentIndex ? 'default' : 'outline'">
        {{ step.name }}
        <span v-if="index === currentIndex" class="sr-only">{{ t('task.progress.current') }}</span>
      </UiBadge>
    </li>
  </ol>
</template>
