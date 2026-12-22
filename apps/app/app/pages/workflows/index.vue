<!-- SPDX-License-Identifier: Elastic-2.0 -->
<script setup lang="ts">
const { t } = useI18n()
const label = useEnumLabel()
const localePath = useLocalePath()
useHead({ title: () => t('nav.workflows') })

const { query, items } = useWorkflowListQuery()
const status = useViewState(query, () => items.value.length)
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
    <ul class="flex flex-col gap-2">
      <li v-for="workflow in items" :key="workflow.id">
        <UiItem as-child variant="outline" size="sm">
          <NuxtLink :to="localePath(`/workflows/${workflow.id}`)">
            <UiItemContent class="min-w-0">
              <UiItemTitle class="w-full flex-wrap">
                <span class="min-w-0 wrap-anywhere">{{ workflow.name }}</span>
                <UiBadge v-if="workflow.built_in" variant="secondary">
                  {{ t('workflows.builtIn', { release: workflow.release }) }}
                </UiBadge>
              </UiItemTitle>
              <UiItemDescription>
                {{ t('workflows.stepCount', { count: workflow.steps.length }, workflow.steps.length) }}
                ·
                {{
                  [...new Set(workflow.steps.map((step) => label('workflows.stepType', step.type)))].join(
                    ', ',
                  )
                }}
              </UiItemDescription>
            </UiItemContent>
          </NuxtLink>
        </UiItem>
      </li>
    </ul>
    <LoadMore
      :visible="query.hasNextPage.value"
      :loading="query.isLoading.value"
      @more="query.loadNextPage()"
    />
  </ViewFrame>
</template>
