<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
import type { Schemas } from '@windkraft/api-client'

// How an own workflow differs from the current text of the workflow it was copied from.
const { t } = useI18n()
const route = useRoute()
const localePath = useLocalePath()

const id = computed(() => String(route.params.id))
const workflow = useWorkflowQuery(id)
const query = useWorkflowComparisonQuery(id)
const comparison = computed(() => query.data.value ?? null)
const status = useViewState(query, () => (comparison.value ? 1 : 0))
useHead({ title: () => t('workflow.compare.button') })

function title(section: Schemas['WorkflowDiffSection']) {
  if (section.kind === 'rules') return t('workflow.flow.rules')
  if (section.kind === 'order') return t('workflow.compare.order')
  return t('workflow.compare.step', { key: section.key })
}
</script>

<template>
  <ViewFrame
    class="min-w-0"
    :title="t('workflow.compare.title', { name: workflow.data.value?.name ?? '' })"
    :status="status === 'empty' ? 'error' : status"
    shape="detail"
    :error="query.error.value"
    :back="{ to: localePath(`/workflows/${id}`), label: t('workflow.back') }"
    @retry="query.refetch()"
  >
    <template v-if="comparison" #intro>
      <p class="wrap-anywhere">
        {{
          t('workflow.compare.hint', {
            name: comparison.origin.name,
            revision: comparison.origin.revision,
          })
        }}
      </p>
    </template>

    <template v-if="comparison">
      <p v-if="comparison.sections.length === 0" data-testid="compare-equal">
        {{ t('workflow.compare.equal', { name: comparison.origin.name }) }}
      </p>
      <section
        v-for="section in comparison.sections"
        :key="`${section.kind}:${section.key}`"
        class="flex min-w-0 flex-col gap-2"
      >
        <h2 class="text-sm font-semibold wrap-anywhere">{{ title(section) }}</h2>
        <div tabindex="0" class="min-w-0 overflow-x-auto rounded-md border py-2 font-mono text-xs">
          <template v-for="(block, index) in lineBlocks(section.lines)" :key="index">
            <details v-if="block.closed">
              <summary class="sticky left-0 cursor-pointer px-3 py-1 text-muted-foreground">
                {{ t('workflow.compare.unchanged', { count: block.lines.length }, block.lines.length) }}
              </summary>
              <WorkflowDiffLines :lines="block.lines" />
            </details>
            <WorkflowDiffLines v-else :lines="block.lines" />
          </template>
        </div>
      </section>
    </template>
  </ViewFrame>
</template>
