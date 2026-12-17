<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

const { t } = useI18n()
const label = useEnumLabel()
useHead({ title: () => t('nav.workflows') })

const { query, items } = useWorkflowListQuery()
const status = useViewState(query, () => items.value.length)
const selected = useQueryParam('workflow')

function stepNote(step: Schemas['Step']): string {
  if (step.agent) return step.agent.agent_profile
  if (step.human) return label('human.kind', step.human.kind)
  if (step.check) return label('workflows.checkAction', step.check.action)
  return ''
}
</script>

<template>
  <ViewFrame
    :title="t('nav.workflows')"
    :status="status"
    :error="query.error.value"
    :empty-title="t('workflows.empty.title')"
    :empty-text="t('workflows.empty.text')"
    @retry="query.refetch()"
  >
    <ul class="flex flex-col gap-3">
      <li v-for="workflow in items" :key="workflow.id" class="rounded-control border">
        <button
          type="button"
          class="flex min-h-14 w-full items-center justify-between gap-4 px-4 py-3 text-left"
          :aria-expanded="selected === workflow.id"
          :aria-controls="`workflow-${workflow.id}`"
          @click="selected = selected === workflow.id ? null : workflow.id"
        >
          <span class="font-medium">{{ workflow.name }}</span>
          <span class="text-sm text-muted-foreground">
            {{ t('workflows.stepCount', { count: workflow.steps.length }, workflow.steps.length) }}
          </span>
        </button>
        <ol
          v-if="selected === workflow.id"
          :id="`workflow-${workflow.id}`"
          class="flex flex-col gap-1 border-t px-4 py-3"
        >
          <li v-for="(step, index) in workflow.steps" :key="step.key" class="flex items-center gap-3 text-sm">
            <span class="w-6 text-muted-foreground tabular-nums">{{ index + 1 }}</span>
            <span class="min-w-0 flex-1 truncate">{{ step.name }}</span>
            <span class="truncate text-muted-foreground">{{ stepNote(step) }}</span>
            <BaseBadge>{{ label('workflows.stepType', step.type) }}</BaseBadge>
          </li>
        </ol>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />
  </ViewFrame>
</template>
