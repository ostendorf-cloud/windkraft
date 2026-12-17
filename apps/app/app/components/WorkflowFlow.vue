<script setup lang="ts">
import { CornerUpLeft } from '@lucide/vue'

// The whole workflow as a compact read-only list: each step with its type and where each outcome
// leads. A jump back to this step or an earlier one is marked, so that loops are easy to see.
const props = defineProps<{ steps: EditorStep[] }>()
const { t } = useI18n()
const label = useEnumLabel()
const rows = computed(() => describeFlow(props.steps))
</script>

<template>
  <section class="flex flex-col gap-3" :aria-label="t('workflow.flow.title')">
    <h2 class="text-sm font-semibold">{{ t('workflow.flow.title') }}</h2>
    <p v-if="rows.length === 0" class="text-sm text-muted-foreground">{{ t('workflow.flow.empty') }}</p>
    <ol v-else class="flex flex-col gap-2">
      <li v-for="(row, index) in rows" :key="row.key" class="rounded-md border p-3">
        <p class="flex flex-wrap items-center gap-2 text-sm font-medium">
          <span class="text-muted-foreground tabular-nums">{{ index + 1 }}</span>
          <span class="break-words">{{ row.name }}</span>
          <UiBadge variant="outline">{{ label('workflows.stepType', row.type) }}</UiBadge>
        </p>
        <ul class="mt-2 flex flex-col gap-1 text-sm text-muted-foreground">
          <li v-for="outcome in row.outcomes" :key="outcome.key" class="flex flex-wrap items-center gap-1">
            <span class="font-mono">{{ outcome.key }}</span>
            <span aria-hidden="true">→</span>
            <span class="sr-only">{{ t('workflow.flow.leadsTo') }}</span>
            <span :class="outcome.back ? 'font-medium text-foreground' : ''">
              {{ outcome.special ? t(`workflow.target.${outcome.to}`) : outcome.label }}
            </span>
            <span v-if="outcome.back" class="inline-flex items-center gap-1 text-foreground">
              <CornerUpLeft class="size-3.5" aria-hidden="true" />
              {{ t('workflow.flow.back') }}
            </span>
          </li>
        </ul>
      </li>
    </ol>
  </section>
</template>
