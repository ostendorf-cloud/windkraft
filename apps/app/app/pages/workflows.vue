<script setup lang="ts">
import { ChevronDown } from '@lucide/vue'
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
      <li v-for="workflow in items" :key="workflow.id">
        <UiCard class="gap-0 py-0">
          <UiButton
            variant="ghost"
            class="h-auto min-h-14 w-full justify-between rounded-b-none px-6 py-3"
            :aria-expanded="selected === workflow.id"
            :aria-controls="`workflow-${workflow.id}`"
            @click="selected = selected === workflow.id ? null : workflow.id"
          >
            <span class="font-medium">{{ workflow.name }}</span>
            <span class="flex items-center gap-2 text-muted-foreground">
              {{ t('workflows.stepCount', { count: workflow.steps.length }, workflow.steps.length) }}
              <ChevronDown />
            </span>
          </UiButton>
          <ol
            v-if="selected === workflow.id"
            :id="`workflow-${workflow.id}`"
            class="flex flex-col gap-2 border-t px-6 py-4"
          >
            <li
              v-for="(step, index) in workflow.steps"
              :key="step.key"
              class="flex items-center gap-3 text-sm"
            >
              <span class="w-6 text-muted-foreground tabular-nums">{{ index + 1 }}</span>
              <span class="min-w-0 flex-1 truncate">{{ step.name }}</span>
              <span class="truncate text-muted-foreground">{{ stepNote(step) }}</span>
              <UiBadge variant="outline">{{ label('workflows.stepType', step.type) }}</UiBadge>
            </li>
          </ol>
        </UiCard>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />
  </ViewFrame>
</template>
