<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// Lines of a compared text. An added or removed line carries a sign, so color is not the only mark.
/** `wrap` breaks long lines instead of letting the box scroll. */
defineProps<{ lines: Schemas['WorkflowDiffLine'][]; wrap?: boolean }>()
const { t } = useI18n()
const signs = { same: ' ', added: '+', removed: '−' } as const
</script>

<template>
  <ol :class="wrap ? 'min-w-0' : 'w-max min-w-full'">
    <li
      v-for="(line, index) in lines"
      :key="index"
      :data-kind="line.kind"
      class="flex gap-2 px-3"
      :class="{
        'whitespace-pre': !wrap,
        'whitespace-pre-wrap wrap-anywhere': wrap,
        'bg-primary/15': line.kind === 'added',
        'bg-destructive/10': line.kind === 'removed',
      }"
    >
      <span class="w-[1ch] shrink-0 select-none" aria-hidden="true">{{ signs[line.kind] }}</span>
      <span v-if="line.kind !== 'same'" class="sr-only">{{ t(`workflow.compare.${line.kind}`) }}</span>
      <span class="min-w-0">{{ line.text }}</span>
    </li>
  </ol>
</template>
