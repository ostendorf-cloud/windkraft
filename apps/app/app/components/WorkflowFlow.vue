<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import { CornerUpLeft, Pencil } from '@lucide/vue'
import type { Schemas } from '@windkraft/api-client'

// The whole workflow as a read-only list: its rules, then each step with its type, where each outcome leads,
// its instruction and, for an agent step, what runs it and its result schema. The texts are long, so they
// are closed at first. A jump back to this step or an earlier one is marked, so that loops are easy to see.
const props = defineProps<{
  rules: string
  steps: Schemas['Step'][]
  defaultRun?: Schemas['RunChoice'] | null
  /** Offers to change what runs an agent step. */
  editable?: boolean
  /** The page already shows the title, so it is left to screen readers. */
  titleHidden?: boolean
}>()
const emit = defineEmits<{ 'change-run': [key: string] }>()
const { t } = useI18n()
const label = useEnumLabel()
const rows = computed(() => describeFlow(props.steps))
</script>

<template>
  <section class="flex flex-col gap-3" :aria-label="t('workflow.flow.title')">
    <h2 class="text-sm font-semibold" :class="titleHidden ? 'sr-only' : undefined">
      {{ t('workflow.flow.title') }}
    </h2>
    <details v-if="rules" class="min-w-0 rounded-md border p-3 text-sm" data-testid="workflow-rules">
      <summary class="cursor-pointer font-medium">{{ t('workflow.flow.rules') }}</summary>
      <p class="mt-2 whitespace-pre-wrap wrap-anywhere">{{ rules }}</p>
    </details>
    <ol class="flex flex-col gap-2">
      <li v-for="(row, index) in rows" :key="index" class="min-w-0 rounded-md border p-3">
        <span class="flex flex-wrap items-center gap-2 text-sm font-medium">
          <span class="text-muted-foreground tabular-nums">{{ index + 1 }}</span>
          <span class="min-w-0 wrap-anywhere">{{ row.name }}</span>
          <UiBadge variant="outline">{{ label('workflows.stepType', row.type) }}</UiBadge>
          <UiBadge v-if="row.personOnly" variant="secondary">{{ t('workflow.human.personOnly') }}</UiBadge>
        </span>
        <dl
          v-if="row.agent"
          class="mt-2 grid gap-1 text-sm sm:grid-cols-[max-content_minmax(0,1fr)] sm:gap-x-4"
        >
          <dt class="text-muted-foreground">{{ t('workflow.agent.runs') }}</dt>
          <dd class="flex min-w-0 flex-col gap-1" data-testid="step-run">
            <span
              v-for="(line, position) in runLines(row.agent, defaultRun)"
              :key="position"
              class="flex min-w-0 flex-wrap items-center gap-x-2"
            >
              <span v-if="position > 0" class="text-muted-foreground">{{ t('workflow.agent.then') }}</span>
              <span v-if="line.via === 'default'" class="text-muted-foreground">{{
                t('workflow.agent.default')
              }}</span>
              <span v-if="line.via === 'any'" class="text-muted-foreground">{{
                t('workflow.agent.anyProvider')
              }}</span>
              <template v-if="line.choice">
                <ProviderLogo :provider="line.choice.provider" show-name />
                <span v-if="line.choice.account" class="font-mono break-all">{{ line.choice.account }}</span>
                <span v-if="line.choice.model" class="font-mono break-all">{{ line.choice.model }}</span>
                <span v-else-if="line.via === 'default'" class="text-muted-foreground">{{
                  t('runChoice.defaultModel')
                }}</span>
                <span v-if="line.choice.thinking" data-testid="step-thinking">{{
                  thinkingLine(t, line.choice.thinking)
                }}</span>
              </template>
            </span>
            <UiButton
              v-if="editable"
              type="button"
              variant="outline"
              size="sm"
              class="w-fit"
              @click="emit('change-run', row.key)"
            >
              <Pencil />
              {{ t('workflow.run.change') }}
              <span class="sr-only">{{ row.name }}</span>
            </UiButton>
          </dd>
          <dt class="text-muted-foreground">{{ t('workflow.agent.resultSchema') }}</dt>
          <dd>{{ t(`workflow.agent.schema.${row.agent.resultSchema}`) }}</dd>
        </dl>
        <details v-if="row.instruction" class="mt-2 min-w-0 text-sm" data-testid="step-instruction">
          <summary class="cursor-pointer font-medium">
            {{ t('workflow.agent.instruction') }}
            <span class="sr-only">{{ row.name }}</span>
          </summary>
          <p class="mt-2 whitespace-pre-wrap wrap-anywhere">{{ row.instruction }}</p>
        </details>
        <span class="mt-2 flex flex-col gap-1 text-sm text-muted-foreground">
          <span
            v-for="(outcome, position) in row.outcomes"
            :key="position"
            class="flex flex-wrap items-center gap-1"
          >
            <span class="min-w-0 font-mono wrap-anywhere">{{ outcome.key }}</span>
            <span aria-hidden="true">→</span>
            <span class="sr-only">{{ t('workflow.flow.leadsTo') }}</span>
            <span class="min-w-0 wrap-anywhere" :class="outcome.back ? 'font-medium text-foreground' : ''">
              {{ outcome.special ? t(`workflow.target.${outcome.label}`) : outcome.label }}
            </span>
            <span v-if="outcome.back" class="inline-flex items-center gap-1 text-foreground">
              <CornerUpLeft class="size-3.5" aria-hidden="true" />
              {{ t('workflow.flow.back') }}
            </span>
          </span>
        </span>
      </li>
    </ol>
  </section>
</template>
