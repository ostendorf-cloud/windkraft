<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// Lines of a compared text. An added or removed line carries a sign, so color is not the only mark.
defineProps<{ lines: Schemas['WorkflowDiffLine'][] }>()
const { t } = useI18n()
const signs = { same: ' ', added: '+', removed: '−' } as const
</script>

<template>
  <ol class="w-max min-w-full">
    <li
      v-for="(line, index) in lines"
      :key="index"
      :data-kind="line.kind"
      class="flex gap-2 px-3 whitespace-pre"
      :class="{
        'bg-primary/15': line.kind === 'added',
        'bg-destructive/10': line.kind === 'removed',
      }"
    >
      <span class="w-[1ch] shrink-0 select-none" aria-hidden="true">{{ signs[line.kind] }}</span>
      <span v-if="line.kind !== 'same'" class="sr-only">{{ t(`workflow.compare.${line.kind}`) }}</span>
      <span>{{ line.text }}</span>
    </li>
  </ol>
</template>
